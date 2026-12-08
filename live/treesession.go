package live

import (
	"reflect"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// treeUpdates is what a v2 client needs after a render: each instance's
// whole tree when it holds none, else the change, in render order.
func (s *Session) treeUpdates() ([]TreeUpdate, error) {
	defer func() { s.undiffed = false }()
	var ups []TreeUpdate
	for _, in := range s.order() {
		unsent := in.unsent
		in.unsent = false
		if in.tree == nil || !in.rendered && !unsent && in.shadow != nil {
			continue
		}
		e := enc{c: &s.c, compact: s.compact}
		s.c.begin()
		u := TreeUpdate{ID: in.id}
		switch {
		case in.shadow == nil || in.shadow.Key != in.tree.Key:
			u.Full = true
			e.frame(in.tree)
		case !e.frameChange(in.shadow, in.tree):
			in.setShadow(in.tree)
			continue
		case len(e.b) > fallbackAt && !in.temps && !hasRefs(in.tree):
			// (not for an instance with a Temporary region: the HTML would
			// leave the client no tree, and its next reply would send the
			// region again)
			var b strings.Builder
			in.tree.HTML(&b, nil)
			if b.Len() < len(e.b) {
				s.c.rollback()
				if markupOnly(in.tree) {
					// its whole tree costs what its HTML does, and the
					// client keeps it to patch
					s.c.begin()
					e.b, u.Full = e.b[:0], true
					e.frame(in.tree)
					break
				}
				in.setShadow(nil)
				ups = append(ups, TreeUpdate{ID: in.id, HTML: b.String()})
				continue
			}
		}
		u.Tree = e.b
		in.setShadow(in.tree)
		ups = append(ups, u)
	}
	more, err := s.syncShared()
	return append(ups, more...), err
}

// Trim releases what the session can rebuild, for a page sitting idle: a
// shadow that holds memory of its own, which its next render makes again from
// its last tree. The shadow is the tree the client holds, stored with the
// session's own, so there is rarely one: it frees nothing for a page whose
// tree the client holds. It changes no reply. It does nothing to a session
// whose last render failed, whose trees aren't what the client holds.
func (s *Session) Trim() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	for _, in := range s.byID {
		if k, ok := in.comp.(interface{ TrimKept() }); ok {
			k.TrimKept()
		}
	}
	if !s.trees || s.undiffed {
		return
	}
	for _, in := range s.byID {
		if in.shadow != nil && in.shadow != in.tree {
			in.setShadow(nil)
			in.trimmed = true
			s.trimmed = true
		}
	}
}

// untrim makes again the shadows Trim released, before a render replaces the
// trees they are made from.
func (s *Session) untrim() {
	if !s.trimmed {
		return
	}
	s.trimmed = false
	for _, in := range s.byID {
		if in.trimmed {
			in.setShadow(in.tree)
			in.trimmed = false
		}
	}
}

// markupOnly is whether t has no statics: an instance rendered without
// frames, its HTML one dynamic.
func markupOnly(t *ui.Tree) bool {
	for _, st := range t.Statics {
		if st != "" {
			return false
		}
	}
	return true
}

// treeHTML writes an instance's HTML from its tree, the instances it renders
// in place.
func (in *instance) treeHTML(b *strings.Builder) {
	if in.tree == nil {
		return
	}
	in.tree.HTML(b, func(b *strings.Builder, id string) {
		if c := in.s.byID[id]; c != nil && c != in {
			c.treeHTML(b)
		}
	})
}

// splitMarkers turns markup holding instances' markers (an opaque node
// rendering a stateful component) into frames of the markup around
// references to them.
func (in *instance) splitMarkers(t *ui.Tree) *ui.Tree {
	if stored(&t.Share) {
		return t // held by the table: split before it was stored, and never changed
	}
	for i, d := range t.Dyn {
		if in.reused(d) {
			continue // a kept part (ui.Guard) has none
		}
		switch d := d.(type) {
		case string:
			if strings.Contains(d, "\x00vk:") {
				t.Dyn[i] = markerTree(d)
			}
		case *ui.Tree:
			in.splitMarkers(d)
		case *ui.TreeList:
			for _, it := range d.Items {
				in.splitMarkers(it)
			}
		}
	}
	return t
}

func markerTree(s string) *ui.Tree {
	var parts []any
	for {
		i := strings.Index(s, "\x00vk:")
		j := -1
		if i >= 0 {
			j = strings.IndexByte(s[i+4:], 0)
		}
		if j < 0 {
			return ui.OpaqueTree(append(parts, s)...)
		}
		parts = append(parts, s[:i], ui.TreeRef(s[i+4:i+4+j]))
		s = s[i+5+j:]
	}
}

// sameProps reports whether a tag sets the props an instance has: every
// exported field equal, compared by value. Pointers, slices, maps, funcs,
// channels and interfaces (children included) count as the same only when
// both are nil, since what they point to may have changed in place. A func
// prop both tags set to the same method of the same receiver (ui.MethodProps)
// is the same too.
func sameProps(to, from ui.Stateful) bool {
	dst, src := reflect.ValueOf(to).Elem(), reflect.ValueOf(from).Elem()
	mto, mfrom := ui.MethodPropsOf(to), ui.MethodPropsOf(from)
	for _, pf := range planOf(reflect.TypeOf(to)).props {
		switch pf.kind {
		case propFunc:
			if len(mfrom) > 0 && sameMethod(mto, mfrom, pf.name) {
				continue
			}
		case propAutoID:
			if src.Field(pf.i).String() == "" {
				continue // the instance's own id (ui.FillAutoIDs)
			}
		}
		if !sameValue(dst.Field(pf.i), src.Field(pf.i)) {
			return false
		}
	}
	return true
}

func sameValue(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Bool:
		return a.Bool() == b.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return a.Int() == b.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return a.Uint() == b.Uint()
	case reflect.Float32, reflect.Float64:
		return a.Float() == b.Float()
	case reflect.Complex64, reflect.Complex128:
		return a.Complex() == b.Complex()
	case reflect.String:
		return a.String() == b.String()
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			if !sameValue(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	case reflect.Array:
		for i := 0; i < a.Len(); i++ {
			if !sameValue(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan, reflect.Interface, reflect.UnsafePointer:
		return a.IsNil() && b.IsNil()
	}
	return false
}
