package host

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Element reads and bound fields (vuka-lang/vuka#639): what a Go page's
// this.value event arguments and bind:value fields are, for a host's.
//
// An event's argument may be an element read, {"el": "value"}, {"el":
// "checked"} or {"el": {"attr": "data-id"}}: the engine renders it as the
// runtime's read marker, so the browser reads the element when the event
// fires and the host gets what it read among the event's args.
//
// A bindvalue node, {"t": "bindvalue", "field": "q", "pace": null},
// renders the field's value as the element's and the binding that writes
// what is typed back, after the field's debounce ({"bind": {"debounce":
// ms}} in the manifest's state) or the node's pace. The engine applies a
// write to the instance's state itself, as a Go page's bound field is set
// without a handler: the host is called only for a component declaring
// "on_change", once per write, with the change call (ChangeBridge) — the
// state with the write applied and the fields it changed.

// TBindValue is the bindvalue node's type.
const TBindValue = "bindvalue"

// bindEvent is the prefix of a bound field's event name: an instance's
// "<id>:vkbind.<field>" is the write of field. A manifest's event is a
// name, never one with a dot.
const bindEvent = "vkbind."

// ElRead is an element read: one of Value, Checked or Attr.
type ElRead struct {
	Value   bool
	Checked bool
	Attr    string
}

func (r *ElRead) MarshalJSON() ([]byte, error) {
	switch {
	case r.Value:
		return []byte(`"value"`), nil
	case r.Checked:
		return []byte(`"checked"`), nil
	}
	return json.Marshal(struct {
		Attr string `json:"attr"`
	}{r.Attr})
}

// marker is the read as the browser runtime takes it in a push's args:
// {"$read": {"value": true}}, as ui.This.Value() encodes it.
func (r *ElRead) marker() map[string]map[string]any {
	switch {
	case r.Value:
		return map[string]map[string]any{"$read": {"value": true}}
	case r.Checked:
		return map[string]map[string]any{"$read": {"checked": true}}
	}
	return map[string]map[string]any{"$read": {"attr": r.Attr}}
}

func decodeElRead(raw json.RawMessage, at string) (*ElRead, error) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch s {
		case "value":
			return &ElRead{Value: true}, nil
		case "checked":
			return &ElRead{Checked: true}, nil
		}
		return nil, fmt.Errorf("%s: an element read is \"value\", \"checked\" or {\"attr\": name}, not %q", at, s)
	}
	m, err := fields(raw, at, "attr")
	if err != nil {
		return nil, fmt.Errorf("%s (an element read is \"value\", \"checked\" or {\"attr\": name})", err)
	}
	var name string
	if err := json.Unmarshal(m["attr"], &name); err != nil || !isReadAttrName(name) {
		return nil, fmt.Errorf("%s.attr: %s isn't an attribute's name", at, short(m["attr"]))
	}
	return &ElRead{Attr: name}, nil
}

// isReadAttrName reports whether s may name an attribute an element read
// reads: lower-case letters, digits, - and _, from a letter.
func isReadAttrName(s string) bool { return isDOMEvent(s) }

// Pace times a bound field's writes: Kind "debounce" or "throttle".
type Pace struct {
	Kind string `json:"kind"`
	Ms   int64  `json:"ms"`
}

// Bind is a state field's binding (StateField.Bind): Debounce is how
// long, in milliseconds, the browser waits after the last keystroke
// before it sends the write.
type Bind struct {
	Debounce int64 `json:"debounce"`
}

// bindSpec is a bindvalue node's: its field and its pace (nil: the
// field's debounce, which checking the node against its component's
// state notes).
type bindSpec struct {
	Field    string
	Pace     *Pace
	debounce int64
}

