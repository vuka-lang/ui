package host

import (
	"hash/fnv"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"unsafe"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
)

// Change tracking, as a Go component's is (docs/ui/stateful.md, "Change
// Tracking"): the engine holds each top-level field of an instance's state
// with a version, which a new value of the field bumps, and a node of the
// component's tree that names the fields it reads (the IR's "deps") is
// kept across renders while their versions are the same. It is ui.Guard for
// an interpreted tree: the session keeps the node's frame, and its diff
// skips it.
//
// A node is guarded when every field it reads is plain state: a field the
// host returns, or a URL binds. A node that reads more (a template
// variable, a signal, a stream, a form, a method's result) names none, and
// renders every time. A loop whose body reads only the item and plain
// fields also keeps the frame of each item whose value is the one it was
// rendered from, whichever way the list around it changed.
//
// State is immutable once held: a field's new value is a new value, and
// the engine gives the same Go value back for a value that is equal to the
// old one, which is what makes comparing two states a comparison of
// pointers.

// guardSite is a node of a component's tree kept by versions.
type guardSite struct {
	id     uint64   // names it in its component, to the session
	fields []string // the state fields it reads
	items  []string // a loop's: the fields its body reads; nil: its items' frames aren't kept
}

// guardable reports whether the field's value is tracked by version: plain
// state, never one the engine holds beside the host's.
func (c *Component) guardable(fields []string) bool {
	if fields == nil {
		return false
	}
	for _, f := range fields {
		if c.lets[f] {
			return false // a name a let binds, which may shadow a field: its value is the let's
		}
		sf, ok := c.State[f]
		if !ok {
			return false
		}
		switch sf.Kind {
		case KindString, KindInt, KindFloat, KindBool, KindAny, KindHTML:
		default:
			return false
		}
	}
	return true
}

// track marks the nodes of c's tree the engine keeps by version: those not
// inside a loop, since a loop renders its body once for each item.
func (c *Component) track() {
	c.fieldPos = make(map[string]int, len(c.State))
	for _, name := range slices.Sorted(maps.Keys(c.State)) {
		c.fieldPos[name] = len(c.fieldPos)
	}
	c.lets = map[string]bool{}
	c.plain = c.uses != nil && len(c.uses.vars) == 0 && len(c.uses.calls) == 0 && c.IR != nil && plainBody(c.IR)
	if c.IR != nil {
		collectLets(c.IR, c.lets)
		c.trackTree(c.IR, "")
	}
}

// collectLets are the names the lets of t, and of every tree in it, bind.
func collectLets(t *Tree, into map[string]bool) {
	for i := range t.D {
		d := &t.D[i]
		if d.T == TLet {
			into[d.Name] = true
		}
		for _, sub := range []*Tree{d.Then, d.Else, d.Tree, d.Children} {
			if sub != nil {
				collectLets(sub, into)
			}
		}
	}
}

func (c *Component) trackTree(t *Tree, path string) {
	for i := range t.D {
		d := &t.D[i]
		at := path + "/" + strconv.Itoa(i)
		var keep bool
		switch d.T {
		case TIf:
			keep = true
			c.trackTree(d.Then, at+"t")
			if d.Else != nil {
				c.trackTree(d.Else, at+"e")
			}
		case TFor:
			keep = true
		case TCall:
			keep = d.live == nil
		case TKit:
			keep = true
		}
		if !keep || !c.guardable(d.Deps) || readsBeyondDeps(d) {
			continue
		}
		h := fnv.New64a()
		h.Write([]byte(c.Name + at))
		g := &guardSite{id: h.Sum64() | 1, fields: d.Deps}
		if d.T == TFor && c.guardable(d.BDeps) && plainBody(d.Tree) {
			g.items = d.BDeps
		}
		d.guard = g
	}
}

// plainBody reports whether a loop's body renders from its item and the
// state alone: values, class lists, branches, loops and event bindings, no
// call of a Go function, component or template variable.
func plainBody(t *Tree) bool {
	for i := range t.D {
		d := &t.D[i]
		switch d.T {
		case TValue, TSend, TSubmit:
		case TCat:
			if d.Merge != "" {
				return false
			}
		case TIf:
			if d.C.X != nil || !plainBody(d.Then) || d.Else != nil && !plainBody(d.Else) {
				return false
			}
			for _, o := range []Operand{d.C.L, d.C.R} {
				if o.X != nil {
					return false
				}
			}
		case TFor:
			if !plainBody(d.Tree) {
				return false
			}
		default:
			return false
		}
		for _, o := range slices.Concat(d.Parts, d.Args) {
			if o.X != nil || o.If != nil {
				return false
			}
		}
	}
	return true
}

