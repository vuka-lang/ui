package host

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// A non-live page ("live": false) is a document: the engine mounts its
// instance for the request, renders its tree and lets it go, sending plain
// HTML with no token, no runtime and no ids. Nothing can reach it after: so it
// has no browser state, no stream, no presence and no deferred field group,
// and no change call, which only a joined page takes. A method the markup never
// sends is no event it needs a connection for (full vuka's rule: a hook or a
// method sent as an event does); a host that emits "live": false answers for its
// markup holding no node that sends one.

// IsStatic reports whether the component is a non-live page.
func (c *Component) IsStatic() bool { return c != nil && c.Live != nil && !*c.Live }

// checkStatic checks what a non-live page may declare.
func (c *Component) checkStatic(at string) error {
	if !c.IsStatic() {
		return nil
	}
	no := func(what string) error {
		return fmt.Errorf("%s: a non-live page (\"live\": false) has no %s: nothing can reach it after it is sent; leave \"live\" out for a live page", at, what)
	}
	switch {
	case c.Embedded:
		return fmt.Errorf("%s: \"live\" is a routed page's: an embedded component is live or not by its page", at)
	case len(c.Deferred) > 0:
		return no("deferred field group")
	case c.OnChange:
		return no("change call")
	}
	for _, name := range sortedKeys(c.State) {
		switch k := c.State[name].Kind; k {
		case KindSignal, KindStream, KindPresence:
			return no(string(k) + " field (" + name + ")")
		}
	}
	return nil
}

// Static is the tag of a non-live page for a serving engine: a node that
// mounts the component, renders its tree and unmounts it, each request.
func (h *HostComponent) Static() ui.Node { return staticNode{h} }

type staticNode struct{ h *HostComponent }

func (n staticNode) Render(ctx context.Context, w io.Writer) error {
	t, err := n.RenderTree(ctx)
	if err != nil {
		return err
	}
	var b strings.Builder
	t.HTMLIn(ctx, &b)
	_, err = io.WriteString(w, b.String())
	return err
}

func (n staticNode) RenderTree(ctx context.Context) (*ui.Tree, error) {
	h := n.h
	if u := ui.PageURL(ctx); u != nil {
		h.FillURL(ctx, u.Query())
	}
	if err := h.mount(ctx); err != nil {
		return nil, err
	}
	defer h.unmountStatic()
	return ui.BuildTree(ctx, h.Render(), false)
}

// unmountStatic tells the host the instance is gone, as a page closing does.
func (h *HostComponent) unmountStatic() {
	if h.bridge != nil && h.session != "" {
		h.bridge.Unmount(context.Background(), UnmountRequest{Component: h.def.Name, Session: h.session, Kept: h.kept})
	}
}