func (d *Dyn) decodeBindValue(m map[string]json.RawMessage, at string) error {
	b := &bindSpec{}
	if err := json.Unmarshal(m["field"], &b.Field); err != nil || !isIdent(b.Field) {
		return fmt.Errorf("%s.field: %s isn't a state field's name", at, short(m["field"]))
	}
	if p, ok := m["pace"]; ok && !isNull(p) {
		pm, err := fields(p, at+".pace", "kind", "ms")
		if err != nil {
			return err
		}
		b.Pace = &Pace{}
		if err := json.Unmarshal(pm["kind"], &b.Pace.Kind); err != nil || b.Pace.Kind != "debounce" && b.Pace.Kind != "throttle" {
			return fmt.Errorf("%s.pace.kind: %s, not \"debounce\" or \"throttle\"", at, short(pm["kind"]))
		}
		if err := json.Unmarshal(pm["ms"], &b.Pace.Ms); err != nil || b.Pace.Ms < 0 {
			return fmt.Errorf("%s.pace.ms: %s isn't a number of milliseconds", at, short(pm["ms"]))
		}
	}
	d.bind = b
	return nil
}

func (d *Dyn) checkBindValue(at string, tk *tokenizer, sc *scope) error {
	if d.hc.kind != stInTag {
		return fmt.Errorf("%s: a bindvalue renders between a start tag's attributes, not %s", at, tk.where())
	}
	if t := d.hc.tag; t != "input" && t != "select" && t != "textarea" {
		return fmt.Errorf("%s: a bindvalue binds an input, a select or a textarea, not a <%s>", at, t)
	}
	if sc == nil {
		return nil
	}
	switch {
	case sc.slots != nil:
		return fmt.Errorf("%s: a layout binds no field: layouts are stateless (bind %s in the page)", at, d.bind.Field)
	case sc.tpl != nil:
		return fmt.Errorf("%s: template %s binds no field: a template has params, not state (bind %s in the page)", at, sc.tpl.Name, d.bind.Field)
	case slices.Contains(sc.loops, d.bind.Field):
		return fmt.Errorf("%s: %s is a loop's item: a bindvalue binds a state field", at, d.bind.Field)
	case sc.fields == nil:
		return nil
	}
	f, ok := sc.fields[d.bind.Field]
	if !ok {
		return fmt.Errorf("%s: the component's state declares no field %q", at, d.bind.Field)
	}
	if f.Bind == nil {
		return fmt.Errorf("%s: state field %s isn't bound: declare it {\"bind\": {\"debounce\": ms}} to bind it", at, d.bind.Field)
	}
	d.bind.debounce = f.Bind.Debounce
	return nil
}

// checkBinds checks a component's bound fields: a kind a write converts
// to, a debounce that is no negative time.
func (c *Component) checkBinds(at string) error {
	for _, name := range slices.Sorted(maps.Keys(c.State)) {
		f := c.State[name]
		if f.Bind == nil {
			continue
		}
		switch f.Kind {
		case KindSignal, KindStream, KindPresence, KindUpload:
			return fmt.Errorf("%s.state.%s.bind: a %s field isn't one an input writes", at, name, f.Kind)
		}
		if f.Bind.Debounce < 0 {
			return fmt.Errorf("%s.state.%s.bind.debounce: %d isn't a number of milliseconds", at, name, f.Bind.Debounce)
		}
	}
	return nil
}

// bindValue renders a bindvalue: the field's value as the element's, and,
// in a live session, the binding writing it back.
func (r *renderer) bindValue(d *Dyn) (any, error) {
	b := d.bind
	s, err := text(r.state[b.Field])
	if err != nil {
		return nil, &RenderError{"bindvalue " + b.Field, err}
	}
	v, err := ui.EscapeAttr(d.hc.tag, "value", s)
	if err != nil {
		return nil, &RenderError{"bindvalue " + b.Field, err}
	}
	out := ` value="` + v + `"`
	if r.id == "" {
		return out, nil
	}
	pace := Pace{Kind: "debounce", Ms: b.debounce}
	if b.Pace != nil {
		pace = *b.Pace
	}
	// a pace step, then a push of the field's write without args: the
	// runtime sends the element's value as the event's, as ui.BindValue's
	// binding does
	h, _ := marshal(r.id + ":" + bindEvent + b.Field)
	j := `[["` + pace.Kind + `",{"ms":` + strconv.FormatInt(pace.Ms, 10) + `}],["push",{"h":` + string(h) + `}]]`
	return out + ` data-vk-js-input="` + ui.EscapeText(j) + `"`, nil
}

