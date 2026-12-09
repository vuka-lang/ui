package host

import (
	"context"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"

	"github.com/vuka-lang/ui/v2"
)

// Embedded live components: a manifest component with "embedded": true is
// placed in a tree by a call node, as a Go page places a stateful
// component. Each placement is an instance of its own — its state and its
// events the host's, identified by its call's place and its key (else its
// position) — whose "prop" fields the placing tree sets.

// checkEmbedded checks what an embedded component may declare.
func (c *Component) checkEmbedded(at string) error {
	no := func(what string) error {
		return fmt.Errorf("%s: an embedded component has no %s: only a routed page does", at, what)
	}
	switch {
	case c.Children && !c.Embedded:
		return no("children")
	case c.Key != nil:
		return no("broadcast key")
	case len(c.Deferred) > 0:
		return no("deferred groups")
	case c.Title != nil || len(c.Crumbs) > 0:
		return no("title or crumbs")
	case len(c.Reads) > 0 || c.Mount != nil:
		return no("engine reads or mount")
	case len(c.Writes) > 0:
		return no("engine writes")
	}
	for _, name := range slices.Sorted(mapKeys(c.State)) {
		f := c.State[name]
		switch f.Kind {
		case KindPresence:
			return fmt.Errorf("%s.state.%s: an embedded component has no %s field: only a routed page does", at, name, f.Kind)
		}
		if f.URL != "" {
			return fmt.Errorf("%s.state.%s: an embedded component binds no URL: its parent sets its props", at, name)
		}
		if f.AutoID && (!f.Prop || f.Kind != KindString) {
			return fmt.Errorf("%s.state.%s: an autoid field is a string prop of an embedded component", at, name)
		}
		if f.Prop {
			switch f.Kind {
			case KindString, KindInt, KindFloat, KindBool, KindAny, KindSignal, KindHTML:
			default:
				return fmt.Errorf("%s.state.%s: a prop is a string, int, float, bool, any or signal field, and this one is %s", at, name, f.Kind)
			}
		}
	}
	return nil
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// props are the prop fields' names, sorted.
func (c *Component) props() []string {
	var out []string
	for n, f := range c.State {
		if f.Prop {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// checkLiveCall checks a call of embedded component c: its args are
// props, literals of their kinds, and it takes no content.
func (d *Dyn) checkLiveCall(at string, c *Component, names []string, sc *scope) error {
	if c.Shared && (len(names) > 0 || d.Children != nil || d.CallKey != nil) {
		return fmt.Errorf("%s: %s is shared, rendered once for every page, so its tag takes no props, content or key: pass per-viewer values to a per-page component that wraps it", at, c.Name)
	}
	if d.Children != nil && !c.Children {
		return fmt.Errorf("%s.children: %s is a live component, which takes no content (\"children\": false)", at, c.Name)
	}
	for _, name := range names {
		if slices.Contains(c.Slots, name) {
			continue
		}
		f, ok := c.State[name]
		if !ok || !f.Prop {
			return fmt.Errorf("%s.args: %s has no prop %q%s", at, c.Name, name, didYouMean(name, c.props()))
		}
		if f.Kind == KindSignal {
			continue // the caller's signal, checked with the call's arguments
		}
		if f.Kind == KindHTML {
			if err := trustedHTML(d.Bind[name], fmt.Sprintf("%s.args.%s", at, name), sc); err != nil {
				return err
			}
			continue
		}
		if o := d.Bind[name]; o.IsLit && o.Lit != nil && !litFits(f.Kind, o.Lit) {
			return fmt.Errorf("%s.args.%s: %s, and %s's %s is a %s prop", at, name, jsonType(o.Lit), c.Name, name, f.Kind)
		}
	}
	d.live = c
	return nil
}

// litFits reports whether a decoded JSON literal is of kind k.
func litFits(k Kind, v any) bool {
	switch x := v.(type) {
	case string:
		return k == KindString || k == KindAny
	case bool:
		return k == KindBool || k == KindAny
	case float64:
		return k == KindFloat || k == KindAny || k == KindInt && x == math.Trunc(x)
	}
	return k == KindAny
}

// live renders a call of an embedded component: a tag of an instance of
// its own, placed by the call's site and key.
func (r *renderer) live(d *Dyn) (any, error) {
	label := "call " + d.Component
	if r.bridge == nil {
		return nil, &RenderError{label, fmt.Errorf("no host bridge to run the component")}
	}
	props := make(map[string]any, len(d.Bind))
	var links map[string]*sigLink
	var slots map[string]any
	for name, o := range d.Bind {
		if slices.Contains(d.live.Slots, name) {
			if slots == nil {
				slots = map[string]any{}
			}
			slots[name] = r.operand(o)
			continue
		}
		if f := d.live.State[name]; f.Kind == KindSignal {
			if links == nil {
				links = map[string]*sigLink{}
			}
			links[name] = r.linkOf(o)
			continue
		}
		v, err := Canon(r.operand(o))
		if err != nil {
			return nil, &RenderError{label, fmt.Errorf("prop %s: %w", name, err)}
		}
		props[name] = v
	}
	if err := d.live.checkState(props); err != nil {
		return nil, &RenderError{label, err}
	}
	var key any
	if d.CallKey != nil {
		v, err := Canon(r.operand(*d.CallKey))
		if err != nil {
			return nil, &RenderError{label, fmt.Errorf("key: %w", err)}
		}
		switch x := v.(type) {
		case string:
			key = x
		case float64:
			if x != math.Trunc(x) || math.Abs(x) >= 1<<53 {
				return nil, &RenderError{label, fmt.Errorf("key: %v isn't a whole number", x)}
			}
			key = int(x)
		default:
			return nil, &RenderError{label, fmt.Errorf("key: a string or a whole number, not %s", jsonType(v))}
		}
	}
	h := New(d.live, r.bridge)
	rw := h.rw()
	rw.props, h.stm, rw.links, rw.slots = props, copyMap(props), links, slots
	if d.Children != nil {
		c, err := r.tree(d.Children)
		if err != nil {
			return nil, err
		}
		h.rw().content = c
	}
	if r.host != nil {
		h.pres, h.ups = r.host.pres, r.host.ups
	}
	t, err := ui.BuildTree(r.context(), &ui.ComponentNode{Site: d.site, Key: key, Props: h}, false)
	if err != nil {
		return nil, &RenderError{label, err}
	}
	return t, nil
}

func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// TagName is the component's name, which the session names its tag by.
func (h *HostComponent) TagName() string {
	if h.def == nil {
		return "HostComponent"
	}
	return h.def.Name
}

// TakeProps is the props its tag gives (live.PropTaker): when they differ
// from the last it took, they are written over the instance's state.
func (h *HostComponent) TakeProps(from ui.Stateful) bool {
	f, ok := from.(*HostComponent)
	if ok {
		h.rw().links = f.rr().links // the parent's signals, as of its latest render
	}
	if !ok {
		return false
	}
	contentChanged := !reflect.DeepEqual(h.rr().content, f.rr().content) || len(f.rr().slots) > 0 || len(h.rr().slots) > 0
	rw := h.rw()
	rw.content, rw.slots = f.rr().content, f.rr().slots
	if reflect.DeepEqual(h.rr().props, f.rr().props) {
		h.rw().onlyContent = contentChanged
		return contentChanged
	}
	h.rw().onlyContent = false
	h.rw().props = f.rr().props
	next := maps.Clone(h.st())
	if next == nil {
		next = map[string]any{}
	}
	for k, v := range f.rr().props {
		next[k] = v
	}
	h.setState(next, true)
	return true
}

// UpdateProps tells the host new props arrived (live.PropsUpdater): its
// update, with the state they changed, when it takes one.
func (h *HostComponent) UpdateProps(ctx context.Context) error {
	ub, ok := h.bridge.(UpdateBridge)
	if !ok || !h.mounted {
		return nil
	}
	if h.rr().onlyContent {
		h.rw().onlyContent = false
		return nil
	}
	u := ""
	if pu := ui.PageURL(ctx); pu != nil {
		u = pu.String()
	}
	res, err := ub.Update(ctx, UpdateRequest{Revision: h.revision(), Component: h.def.Name, Session: h.session, State: h.withForms(ctx, h.st()), URL: u, Params: map[string]string{}, Base: base(ctx), Signals: h.signalValues()})
	if err != nil {
		return err
	}
	if err := h.took(ctx, res, "update"); err != nil {
		return err
	}
	return AddFlash(ctx, res.Flash)
}

// checkEmbeddedSet finds the manifest's embedded components, by name,
// before any tree is checked: a call resolves against them.
func (m *Manifest) checkEmbeddedSet() error {
	m.live = map[string]*Component{}
	for i, c := range m.Components {
		if c == nil {
			continue
		}
		at := fmt.Sprintf("components[%d] (%s)", i, c.Name)
		if !c.Embedded {
			if c.Shared {
				return fmt.Errorf("%s: only an embedded component is shared (\"embedded\": true)", at)
			}
			for _, name := range slices.Sorted(mapKeys(c.State)) {
				if c.State[name].Prop {
					return fmt.Errorf("%s.state.%s: a prop is a field of an embedded component (\"embedded\": true)", at, name)
				}
			}
			continue
		}
		if !isComponentName(c.Name) {
			return fmt.Errorf("%s: an embedded component's name is names joined by dots, like a template's", at)
		}
		for _, t := range m.Templates {
			if t != nil && t.Name == c.Name {
				return fmt.Errorf("%s: a template is named %s too: a call names one or the other", at, c.Name)
			}
		}
		m.live[c.Name] = c
	}
	return nil
}
