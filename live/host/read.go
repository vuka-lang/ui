package host

import (
	"context"
	"encoding/json"
	"fmt"
)

// Read answers a host read a page sent (ui.ParseHostPushCall): the event
// of the component called with args on a fresh instance — no session, its
// state empty — as a Go page's Options call runs
// its method on a fresh receiver, and its reply as the runtime takes it
// ({"options"}, {"value"}, …). The visitor is ctx's, as for any call.
func (a *App) Read(ctx context.Context, component, event string, args []json.RawMessage) (any, error) {
	c := a.comps[component]
	if c == nil || !c.events[event] {
		return nil, fmt.Errorf("host: %s has no event %s to read", component, event)
	}
	vals := make([]any, len(args))
	for i, r := range args {
		if err := json.Unmarshal(r, &vals[i]); err != nil {
			return nil, fmt.Errorf("host: %s.%s: argument %d: %v", component, event, i, err)
		}
	}
	res, err := a.Bridge.Event(ctx, EventRequest{Component: component, State: map[string]any{}, Event: event, Args: vals, Base: base(ctx)})
	if err != nil {
		return nil, err
	}
	h := &HostComponent{def: c}
	p, err := h.checkPushes(res.Pushes, true, "read")
	if err != nil {
		return nil, err
	}
	if p.result == nil {
		return map[string]any{}, nil
	}
	return p.result, nil
}
