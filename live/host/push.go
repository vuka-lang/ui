package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"unicode"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/internal/bridge"
	"github.com/vuka-lang/ui/v2/live"
)

// Pushes from handlers (vuka-lang/vuka docs/design/host-engine.md, "Pushes
// from handlers"): what a Go handler does with PushNavigate, PushPatch,
// PushJS, PushEvent, a redirect, and the value a push's Success gets. A
// result of event, info or update may carry them, under the "push" cap;
// the engine runs them in the browser once the reply is applied, as a Go
// handler's pushed commands run, in this order: the commands, the events,
// then the move (patch or navigate). They are checked before the result's
// state is taken: a result pushing what the engine refuses — an op the
// runtime hasn't, an event handler's attribute — fails the call as an
// error reply, the instance keeping its state. A move (navigate, patch) to
// a URL a script mustn't load (javascript:, data:, …) is dropped and the
// call goes on, as a Go handler's redirect to one is; development logs it.

// Pushes are a result's pushes. All are optional.
type Pushes struct {
	// Navigate moves the page to another page, as PushNavigate does;
	// Replace takes the current history entry's place.
	Navigate *Move `json:"navigate,omitempty"`
	// Patch moves the page to another URL of its route, as PushPatch
	// does: a host taking update keeps the instance.
	Patch *Move `json:"patch,omitempty"`
	// JS are commands, the browser runtime's op list as a host build's js
	// node holds it (a JSON array of [name, {args}]), run with This the
	// instance's root, as PushJS's.
	JS json.RawMessage `json:"js,omitempty"`
	// Events are fired on the instance's root once the reply is applied:
	// each as PushEvent does (a "vk:event" for the page's scripts) and as
	// a CustomEvent of its name, bubbling, its detail Detail, for the
	// page's and the window's listeners.
	Events []PushedEvent `json:"events,omitempty"`
	// Result is an event's: what its handler returned, which a push's
	// Success gets (ui.Result), as a Go handler's returned value. Null or
	// absent: none. An info's or an update's result has none.
	Result json.RawMessage `json:"result,omitempty"`
	// Reply is an event's result already as the runtime takes it, one of
	// {"value"}, {"fields"}, {"options"}, {"html"} or {"js"}: what a host
	// calling Go methods itself encodes with ui.EncodeResult, as a Go
	// handler's reply carries it. An event has Result or Reply, not both.
	Reply json.RawMessage `json:"reply,omitempty"`
}

// Move is a navigation a result pushes: its URL, a path or an http or
// https URL.
type Move struct {
	URL     string `json:"url"`
	Replace bool   `json:"replace,omitempty"`
}

// PushedEvent is an event a result fires in the browser.
type PushedEvent struct {
	Name   string `json:"name"`
	Detail any    `json:"detail,omitempty"`
}

// Any reports whether p pushes anything, a result aside.
func (p Pushes) Any() bool {
	return p.Navigate != nil || p.Patch != nil || len(p.JS) > 0 && !isNull(p.JS) || len(p.Events) > 0
}

// pushed is a result's pushes, checked: the ops to push and the result
// to reply with.
type pushed struct {
	ops    []byte // a JSON array of the runtime's ops; nil: none
	result any    // {"value": …} or {"fields": …}; nil: none
}

// jsOps are the runtime's ops a result's js may hold. A push, an open
// and the state ops need what only a render knows (an instance's handler
// ids, a signal's key): a host's pushed commands don't take them yet.
var jsOps = map[string]bool{
	"add_class": true, "remove_class": true, "toggle_class": true,
	"set_attr": true, "remove_attr": true, "toggle_attr": true,
	"show": true, "hide": true, "toggle": true, "transition": true, "remove": true,
	"focus": true, "focus_first": true, "push_focus": true, "pop_focus": true,
	"dispatch": true, "exec": true, "set_text": true, "set_value": true,
	"scroll_to": true, "copy": true, "copy_text": true, "close": true,
	"reload": true, "navigate": true, "patch": true,
}

