package host

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Deferred groups (vuka-lang/web#185): a component's state fields that
// aren't loaded for its first render. The manifest declares them by
// group —
//
//	"deferred": {"orders": {"fields": ["orders", "total"], "when": "mount"}}
//
// — and the host loads a group with the load call, which the host declares
// it answers with ready's "deferred" cap. A HostComponent is a
// ui.GroupLoader: a session starts its groups as it starts a Go page's
// @ui.Defer groups — once the page joins ("mount"), or once a group's
// fallback is seen ("visible") — runs each load on its own goroutine with
// a copy of the state taken when it started, and gives the instance the
// result where its events run, taking only the group's fields from the
// state the host returned, as a Go loader's copy gives its page only its
// group's fields. Groups load concurrently; their results apply in order
// with the instance's events. A failed load is the group's error, which
// its awaits show.

// When a deferred group loads.
const (
	// WhenMount loads the group once the page's live socket has joined.
	WhenMount = "mount"
	// WhenVisible loads it once its fallback comes near the viewport.
	WhenVisible = "visible"
)

// DeferredGroup is a deferred group of a component: its fields, and when
// it loads ("" is WhenMount).
type DeferredGroup struct {
	Fields []string `json:"fields"`
	When   string   `json:"when,omitempty"`
}

// LoadBridge is a bridge whose host takes the load call: a component's
// deferred groups are loaded through it. A host component of a manifest
// declaring deferred groups needs one; without it a group's load fails,
// as a serving engine refuses such a manifest from a host without the
// deferred cap.
type LoadBridge interface {
	HostBridge
	// Load runs the group's loader against the state (the instance's,
	// copied when the load started) and returns the state it made: only
	// the group's fields are taken from it. An error is the group's,
	// shown by its awaits.
	Load(ctx context.Context, req LoadRequest) (StateResult, error)
}

// LoadRequest is load's params.
type LoadRequest struct {
	Component string         `json:"component"`
	Session   string         `json:"session"`
	State     map[string]any `json:"state"`
	Group     string         `json:"group"`
	// Signals are as an EventRequest's, as the load began.
	Signals map[string]any `json:"signals,omitempty"`
}

// checkDeferred checks the component's deferred groups: names, each with
// fields of its state, none URL-bound, none in two groups, and a when of
// mount or visible.
func (c *Component) checkDeferred(at string) error {
	c.deferredOf, c.deferGroups = nil, nil
	if len(c.Deferred) == 0 {
		return nil
	}
	c.deferredOf = map[string]string{}
	canon := map[string]string{}
	for _, g := range sortedKeys(c.Deferred) {
		dg := c.Deferred[g]
		gat := at + ".deferred." + g
		if !isIdent(g) {
			return fmt.Errorf("%s.deferred: %q isn't a group's name: a letter or _, then letters, digits and _", at, g)
		}
		if other, ok := canon[strings.ToUpper(g[:1])+g[1:]]; ok {
			return fmt.Errorf("%s: groups %s and %s differ only in their first letter's case", gat, other, g)
		}
		canon[strings.ToUpper(g[:1])+g[1:]] = g
		if dg == nil || len(dg.Fields) == 0 {
			return fmt.Errorf("%s.fields: a group defers at least one field", gat)
		}
		switch dg.When {
		case "", WhenMount, WhenVisible:
		default:
			return fmt.Errorf("%s.when: %q, not %q or %q", gat, dg.When, WhenMount, WhenVisible)
		}
		for _, f := range dg.Fields {
			sf, ok := c.State[f]
			switch {
			case !ok:
				return fmt.Errorf("%s.fields: the state declares no field %q%s", gat, f, didYouMean(f, sortedKeys(c.State)))
			case sf.URL != "":
				return fmt.Errorf("%s.fields: %s binds from the URL (%s), and a deferred field is the host's to load", gat, f, sf.URL)
			}
			if other, ok := c.deferredOf[f]; ok {
				return fmt.Errorf("%s.fields: %s is deferred in %s too: a field loads in one group", gat, f, other)
			}
			c.deferredOf[f] = g
		}
		c.deferGroups = append(c.deferGroups, ui.DeferGroup{Name: g, WhenSeen: dg.When == WhenVisible})
	}
	return nil
}

// HasDeferred reports whether a component of m defers a group: its host
// must take the load call.
func (m *Manifest) HasDeferred() bool {
	for _, c := range m.Components {
		if c != nil && len(c.Deferred) > 0 {
			return true
		}
	}
	return false
}

var _ ui.GroupLoader = (*HostComponent)(nil)

// DeferGroups are the component's deferred groups, by name
// (ui.GroupLoader).
func (h *HostComponent) DeferGroups() []ui.DeferGroup {
	if h.def == nil {
		return nil
	}
	return h.def.deferGroups
}

// DeferOwner is the component's name, which a group's errors name.
func (h *HostComponent) DeferOwner() string {
	if h.def == nil {
		return "a host component"
	}
	return h.def.Name
}

// StartGroup begins the load of a group (ui.GroupLoader): the state is
// copied now, and the load call made by run; its result gives the
// instance the group's fields.
func (h *HostComponent) StartGroup(group string) func(context.Context) (func() error, error) {
	if method, ok := h.def.partGroups[group]; ok {
		return h.startPart(group, method)
	}
	st, err := Canon(h.withForms(context.Background(), h.st()))
	if h.st() == nil {
		st, err = map[string]any{}, nil
	}
	session, name, b, sigs := h.session, h.def.Name, h.bridge, h.signalValues()
	return func(ctx context.Context) (func() error, error) {
		if err != nil {
			return nil, fmt.Errorf("host: %s's state: %w", name, err)
		}
		lb, ok := b.(LoadBridge)
		if !ok {
			return nil, &Error{Code: "unknown_method", Message: "the host takes no load: " + name + " defers " + group}
		}
		res, err := lb.Load(ctx, LoadRequest{Component: name, Session: session, State: st.(map[string]any), Group: group, Signals: sigs})
		if err != nil {
			return nil, err
		}
		return func() error { return h.loaded(group, res.State) }, nil
	}
}

// loaded gives the instance the group's fields of the state its load
// returned: the rest of that state is dropped.
func (h *HostComponent) loaded(group string, st map[string]any) error {
	if st == nil {
		return fmt.Errorf("host: %s: the host's load of %s returned no state", h.def.Name, group)
	}
	dg := h.def.Deferred[group]
	if dg == nil {
		return fmt.Errorf("host: %s defers no group %q", h.def.Name, group)
	}
	next := maps.Clone(h.st())
	if next == nil {
		next = map[string]any{}
	}
	for _, f := range dg.Fields {
		v, err := Canon(st[f])
		if err != nil {
			return fmt.Errorf("host: %s's state field %s: %w", h.def.Name, f, err)
		}
		if v == nil {
			delete(next, f)
		} else {
			next[f] = v
		}
	}
	part := map[string]any{}
	for _, f := range dg.Fields {
		if v, ok := next[f]; ok {
			part[f] = v
		}
	}
	if err := h.def.checkState(part); err != nil {
		return err
	}
	h.setState(next, true)
	return nil
}
