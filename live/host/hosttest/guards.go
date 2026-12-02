package hosttest

import (
	"context"
	"maps"

	"github.com/vuka-lang/ui/v2/live/host"
)

// GuardFunc is a guard as a host SDK runs it: the request in, its answer
// out — host.GuardResult{OK: true}, a Redirect, or an Error.
type GuardFunc func(req host.GuardRequest) (host.GuardResult, error)

// Guarded is Fake with guards: a host.GuardBridge (and an UpdateBridge,
// as Fake is) answering the guard call by name, recording each call as
// method "guard" (Call.Event is the guard's name, Call.Params the path
// parameters, Call.URL the page's). A guard it has no func for fails.
type Guarded struct {
	*Fake
	Guards map[string]GuardFunc
}

var (
	_ host.GuardBridge  = (*Guarded)(nil)
	_ host.UpdateBridge = (*Guarded)(nil)
)

// NewGuarded is a host running the behaviors and guards.
func NewGuarded(bs map[string]Behavior, gs map[string]GuardFunc) *Guarded {
	return &Guarded{Fake: NewFake(bs), Guards: gs}
}

func (g *Guarded) Guard(_ context.Context, req host.GuardRequest) (host.GuardResult, error) {
	g.record(Call{Method: "guard", Component: req.Component, URL: req.URL, State: copyState(req.State), Event: req.Guard, Params: maps.Clone(req.Params)})
	f := g.Guards[req.Guard]
	if f == nil {
		return host.GuardResult{}, &host.Error{Code: "unknown_guard", Message: "no guard " + req.Guard}
	}
	return f(req)
}