// versionSeq numbers the versions of every instance's fields: none is another's.
var versionSeq atomic.Uint64

// versionOf is the version of a state field's value: a number no other
// value of the field had.
func (h *HostComponent) versionOf(field string) uint64 {
	if i, ok := h.def.fieldPos[field]; ok && i < len(h.cells) {
		return h.cells[i].ver
	}
	return 0
}

func (h *HostComponent) bump(field string) {
	i, ok := h.def.fieldPos[field]
	if !ok {
		return
	}
	h.cellsOf()
	h.cells[i].ver = versionSeq.Add(1)
}

// setState makes next the instance's state. A field whose value is equal to
// its old one keeps the old Go value and its version; any other is a new
// version, interned when it is large. next is the engine's from here, and
// the values in it are canonical (Canon) and held by nothing else. wrote
// says the engine made the change itself, so the host is told.
func (h *HostComponent) setState(next map[string]any, wrote bool) {
	old := h.st()
	for k, nv := range next {
		if ov, had := old[k]; had {
			s, same := share(ov, nv)
			if same {
				next[k] = ov
				continue
			}
			next[k] = s
		}
		h.changed(k, next, wrote)
	}
	for k := range old {
		if _, ok := next[k]; !ok {
			h.changed(k, nil, wrote)
		}
	}
	h.stm = next
}

// patchState lays a delta over the state in place: the fields it names have
// the values in m, or none. The map is the instance's own, which no one holds
// from before.
func (h *HostComponent) patchState(fields []string, m map[string]any) {
	if h.st() == nil {
		h.stm = make(map[string]any, len(fields))
	}
	for _, k := range fields {
		nv, ok := m[k]
		ov, had := h.st()[k]
		if !ok {
			if had {
				delete(h.st(), k)
				h.changed(k, nil, false)
			}
			continue
		}
		if had {
			s, same := share(ov, nv)
			if same {
				continue
			}
			nv = s
		}
		h.st()[k] = nv
		h.changed(k, h.st(), false)
	}
}

// changed records that field has a new value, v in next (absent: removed).
func (h *HostComponent) changed(field string, next map[string]any, wrote bool) {
	h.bump(field)
	if wrote {
		if h.rr().wrote == nil {
			h.rw().wrote = map[string]bool{}
		}
		h.rr().wrote[field] = true
	}
	var v any
	if next != nil {
		v = next[field]
	}
	if c := h.hold(field, v); c != nil {
		next[field] = c
	}
}

// put gives one field a value the engine wrote itself.
func (h *HostComponent) put(field string, v any) {
	next := maps.Clone(h.st())
	if next == nil {
		next = map[string]any{}
	}
	if v == nil {
		if _, ok := next[field]; !ok {
			return
		}
		delete(next, field)
	} else {
		next[field] = v
	}
	h.setState(next, true)
}

// sentState is the state to send the host with its revision and the fields
// the engine wrote since: the revision of the state it was last given,
// when the engine and the host share one (no form, whose fields the engine
// adds to the state it sends).
func (h *HostComponent) sentState() (rev uint64, wrote []string) {
	if h.def == nil || len(h.def.formTypes) > 0 || h.rev == 0 {
		return 0, nil
	}
	if len(h.rr().wrote) > 0 {
		wrote = slices.Sorted(maps.Keys(h.rr().wrote))
	}
	return h.rev, wrote
}

// revision is the revision a call to the host carries.
func (h *HostComponent) revision() Revision {
	rev, wrote := h.sentState()
	if rev == 0 {
		return Revision{}
	}
	return Revision{Rev: rev, Wrote: wrote, Kept: h.kept}
}

// TrimKept lets go of what the host kept for the instance, for a page sitting
// idle: its next call is made from the state, as after a restart.
func (h *HostComponent) TrimKept() { h.rev, h.kept = 0, nil }

// tookRev notes the host answered a call with state: its revision, and that
// the fields the engine wrote are the host's now.
func (h *HostComponent) tookRev(rev uint64, kept any) {
	h.rev, h.kept = rev, kept
	if h.rr().wrote != nil {
		h.rw().wrote = nil
	}
}

