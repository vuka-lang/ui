package host

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/vuka-lang/ui/v2"
)

// A part is a slow piece of a document (vuka-lang/vuka docs/design/embed-nonlive-parts.md):
// the element that shows a host method's result, and the fallback shown until it
// returns. What a Go page's @ui.Defer method and the elements reading it are:
//
//	part  {"t":"part", "method":"Stats", "as":"stats", "then":<tree>, "fallback":<tree-or-null>,
//	       "error":<tree-or-null>}
//
// method is a host method of the component rendering, called as a computed
// method is (the call frame with Self, the instance's state); its value is bound
// to as in the then tree. A page the engine sends as a document streams the
// part into its first response as the method returns (or the runtime asks for
// it after the page has loaded); a live page runs the method as it renders. The
// error tree shows when the method fails, else a short message.

func init() {
	nodeFields[TPart] = struct{ required, optional []string }{
		[]string{"t", "method", "as", "then"},
		[]string{"fallback", "error"},
	}
}

func (d *Dyn) decodePart(m map[string]json.RawMessage, at string) error {
	for _, f := range []struct {
		name string
		dst  *string
	}{{"method", &d.Method}, {"as", &d.As}} {
		if err := json.Unmarshal(m[f.name], f.dst); err != nil || !isIdent(*f.dst) {
			return fmt.Errorf("%s.%s: %s isn't a name", at, f.name, short(m[f.name]))
		}
	}
	var err error
	if d.Then, err = decodeTree(m["then"], at+".then"); err != nil {
		return err
	}
	for _, t := range []struct {
		name string
		dst  **Tree
	}{{"fallback", &d.Fallback}, {"error", &d.Error}} {
		if raw, ok := m[t.name]; ok && !isNull(raw) {
			if *t.dst, err = decodeTree(raw, at+"."+t.name); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkPart checks a part where it renders: between tags, in a page's tree
// (a template, a layout or a component places no part of its own: the page
// does), the method one of the component's computed methods, each tree
// closing what it opens, the value bound where its then tree reads it.
func (d *Dyn) checkPart(at string, tk *tokenizer, sc *scope) error {
	if d.hc.kind != stText {
		return fmt.Errorf("%s: a part renders between tags, not %s", at, tk.where())
	}
	switch {
	case sc != nil && sc.tpl != nil:
		return fmt.Errorf("%s: a part is the page's, and template %s is not a page: put the part in the page", at, sc.tpl.Name)
	case sc != nil && sc.slots != nil:
		return fmt.Errorf("%s: a part is the page's, and a layout is not a page: put the part in the page", at)
	}
	inner := sc
	if sc != nil {
		in := *sc
		in.inArm = true
		inner = &in
	}
	body := inner
	if sc != nil {
		in := *inner
		in.loops = append(slices.Clip(inner.loops), d.As)
		body = &in
	}
	if err := armBalanced(d.Then, at+".then", *tk, body); err != nil {
		return err
	}
	if d.Fallback != nil {
		if err := armBalanced(d.Fallback, at+".fallback", *tk, inner); err != nil {
			return err
		}
	}
	if d.Error != nil {
		if err := armBalanced(d.Error, at+".error", *tk, inner); err != nil {
			return err
		}
	}
	return nil
}

// part renders a part: the host's method as a deferred part of the request
// (ui.HostPart), its then tree with the value bound, its fallback and its
// error as the arms show them.
func (r *renderer) part(d *Dyn) (any, error) {
	cb, ok := r.bridge.(CallBridge)
	if !ok || r.def == nil {
		return nil, &RenderError{"part " + d.Method, fmt.Errorf("the host takes no call: a part is a method of the host's")}
	}
	var failed error
	arm := func(t *Tree, let *loopVar) ui.Node {
		if t == nil {
			return nil
		}
		return &armNode{r: r, t: t, let: let, fail: &failed}
	}
	req := CallRequest{Self: true, Component: r.def.Name, State: r.state, Name: d.Method}
	run := func(ctx context.Context) (any, error) {
		res, err := cb.Call(ctx, req)
		if err != nil {
			return nil, err
		}
		return Canon(res.Value)
	}
	show := func(v any) ui.Node { return arm(d.Then, &loopVar{name: d.As, item: v}) }
	fb := ui.PartFallback{Pending: arm(d.Fallback, nil), Error: arm(d.Error, nil)}
	node := ui.HostPart(r.of, d.Method+"\x00"+d.As, run, fb, show)
	t, err := ui.BuildTree(r.ctx, node, false)
	if failed != nil {
		return nil, failed
	}
	return t, err
}