// checkPushes checks p, a result of what (an event when event is set),
// and is what it pushes: an error for what the engine refuses.
func (h *HostComponent) checkPushes(p Pushes, event bool, what string) (*pushed, error) {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("host: %s's %s result: "+format, append([]any{h.def.Name, what}, args...)...)
	}
	out := &pushed{}
	if len(p.Result) > 0 && !isNull(p.Result) {
		if !event {
			return nil, fail("a result is an event's, which a push's Success gets")
		}
		var v any
		if err := json.Unmarshal(p.Result, &v); err != nil {
			return nil, fail("result: %v", err)
		}
		out.result = resultValue(v)
	}
	if len(p.Reply) > 0 && !isNull(p.Reply) {
		if !event {
			return nil, fail("a reply is an event's, which a push's Success gets")
		}
		if out.result != nil {
			return nil, fail("result and reply: an event replies once")
		}
		if err := checkReply(p.Reply); err != nil {
			return nil, fail("reply: %v", err)
		}
		out.result = json.RawMessage(bytes.TrimSpace(p.Reply))
	}
	if p.Navigate != nil && p.Patch != nil {
		return nil, fail("navigate and patch: a result moves the page once")
	}
	var ops []json.RawMessage
	if len(p.JS) > 0 && !isNull(p.JS) {
		var raw []json.RawMessage
		if err := json.Unmarshal(p.JS, &raw); err != nil {
			return nil, fail("js: want a list of ops, [name, {args}]: %v", err)
		}
		for i, r := range raw {
			if err := checkPushedOp(r); err != nil {
				if errors.Is(err, errUnsafeMove) {
					devDropped("host: %s's %s result: js[%d]: %v: dropped, as a Go handler's is", h.def.Name, what, i, err)
					continue
				}
				return nil, fail("js[%d]: %v", i, err)
			}
			ops = append(ops, r)
		}
	}
	for i, e := range p.Events {
		if err := eventName(e.Name); err != nil {
			return nil, fail("events[%d]: %v", i, err)
		}
		d, err := Canon(e.Detail)
		if err != nil {
			return nil, fail("events[%d] (%s): detail: %v", i, e.Name, err)
		}
		ops = append(ops,
			op("dispatch", map[string]any{"event": "vk:event", "bubbles": false, "detail": map[string]any{"name": e.Name, "payload": d}}),
			op("dispatch", map[string]any{"event": e.Name, "bubbles": true, "detail": d}))
	}
	for _, m := range []struct {
		name string
		mv   *Move
	}{{"patch", p.Patch}, {"navigate", p.Navigate}} {
		if m.mv == nil {
			continue
		}
		if m.mv.URL == "" {
			return nil, fail("%s: a move names its URL (url)", m.name)
		}
		if !ui.LoadableURL(m.mv.URL) {
			// dropped, as a Go handler's redirect to such a URL is
			// (live.Session) and the runtime refuses a sanitized one
			devDropped("host: %s's %s result: %s to %q dropped: a URL a script mustn't load; a path or an http or https URL", h.def.Name, what, m.name, m.mv.URL)
			continue
		}
		args := map[string]any{"href": m.mv.URL}
		if m.mv.Replace {
			args["replace"] = true
		}
		ops = append(ops, op(m.name, args))
	}
	if len(ops) > 0 {
		var b bytes.Buffer
		b.WriteByte('[')
		for i, o := range ops {
			if i > 0 {
				b.WriteByte(',')
			}
			b.Write(bytes.TrimSpace(o))
		}
		b.WriteByte(']')
		out.ops = b.Bytes()
	}
	return out, nil
}

func op(name string, args map[string]any) json.RawMessage {
	j, _ := marshal([]any{name, args})
	return j
}

// replyKeys are the members a Reply holds one of.
var replyKeys = map[string]bool{"value": true, "fields": true, "options": true, "html": true, "js": true}

// checkReply checks a Reply: an object of one member the runtime takes,
// its commands ones a pushed command may be.
func checkReply(raw json.RawMessage) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return fmt.Errorf("an object, not %s", short(raw))
	}
	if len(m) != 1 {
		return fmt.Errorf("one of value, fields, options, html or js, not %s", short(raw))
	}
	for k, v := range m {
		if !replyKeys[k] {
			return fmt.Errorf("%q isn't a member the runtime takes: value, fields, options, html or js", k)
		}
		if k != "js" {
			continue
		}
		var ops []json.RawMessage
		if err := json.Unmarshal(v, &ops); err != nil {
			return fmt.Errorf("js: want a list of ops, [name, {args}]: %v", err)
		}
		for i, o := range ops {
			if err := checkPushedOp(o); err != nil {
				return fmt.Errorf("js[%d]: %v", i, err)
			}
		}
	}
	return nil
}

// errUnsafeMove is a pushed move (navigate, patch) to a URL a script
// mustn't load: the move is dropped, as a Go handler's redirect to one is,
// and the call goes on.
var errUnsafeMove = errors.New("a URL a script mustn't load")

// devDropped logs, in development (VUKA_ENV=development, VUKA_DEV=1,
// under vuka run), what a result pushed and the engine dropped.
func devDropped(format string, args ...any) {
	if development() {
		log.Printf(format, args...)
	}
}