// share is nw with every part equal to its place in old replaced by old's
// own, and whether nw as a whole equals old. nw is changed in place: it is
// the engine's own copy.
func share(old, nw any) (any, bool) {
	if sameRef(old, nw) {
		return old, true
	}
	switch n := nw.(type) {
	case map[string]any:
		o, ok := old.(map[string]any)
		if !ok {
			return nw, false
		}
		all := len(o) == len(n)
		for k, v := range n {
			ov, had := o[k]
			if !had {
				all = false
				continue
			}
			s, same := share(ov, v)
			if same {
				n[k] = ov
			} else {
				n[k] = s
				all = false
			}
		}
		if all {
			return old, true
		}
		return nw, false
	case []any:
		o, ok := old.([]any)
		if !ok {
			return nw, false
		}
		all := len(o) == len(n)
		for i, v := range n {
			if i >= len(o) {
				all = false
				break
			}
			s, same := share(o[i], v)
			if same {
				n[i] = o[i]
			} else {
				n[i] = s
				all = false
			}
		}
		if all {
			return old, true
		}
		return nw, false
	}
	return nw, sameRef(old, nw)
}

// sameRef reports whether a and b are the same value: scalars equal, a map
// or list the very one. It is what makes a value held unchanged known
// without reading it.
func sameRef(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && len(x) == len(y) && (len(x) == 0 || reflect.ValueOf(x).UnsafePointer() == reflect.ValueOf(y).UnsafePointer())
	case []any:
		y, ok := b.([]any)
		return ok && len(x) == len(y) && (len(x) == 0 || unsafe.SliceData(x) == unsafe.SliceData(y))
	}
	return false
}

// loopCache is what a loop rendered last: its items, and its frames.
type loopCache struct {
	items []any
	list  *ui.TreeList
	vers  []uint64 // the versions of the fields its body reads, then
}

// itemFrames returns the frame of the loop's item i (key k), kept from the
// last render when the item is the value it was rendered from, else
// rendered by render. It records the render for the next.
func (r *renderer) loopFrames(d *Dyn, items []any, keys []string, render func(i int) (*ui.Tree, error)) (*ui.TreeList, error) {
	h := r.host
	g := d.guard
	var prev *loopCache
	var vers []uint64
	if h != nil && g != nil && g.items != nil && len(r.vars) == 1 && len(items) >= keepMinItems {
		prev = h.rr().loops[g.id]
		vers = make([]uint64, len(g.items))
		for i, f := range g.items {
			vers[i] = h.versionOf(f)
		}
		if prev != nil && !slices.Equal(prev.vers, vers) {
			prev = nil
		}
	}
	l := &ui.TreeList{Items: make([]*ui.Tree, len(items))}
	l.Keys = keys
	var index map[string]int
	verify := live.Verify && prev != nil
	for i := range items {
		var t *ui.Tree
		if prev != nil {
			j := -1
			switch {
			case keys == nil:
				if i < len(prev.items) {
					j = i
				}
			case i < len(prev.list.Keys) && prev.list.Keys[i] == keys[i]:
				j = i
			default:
				if index == nil {
					index = make(map[string]int, len(prev.list.Keys))
					for p, k := range prev.list.Keys {
						index[k] = p
					}
				}
				if p, ok := index[keys[i]]; ok {
					j = p
				}
			}
			if j >= 0 && j < len(prev.items) && sameRef(prev.items[j], items[i]) {
				t = prev.list.Items[j]
			}
		}
		if t == nil || verify {
			nt, err := render(i)
			if err != nil {
				return nil, err
			}
			if t != nil && !sameDyn(t, nt) {
				return nil, &RenderError{d.label("for"), errKeptItem}
			}
			t = nt
		}
		l.Items[i] = t
	}
	if vers != nil && h.used {
		// kept from the second render on: a page nobody has used holds no
		// copy of its frames beside the table's
		if h.rr().loops == nil {
			h.rw().loops = map[uint64]*loopCache{}
		}
		h.rr().loops[g.id] = &loopCache{items: items, list: l, vers: vers}
	}
	return l, nil
}

type keptItemError struct{}

func (keptItemError) Error() string {
	return "an item's frame kept from the last render differs from the one rendered now, though the item and the fields its body reads are the same: do its node's deps leave out something it reads? (VUKA_LIVE_VERIFY)"
}

var errKeptItem error = keptItemError{}

// sameDyn reports whether two tree values render alike.
func sameDyn(a, b any) bool {
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		return ok && x == y
	case *ui.Tree:
		y, ok := b.(*ui.Tree)
		if !ok || x == nil || y == nil {
			return ok && x == y
		}
		if x == y {
			return true
		}
		if x.Key != y.Key || len(x.Dyn) != len(y.Dyn) {
			return false
		}
		for i := range x.Dyn {
			if !sameDyn(x.Dyn[i], y.Dyn[i]) {
				return false
			}
		}
		return true
	case *ui.TreeList:
		y, ok := b.(*ui.TreeList)
		if !ok || x == nil || y == nil {
			return ok && x == y
		}
		if len(x.Items) != len(y.Items) || !slices.Equal(x.Keys, y.Keys) {
			return false
		}
		for i := range x.Items {
			if !sameDyn(x.Items[i], y.Items[i]) {
				return false
			}
		}
		return true
	case ui.TreeRef:
		y, ok := b.(ui.TreeRef)
		return ok && x == y
	}
	return reflect.DeepEqual(a, b)
}

