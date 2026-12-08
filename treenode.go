package ui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
)

// TreeNode is a node that renders straight into a render tree, its
// statics and dynamics its own: what a component rendered by something
// other than Go code returns from Render (package live/host's, which
// executes a template IR). BuildTree takes the tree as RenderTree makes
// it, so fingerprinted statics, diffing, token patches and interning
// apply to it as to a frame of JSX. RenderTree makes a new *Tree (and new
// nested trees and lists) on every call, which the live runtime may store;
// statics may be shared between calls, never modified. Two trees with the
// same Key must have the same Statics.
//
// Its Render writes the tree's HTML, for a render without a session.
type TreeNode interface {
	Node
	RenderTree(ctx context.Context) (*Tree, error)
}

// RootTagNode is a TreeNode whose markup is one element: RootTag is the
// length of the opening of that element's start tag in its tree's first
// static ("<main" is 5), after which RootAttrs adds attributes; 0 when its
// markup isn't one element, which RootAttrs then leaves alone.
type RootTagNode interface {
	TreeNode
	RootTag() int
}

// renderTreeHTML writes the HTML of n's tree to w.
func renderTreeHTML(ctx context.Context, w io.Writer, n TreeNode) error {
	t, err := n.RenderTree(ctx)
	if err != nil || t == nil {
		return err
	}
	var b strings.Builder
	t.HTMLIn(ctx, &b)
	_, err = io.WriteString(w, b.String())
	return err
}

// treeRoot is a RootTagNode with attributes added to its root element: a
// dynamic after the start tag's name, as a frame's root attributes are.
type treeRoot struct {
	n     RootTagNode
	at    int
	attrs []Attr
}

func (r *treeRoot) Render(ctx context.Context, w io.Writer) error {
	return renderTreeHTML(ctx, w, r)
}

var treeRootStatics sync.Map // key → []string

func (r *treeRoot) RenderTree(ctx context.Context) (*Tree, error) {
	t, err := r.n.RenderTree(ctx)
	if err != nil {
		return nil, err
	}
	if len(t.Statics) == 0 || len(t.Statics[0]) < r.at {
		return nil, fmt.Errorf("ui: a tree's root tag ends at %d, past its first static %q", r.at, t.Statics[0])
	}
	tag := strings.TrimPrefix(t.Statics[0][:r.at], "<")
	h := HTMLRenderer{ctx: ctx}
	var b strings.Builder
	h.w = &b
	el := &Element{Tag: tag}
	for _, a := range r.attrs {
		if err := h.attr(el, a); err != nil {
			return nil, err
		}
	}
	h.flush()
	key := mix(t.Key ^ 0x726f6f7461747472 ^ uint64(len(r.attrs))<<48)
	var statics []string
	if v, ok := treeRootStatics.Load(key); ok {
		statics = v.([]string)
	} else {
		statics = make([]string, 0, len(t.Statics)+1)
		statics = append(statics, t.Statics[0][:r.at], t.Statics[0][r.at:])
		statics = append(statics, t.Statics[1:]...)
		v, _ := treeRootStatics.LoadOrStore(key, statics)
		statics = v.([]string)
	}
	dyn := make([]any, 0, len(t.Dyn)+1)
	dyn = append(dyn, b.String())
	dyn = append(dyn, t.Dyn...)
	return &Tree{Key: key, Statics: statics, Dyn: dyn}, nil
}

// EscapeAttr is the text a Go component writes for a string value of the
// attribute name on an element tag, between its quotes: escaped, a URL
// attribute's value sanitized (href, src, action, …) and a style's
// declarations, as an attribute expression's are.
func EscapeAttr(tag, name, value string) (string, error) {
	v, kind, err := attrValue(context.Background(), tag, name, value)
	if err != nil {
		return "", err
	}
	switch kind {
	case attrOmit, attrBare:
		return "", nil
	case attrRaw:
		return v, nil
	}
	var b strings.Builder
	h := HTMLRenderer{w: &b}
	h.writeEscaped(v)
	h.flush()
	return b.String(), nil
}

// EscapeText is s escaped as a Go component writes text.
func EscapeText(s string) string {
	plain := true
	for i := 0; i < len(s); i++ {
		if htmlSpecial[s[i]] {
			plain = false
			break
		}
	}
	if plain {
		return s
	}
	var b strings.Builder
	h := HTMLRenderer{w: &b}
	h.writeEscaped(s)
	h.flush()
	return b.String()
}
