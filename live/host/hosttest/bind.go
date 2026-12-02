package hosttest

import (
	"context"

	"github.com/vuka-lang/ui/v2/live/host"
)

// ChangeFunc is a component's change hook as a host SDK runs it: the
// state with the browser's write applied and the fields it changed in,
// the new state out.
type ChangeFunc func(state map[string]any, changed []string) (map[string]any, error)

// Changing is Fake with change hooks: a host.ChangeBridge (and an
// UpdateBridge, as Fake is) answering the change call by component name,
// recording each call as method "change" (Call.Args the changed fields'
// names). A component it has no func for passes the state through.
type Changing struct {
	*Fake
	Changes map[string]ChangeFunc
}

var (
	_ host.ChangeBridge = (*Changing)(nil)
	_ host.UpdateBridge = (*Changing)(nil)
)

// NewChanging is a host running the behaviors and change hooks.
func NewChanging(bs map[string]Behavior, cs map[string]ChangeFunc) *Changing {
	return &Changing{Fake: NewFake(bs), Changes: cs}
}

func (c *Changing) Change(_ context.Context, req host.ChangeRequest) (host.StateResult, error) {
	args := make([]any, len(req.Changed))
	for i, f := range req.Changed {
		args[i] = f
	}
	c.record(Call{Method: "change", Component: req.Component, Session: req.Session, State: copyState(req.State), Args: args})
	b, err := c.behavior(req.Component)
	if err != nil {
		return host.StateResult{}, err
	}
	st := copyState(req.State)
	if f := c.Changes[req.Component]; f != nil {
		if st, err = f(st, req.Changed); err != nil {
			return host.StateResult{}, &host.Error{Code: "handler_failed", Message: err.Error()}
		}
	}
	return c.result(b, st), nil
}