// development reports whether the app runs in development (VUKA_ENV=
// development, VUKA_DEV=1, under vuka run).
func development() bool {
	return os.Getenv("VUKA_ENV") == "development" || os.Getenv("VUKA_DEV") == "1" || os.Getenv("VUKA_DEV_DIR") != ""
}

// checkPushedOp checks one op of a result's js: [name, {args}], an op the
// runtime has and a host's pushes take, its URLs ones a script may load
// and its attributes none an event handler or srcdoc is.
func checkPushedOp(raw json.RawMessage) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil || len(parts) != 2 {
		return fmt.Errorf("an op is [name, {args}], not %s", short(raw))
	}
	var name string
	if err := json.Unmarshal(parts[0], &name); err != nil {
		return fmt.Errorf("an op's name is a string, not %s", short(parts[0]))
	}
	var args map[string]any
	if err := json.Unmarshal(parts[1], &args); err != nil || args == nil {
		return fmt.Errorf("%s: its args are an object, not %s", name, short(parts[1]))
	}
	if !jsOps[name] {
		switch name {
		case "push", "open", "state_set", "state_toggle", "state_inc":
			return fmt.Errorf("%s: a pushed command can't %s (its handler or signal is a render's to resolve): render the chain in the markup", name, name)
		}
		return fmt.Errorf("%q isn't an op of the browser runtime", name)
	}
	str := func(k string) string { s, _ := args[k].(string); return s }
	switch name {
	case "navigate", "patch":
		if h := str("href"); !ui.LoadableURL(h) {
			return fmt.Errorf("%s to %q: %w", name, h, errUnsafeMove)
		}
	case "set_attr", "remove_attr", "toggle_attr":
		n := strings.ToLower(str("name"))
		if n == "" || strings.HasPrefix(n, "on") || n == "srcdoc" {
			return fmt.Errorf("%s %q: the commands don't set event handler attributes or srcdoc", name, str("name"))
		}
		if urlAttrName(n) {
			vals := []any{args["value"]}
			if vs, ok := args["values"].([]any); ok {
				vals = vs
			}
			for _, v := range vals {
				if s, ok := v.(string); ok && !ui.LoadableURL(s) {
					return fmt.Errorf("%s %s to %q: a URL a script mustn't load", name, n, s)
				}
			}
		}
	}
	return nil
}

// eventName checks a pushed event's name: what a CustomEvent may be
// named, outside the runtime's own vk: events.
func eventName(n string) error {
	if n == "" || len(n) > 128 {
		return fmt.Errorf("an event's name is 1 to 128 characters, not %q", n)
	}
	for _, r := range n {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("an event's name has no spaces or control characters: %q", n)
		}
	}
	if strings.HasPrefix(n, "vk:") {
		return fmt.Errorf("%q: the vk: events are the runtime's", n)
	}
	return nil
}

// resultValue is an event's result as the runtime takes a Go handler's:
// an object's members as {"fields"}, any other value as {"value"}, its
// text (a number's shortest form, true or false, a list's JSON); none
// for null.
func resultValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case map[string]any:
		return map[string]any{"fields": x}
	}
	s, _ := text(v)
	return map[string]any{"value": s}
}

// apply pushes what p holds to the browser with the reply.
func (h *HostComponent) apply(p *pushed) {
	if p == nil || len(p.ops) == 0 {
		return
	}
	if c, ok := bridge.RawJS(p.ops).(ui.Commands); ok {
		h.PushJS(c)
	}
}

// EventResultByName is the handler of the event name, as EventByName's,
// returning the result its host's reply carries (live.ResultEvents): a
// push's Success gets it.
func (h *HostComponent) EventResultByName(name string) live.EventResultFunc {
	if strings.HasPrefix(name, rowFormEventPrefix) {
		return h.rowFormResult(name)
	}
	if h.def == nil || !h.def.events[name] {
		return nil
	}
	return func(ctx context.Context, ev ui.Event) (any, error) {
		if err := h.event(ctx, name, ev); err != nil {
			return nil, err
		}
		p := h.rr().pushed
		if p == nil {
			return nil, nil
		}
		h.rw().pushed = nil
		return p.result, nil
	}
}

// CheckPushes checks p as an info's or an update's result's pushes are
// checked: what the engine refuses of them is the error.
func CheckPushes(p Pushes) error {
	h := &HostComponent{def: &Component{Name: "the component"}}
	_, err := h.checkPushes(p, false, "info")
	return err
}
