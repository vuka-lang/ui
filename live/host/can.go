package host

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/vuka-lang/ui/v2"
)

// ctx.can(ability, record) asks the host: a template tests an ability on a
// record it reads — {if ctx.can("update", order)} — and what the ability
// is, a policy of the host's framework, is the host's to decide, with the
// visitor it is for (Visitor, the "session" capability) and the record as
// the template holds it, JSON. The engine asks once per ability and record
// in a render. With a perm alone, ctx.can("orders.read"), the engine
// matches the visitor's perms itself and asks no one.

// CanBridge is a bridge whose host answers the can call (ready's "can"
// cap in a serving engine), which a manifest whose templates test an
// ability on a record needs.
type CanBridge interface {
	HostBridge
	// Can asks the host whether the visitor may do ability to record.
	Can(ctx context.Context, req CanRequest) (CanResult, error)
}

// CanRequest is can's params: the ability and the record, as the
// template reads it. Visitor is who the render is for (the "session"
// capability); absent without it.
type CanRequest struct {
	Ability string   `json:"ability"`
	Record  any      `json:"record"`
	Visitor *Visitor `json:"visitor,omitempty"`
}

// CanResult is can's result.
type CanResult struct {
	Allowed bool `json:"allowed"`
}

// canRecord is ctx.can(ability, record) for the render: the host's answer,
// kept for the render; false for a missing record (a template testing an
// ability on nothing). Without a host taking the call it is an error: a
// perm alone is the engine's, an ability on a record is the host's.
func (r *renderer) canRecord(ability, record any) (bool, error) {
	name, ok := ability.(string)
	if !ok {
		return false, &EvalError{"can", "takes an ability's name, a string, not " + jsonType(ability)}
	}
	if record == nil || r.ctx == nil {
		return false, nil
	}
	cb, ok := r.bridge.(CanBridge)
	if !ok {
		return false, &EvalError{"can", "ctx.can(" + fmt.Sprintf("%q", name) + ", record) asks the host, and its host takes no can call"}
	}
	enc, err := json.Marshal(record)
	if err != nil {
		return false, &EvalError{"can", "the record doesn't encode: " + err.Error()}
	}
	key := "can\x00" + name + "\x00" + string(enc)
	if got, ok := r.got[key].(bool); ok {
		return got, nil
	}
	ui.ReadPersonal(r.ctx)
	res, err := cb.Can(r.ctx, CanRequest{Ability: name, Record: record})
	if err != nil {
		return false, err
	}
	if r.got == nil {
		r.got = map[string]any{}
	}
	r.got[key] = res.Allowed
	return res.Allowed, nil
}