// guarded is the value of d, kept from the last render while the fields it
// reads are as they were.
func (r *renderer) guarded(d *Dyn, render func() (any, error)) (any, error) {
	if !r.host.used {
		return render() // a page nobody has used keeps nothing: its first event's render is the first kept
	}
	if d.T == TFor && d.Count == nil && listLen(r.path(d.Over)) < keepMinItems {
		return render() // a short list renders again cheaper than its frames are kept
	}
	g := d.guard
	deps := make([]any, len(g.fields))
	for i, f := range g.fields {
		deps[i] = r.host.versionOf(f)
	}
	return ui.GuardedValue(r.ctx, g.id, deps, render)
}

// canGuard reports whether the renderer keeps nodes by version: a host
// component's own tree, at the top.
func (r *renderer) canGuard() bool {
	return r.host != nil && r.ctx != nil && r.depth == 0 && r.slot == nil && r.page == nil && len(r.vars) == 0
}

// keyedItem is a keyed loop's item markup as a Go page's is: the key of the
// item written on its root element, data-vk-key, which the browser keeps each
// row's element by as the list moves. The statics are the item's with its
// root tag's name cut from the rest, so the key is the item's first dynamic.
type keyedItem struct {
	s  []string
	fp uint64
	at int // the index of the key among the item's dynamics
}

// keyedItemOf is d's, nil for a loop without a key or whose item isn't one
// element.
func keyedItemOf(d *Dyn) *keyedItem {
	rt := rootTag(d.Tree)
	if d.Key == nil || rt == 0 || strings.Contains(d.Tree.S[0], "data-vk-key") {
		return nil
	}
	at, cut := 0, rt
	if d.KeyAt != nil && d.KeyAt[0] <= len(d.Tree.D) {
		at, cut = d.KeyAt[0], d.KeyAt[1]
	}
	si := d.Tree.S[at]
	st := slices.Concat(d.Tree.S[:at], []string{si[:cut], si[cut:]}, d.Tree.S[at+1:])
	h := fnv.New64a()
	h.Write([]byte("vuka host key\x00"))
	for _, x := range st {
		h.Write([]byte(strconv.Itoa(len(x))))
		h.Write([]byte{0})
		h.Write([]byte(x))
	}
	return &keyedItem{s: st, fp: h.Sum64(), at: at}
}

// attr is the key's attribute.
func (k *keyedItem) attr(key any) string {
	var txt string
	switch x := normalNumber(key).(type) {
	case string:
		txt = x
	case float64:
		txt = strconv.FormatFloat(x, 'f', -1, 64)
	default:
		txt, _ = text(key)
	}
	return ` data-vk-key="` + ui.EscapeText(txt) + `"`
}

// keepMinItems is how long a list must be for its frames to be kept: a shorter
// one costs more memory held than time to render again.
const keepMinItems = 128

func listLen(v any) int {
	switch x := v.(type) {
	case []any:
		return len(x)
	case nil:
		return 0
	}
	return keepMinItems // not a list the engine can count: kept as before
}

// readsBeyondDeps reports whether a node holds one the compiler's deps can't
// speak for: a slot's content reads the caller's names in the caller's scope,
// a component's slot and an action it forwards read what its caller handed it.
// Such a node is never kept by the versions of fields, whatever it names.
func readsBeyondDeps(d *Dyn) bool {
	switch d.T {
	case TCSlot, TAct:
		return true
	case TCall:
		for _, o := range d.Bind {
			if o.X != nil && exprHasSlot(o.X) {
				return true
			}
		}
	}
	for _, t := range []*Tree{d.Then, d.Else, d.Tree, d.Children, d.Fallback, d.Error} {
		if t == nil {
			continue
		}
		for i := range t.D {
			if readsBeyondDeps(&t.D[i]) {
				return true
			}
		}
	}
	return false
}

func exprHasSlot(x *Expr) bool {
	if x.Slot != nil {
		return true
	}
	for i := range x.Args {
		if exprHasSlot(&x.Args[i]) {
			return true
		}
	}
	return false
}
