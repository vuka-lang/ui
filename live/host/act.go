package host

import (
	"fmt"
	"strings"
)

// Actions (vuka-lang/vuka docs/design/host-engine.md, "Actions"): what a
// caller hands a component's prop to do on an event — a server event, a
// chain of browser commands — written as the slot expression of an event
// binding with "act": true,
//
//	{"slot": {"tree": <the send or js node>, "act": true}}
//
// and which the component forwards to an element with an act node, naming
// the DOM event the element listens to:
//
//	{"t":"act", "p":["OnClick"], "on":"click"}
//
// The binding renders in the caller's scope, as the attribute of that DOM
// event; an act node of a prop the caller left out writes nothing.

// TAct is a component's forwarding of an action prop to an element.
const TAct = "act"

func init() {
	nodeFields[TAct] = struct{ required, optional []string }{[]string{"t", "p", "on"}, nil}
}

func (d *Dyn) checkAct(at string, tk *tokenizer, sc *scope) error {
	if d.hc.kind != stInTag {
		return fmt.Errorf("%s: an action renders between a start tag's attributes, not %s", at, tk.where())
	}
	return sc.check(d.P, at+".p")
}

// act renders the action the path holds as the attribute of the DOM event
// d.On.
func (r *renderer) act(d *Dyn) (any, error) {
	sv, ok := r.path(d.P).(*slotVal)
	if !ok || sv == nil || !sv.act {
		return "", nil
	}
	c := sv.r.capture()
	c.actOn = d.On
	s, err := c.flat(sv.tree)
	if err != nil {
		return nil, &RenderError{"action " + strings.Join(d.P, "."), err}
	}
	return s, nil
}
