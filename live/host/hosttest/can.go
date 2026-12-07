package hosttest

import (
	"context"

	"github.com/vuka-lang/ui/v2/live/host"
)

var _ host.CanBridge = (*Fake)(nil)

// Can answers the can call with the component's Can behavior; without one
// the host takes none.
func (f *Fake) Can(_ context.Context, req host.CanRequest) (host.CanResult, error) {
	f.record(Call{Method: "can", Event: req.Ability, Data: req.Record})
	if f.CanFunc == nil {
		return host.CanResult{}, &host.Error{Code: "unknown_method", Message: "the host takes no can"}
	}
	ok, err := f.CanFunc(req.Ability, req.Record)
	if err != nil {
		return host.CanResult{}, &host.Error{Code: "can_failed", Message: err.Error()}
	}
	return host.CanResult{Allowed: ok}, nil
}
