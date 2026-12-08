package host

import (
	"context"
	"fmt"
	"slices"

	"github.com/vuka-lang/ui/v2"
)

// Shared components: an embedded component with "shared": true is rendered
// once for every page that shows it, as a Go component embedding
// ui.SharedLive is (package live, Shared). It has one instance per engine,
// whose state every viewer sees: it takes no props, answers no events and
// reads nothing of a viewer. What changes it is a broadcast to the
// component (App.BroadcastShared), which reaches the host as one info call:
// the message is the call's data, its topic the component's name.

// SharedPrefix starts the key a host component is known by as a shared
// fragment.
const SharedPrefix = "host:"

// SharedTopic is the topic a broadcast to the shared host component name
// travels under, through a serving engine's relay too.
func SharedTopic(name string) string { return "\x00shared:" + SharedPrefix + name }

// checkShared checks what a shared component may declare, and what its tree
// may do.
func (c *Component) checkShared(at string) error {
	if !c.Shared {
		return nil
	}
	no := func(format string, args ...any) error {
		return fmt.Errorf("%s: a shared component is rendered once for every page, so it %s", at, fmt.Sprintf(format, args...))
	}
	switch {
	case !c.Embedded:
		return fmt.Errorf("%s: only an embedded component is shared", at)
	case len(c.Events) > 0:
		return no("answers no events (events: %s)", c.Events[0])
	case len(c.Slots) > 0 || c.Children:
		return no("takes no content or slots")
	case c.OnChange:
		return no("takes no bound field's writes (on_change)")
	}
	for _, name := range slices.Sorted(mapKeys(c.State)) {
		f := c.State[name]
		switch {
		case f.Prop:
			return no("takes no props, and %s is one", name)
		case f.URL != "":
			return no("binds no URL, and %s does", name)
		case f.Bind != nil:
			return no("takes no bound field, and %s is one", name)
		}
		switch f.Kind {
		case KindStream, KindPresence, KindUpload, KindForm, KindSignal:
			return no("holds nothing per viewer: %s is a %s field", name, f.Kind)
		}
	}
	return nil
}

// checkSharedTree checks what a shared component's tree reads and binds,
// once it is compiled.
func (c *Component) checkSharedTree(at string) error {
	if !c.Shared {
		return nil
	}
	for _, name := range slices.Sorted(mapKeys(c.uses.vars)) {
		if v := c.vars[name]; v == nil || v.Personal || IsBuiltin(name) {
			return fmt.Errorf("%s: a shared component is rendered once for every page, so it reads nothing of a viewer, and its tree reads %s", at, name)
		}
	}
	return checkSharedNodes(at+".ir", c.IR)
}

func checkSharedNodes(at string, t *Tree) error {
	if t == nil {
		return nil
	}
	for i := range t.D {
		d := &t.D[i]
		at := fmt.Sprintf("%s.d[%d]", at, i)
		switch d.T {
		case TSend, TSubmit, TUpload, TBind, TBindAttr:
			return fmt.Errorf("%s: a shared component answers no events and holds nothing per viewer: %s is not allowed in it", at, d.T)
		case TCall:
			if d.live != nil && d.live.Shared {
				return fmt.Errorf("%s: shared components don't nest: %s is shared", at, d.Component)
			}
		case TJS:
			for _, o := range d.Ops {
				if o.Name == "push" {
					return fmt.Errorf("%s: a shared component answers no events: a pushed command is not allowed in it", at)
				}
			}
		}
		for j, sub := range []*Tree{d.Then, d.Else, d.Tree, d.Children, d.Fallback, d.Error} {
			if err := checkSharedNodes(fmt.Sprintf("%s.%d", at, j), sub); err != nil {
				return err
			}
		}
	}
	return nil
}

// SharedFragment is the key the component is known by as a shared fragment,
// and what builds a fresh instance of it (ui.SharedHost); no key for a
// component that isn't shared.
func (h *HostComponent) SharedFragment() (string, func() ui.Stateful) {
	if h.def == nil || !h.def.Shared {
		return "", nil
	}
	r := h.rw()
	if r.shared == nil {
		def, app := h.def, h.hostApp
		r.shared = &sharedMaker{SharedPrefix + def.Name, func() ui.Stateful {
			n := New(def, app.bridge)
			n.hostApp = app
			return n
		}}
	}
	return r.shared.key, r.shared.make
}

type sharedMaker struct {
	key  string
	make func() ui.Stateful
}

var _ ui.SharedHost = (*HostComponent)(nil)

// SharedMakers are the shared components of the manifest, by the key each is
// known by, with what builds each one's instance: what a serving engine
// registers (live.SharedSet.Register) so a broadcast mounts the component
// before a page shows it.
func (a *App) SharedMakers() map[string]func() ui.Stateful {
	var out map[string]func() ui.Stateful
	for _, c := range a.Manifest.Components {
		if c == nil || !c.Shared {
			continue
		}
		if out == nil {
			out = map[string]func() ui.Stateful{}
		}
		key, mk := a.tag(c, nil).SharedFragment()
		out[key] = mk
	}
	return out
}

// BroadcastShared delivers msg to the shared component of that name: its one
// instance's info call, then one render and one frame for every page showing
// it. It goes through the app's Publish, so across a serving engine's
// replicas too.
func (a *App) BroadcastShared(ctx context.Context, component string, msg any) error {
	c := a.comps[component]
	if c == nil || !c.Shared {
		return fmt.Errorf("host: %s is no shared component of the manifest", component)
	}
	if a.Publish == nil {
		return fmt.Errorf("host: the app has no broadcast to deliver to %s", component)
	}
	return a.Publish(ctx, SharedTopic(component), msg)
}
