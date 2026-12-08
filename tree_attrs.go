package ui

import "strings"

// WithStartAttrs is the tree of an element with attrs, text of attributes
// each with its leading space, written last in its start tag: before the
// first > the tree holds, in its statics or in a tree inside it. A tree's
// statics are shared, so each tree on the way is a copy, with a key of its
// own.
func WithStartAttrs(t *Tree, attrs string) *Tree {
	out, _ := withStartAttrs(t, attrs)
	return out
}

func withStartAttrs(t *Tree, attrs string) (*Tree, bool) {
	for i, s := range t.Statics {
		if j := strings.IndexByte(s, '>'); j >= 0 {
			cp := *t
			cp.Statics = append([]string(nil), t.Statics...)
			cp.Statics[i] = s[:j] + attrs + s[j:]
			cp.Key = staticsKey(cp.Statics)
			cp.Share = Share{}
			return &cp, true
		}
		if i < len(t.Dyn) {
			if str, ok := t.Dyn[i].(string); ok {
				if j := strings.IndexByte(str, '>'); j >= 0 {
					cp := *t
					cp.Dyn = append([]any(nil), t.Dyn...)
					cp.Dyn[i] = str[:j] + attrs + str[j:]
					cp.Share = Share{}
					return &cp, true
				}
			}
			if in, ok := t.Dyn[i].(*Tree); ok {
				if nt, found := withStartAttrs(in, attrs); found {
					cp := *t
					cp.Dyn = append([]any(nil), t.Dyn...)
					cp.Dyn[i] = nt
					cp.Share = Share{}
					return &cp, true
				}
			}
		}
	}
	return t, false
}