// ChangeBridge is a bridge whose host takes the change call: what a
// component declaring "on_change" needs (ready's "bind" cap, in a serving
// engine).
type ChangeBridge interface {
	HostBridge
	// Change tells the host the fields a write of the browser's changed:
	// the state with the write applied, the host returning the new state.
	// An error is the engine's error reply to the write, and the instance
	// keeps the state it had before it.
	Change(ctx context.Context, req ChangeRequest) (StateResult, error)
}

// ChangeRequest is change's params: the state with the write applied, and
// the fields it changed.
type ChangeRequest struct {
	Component string         `json:"component"`
	Session   string         `json:"session"`
	State     map[string]any `json:"state"`
	Changed   []string       `json:"changed"`
	// Signals are as an EventRequest's.
	Signals map[string]any `json:"signals,omitempty"`
}

// bindHandler is the handler of a bound field's write, or nil for a
// name that is none.
func (h *HostComponent) bindHandler(name string) func(ctx context.Context, ev ui.Event) error {
	field, ok := strings.CutPrefix(name, bindEvent)
	if !ok || h.def == nil {
		return nil
	}
	f, ok := h.def.State[field]
	if !ok || f.Bind == nil {
		return nil
	}
	return func(ctx context.Context, ev ui.Event) error { return h.write(ctx, field, f.Kind, ev.Value) }
}

// write applies the browser's write of field: the value converted to the
// field's kind, the host told only when the component takes on_change.
func (h *HostComponent) write(ctx context.Context, field string, kind Kind, text string) error {
	v, err := boundValue(kind, text)
	if err != nil {
		return &Error{Code: "invalid", Message: field + ": " + err.Error()}
	}
	if cur, ok := h.state[field]; ok && equalJSON(cur, v) || !ok && v == nil {
		return nil
	}
	st := maps.Clone(h.state)
	if st == nil {
		st = map[string]any{}
	}
	st[field] = v
	if !h.def.OnChange {
		h.setState(st, true)
		return nil
	}
	cb, ok := h.bridge.(ChangeBridge)
	if !ok {
		return fmt.Errorf("host: %s declares on_change, and its host takes no change call", h.def.Name)
	}
	res, err := cb.Change(ctx, ChangeRequest{Component: h.def.Name, Session: h.session, State: h.withForms(ctx, st), Changed: []string{field}, Signals: h.signalValues()})
	if err != nil {
		return err
	}
	if err := h.took(ctx, res, "change"); err != nil {
		return err
	}
	if err := AddFlash(ctx, res.Flash); err != nil {
		return err
	}
	return refreshVars(ctx, h.def.vars, res.Refresh)
}

// boundValue is what the browser sent for a bound field, as its kind
// holds it: a string as typed; a number or a bool parsed, an empty one
// null; any a JSON value when the text is one, else the text.
func boundValue(kind Kind, s string) (any, error) {
	switch kind {
	case KindString:
		return s, nil
	case KindAny:
		var v any
		if t := strings.TrimSpace(s); t != "" && json.Unmarshal([]byte(t), &v) == nil {
			return v, nil
		}
		return s, nil
	}
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	v, err := parseKind(kind, strings.TrimSpace(s))
	if f, ok := v.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
		return nil, fmt.Errorf("%q isn't a number", s)
	}
	return v, err
}

// decodeArgs decodes a send's args: value-or-literals and element reads.
func decodeArgs(raw json.RawMessage, at string) ([]Operand, error) {
	var rs []json.RawMessage
	if err := json.Unmarshal(raw, &rs); err != nil {
		return nil, fmt.Errorf("%s: want a list: %v", at, err)
	}
	out := make([]Operand, len(rs))
	for i, r := range rs {
		ai := fmt.Sprintf("%s[%d]", at, i)
		var m map[string]json.RawMessage
		if json.Unmarshal(r, &m) == nil && m["el"] != nil {
			if len(m) != 1 {
				return nil, fmt.Errorf("%s: an element read has el alone", ai)
			}
			el, err := decodeElRead(m["el"], ai+".el")
			if err != nil {
				return nil, err
			}
			out[i] = Operand{El: el}
			continue
		}
		o, err := decodeOperand(r, ai)
		if err != nil {
			return nil, err
		}
		out[i] = o
	}
	return out, nil
}
