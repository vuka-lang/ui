package host

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/internal/track"
)

// One state for a host (vuka-lang/ui docs, "One state", sync.go): a
// signal the manifest marks sync is one logical value with two replicas,
// the browser's and the engine's, every write versioned. The browser's
// dirty value rides each event (ui.Event.States), which the engine applies
// to its replica before it calls the host, passing the host the values in
// its request's signals; the host's own writes come back in its result's
// signals and ride the next render for the browser to adopt, as a Go
// method's write of a ui.State does. The host holds nothing between calls:
// the replica is the engine's, per instance.

// sigCell is the engine's replica of one synced signal.
type sigCell struct {
	cur   any    // the value once a write landed
	has   bool   // a write landed
	ver   uint64 // its version, 0 until a write
	srv   bool   // the last write was the host's: it supersedes the browser's
	lastN uint64 // the last browser write number applied (echo suppression)
}

func (h *HostComponent) cell(name string) *sigCell {
	if h.rr().sig == nil {
		h.rw().sig = map[string]*sigCell{}
	}
	c := h.rr().sig[name]
	if c == nil {
		c = &sigCell{}
		h.rr().sig[name] = c
	}
	return c
}

// signalValues are the synced signals' values a host call carries: those
// written, by field; nil when none is.
func (h *HostComponent) signalValues() map[string]any {
	var out map[string]any
	for name, l := range h.rr().links {
		if l.owner == nil && l.value != nil {
			if out == nil {
				out = map[string]any{}
			}
			out[name] = l.value(nil) // an expression of the parent's signals: its value now
			continue
		}
		if v, ok := l.written(); ok {
			if out == nil {
				out = map[string]any{}
			}
			out[name] = v
		}
	}
	for name, c := range h.rr().sig {
		if h.rr().links[name] != nil {
			continue
		}
		if !c.has {
			continue
		}
		if out == nil {
			out = map[string]any{}
		}
		out[name] = c.cur
	}
	return out
}

// signalName is the field a state key names: "<instance>:<field>:1".
func (h *HostComponent) signalName(key string) (string, bool) {
	rest, ok := strings.CutPrefix(key, h.ID()+":")
	if !ok {
		return "", false
	}
	name, ok := strings.CutSuffix(rest, ":1")
	return name, ok
}

// ApplyStateWrite applies a browser write carried by an event to the
// replica of the synced signal key names (ui.StateSyncer), before the
// event's handler runs. It reports whether the component has the signal;
// a value that isn't the signal's type, or a write to one that isn't
// synced, is an error: the value is the visitor's.
func (h *HostComponent) ApplyStateWrite(key string, w ui.StateWrite) (bool, error) {
	name, ok := h.signalName(key)
	if !ok || h.def == nil {
		return false, nil
	}
	f, ok := h.def.signals[name]
	if !ok {
		return false, nil
	}
	if !f.Sync || f.from != nil {
		return true, fmt.Errorf("host: %s: %s is not a synced signal", h.def.Name, name)
	}
	c := h.cell(name)
	if w.N <= c.lastN {
		return true, nil // already applied: a carry repeated until its echo
	}
	v, err := decodeSignal(f, w.V)
	if err != nil {
		return true, fmt.Errorf("host: %s: signal %s: %w", h.def.Name, name, err)
	}
	c.cur, c.has, c.ver, c.srv, c.lastN = v, true, track.Next(), false, w.N
	return true, nil
}

// takeSignals checks the signals a host call's result wrote and returns
// what applies them: each takes the value as a server write, versioned,
// which the next render carries.
func (h *HostComponent) takeSignals(writes map[string]any) (func(), error) {
	if len(writes) == 0 {
		return func() {}, nil
	}
	vals := make(map[string]any, len(writes))
	owned := map[string]*sigLink{}
	for _, name := range sortedNames(writes) {
		f, ok := h.def.signals[name]
		if l := h.rr().links[name]; l != nil && ok {
			if l.owner == nil || len(l.rest) != 0 {
				return nil, fmt.Errorf("host: %s's result writes %s, a signal its parent passed that isn't a whole signal of an instance: the browser holds it alone", h.def.Name, name)
			}
			f, ok = l.owner.def.signals[l.field]
			owned[name] = l
		}
		switch {
		case !ok:
			return nil, fmt.Errorf("host: %s's result writes signal %q, which its manifest doesn't declare", h.def.Name, name)
		case f.from != nil:
			return nil, fmt.Errorf("host: %s's result writes %s, a derived signal: the browser computes it", h.def.Name, name)
		case !f.Sync:
			return nil, fmt.Errorf("host: %s's result writes signal %s, which isn't synced (sync): the browser holds it alone", h.def.Name, name)
		}
		b, err := json.Marshal(writes[name])
		if err != nil {
			return nil, fmt.Errorf("host: %s's signal %s: %w", h.def.Name, name, err)
		}
		v, err := decodeSignal(f, b)
		if err != nil {
			return nil, fmt.Errorf("host: %s's result writes signal %s: %w", h.def.Name, name, err)
		}
		vals[name] = v
	}
	return func() {
		for name, v := range vals {
			owner, field := h, name
			if l := owned[name]; l != nil {
				owner, field = l.owner, l.field
			}
			c := owner.cell(field)
			c.cur, c.has, c.ver, c.srv = v, true, track.Next(), true
		}
	}, nil
}

// decodeSignal is a signal's value as JSON, canonical, checked against the
// type of the signal's initial value (an initial of null takes any).
func decodeSignal(f StateField, raw json.RawMessage) (any, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err // json's own types: canonical already
	}
	if f.Initial != nil && v != nil && jsonType(f.Initial) != jsonType(v) {
		return nil, fmt.Errorf("%s, not %s", jsonType(v), jsonType(f.Initial))
	}
	return v, nil
}

func sortedNames(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// replica is the replica of a signal as the instance rendering holds it,
// nil without one (outside a session, or a signal nothing wrote).
func (r *renderer) replica(name string) *sigCell {
	if r.host == nil {
		return nil
	}
	return r.host.rr().sig[name]
}

// sigValue is the value of the signal path p as the page renders it: its
// replica's value when a write landed, else its initial value; a derived
// signal's expression over those.
func (r *renderer) sigValue(p Path) any {
	if l := r.links[p[0]]; l != nil {
		return l.value(p[1:])
	}
	f := r.sigs[p[0]]
	var v any
	switch {
	case f.from != nil:
		v = r.eval(f.from)
	default:
		v = f.Initial
		if c := r.replica(p[0]); c != nil && c.has {
			v = c.cur
		}
	}
	return lookup(v, p[1:])
}

// signalKey is the key the browser knows a signal by: the instance's id,
// the field and its count, as a Go component's state keys are; a
// page-scoped signal's is the page's, by the field's name.
func (r *renderer) signalKey(name string) string {
	if r.sigs[name].Scope == ScopePage {
		return "g:" + name
	}
	id := r.id
	if id == "" {
		id = "host"
	}
	return id + ":" + name + ":1"
}

// ref is the binding reference of signal path p, as the runtime reads one:
// {"s": key, "i": value, "p": path}, with what the signal declares of its
// kind: "sy" (synced) and its version, "k" (kept), "sh" (shared), "w" (the
// push of its notify event), and for a derived signal "x", its expression.
func (r *renderer) ref(p Path) (map[string]any, error) {
	if l := r.links[p[0]]; l != nil {
		return l.ref(p[1:])
	}
	f := r.sigs[p[0]]
	m := map[string]any{"s": r.signalKey(p[0])}
	if f.from != nil {
		x, err := r.exprJSON(f.from)
		if err != nil {
			return nil, err
		}
		m["i"], m["x"] = r.sigValue(Path{p[0]}), x
	} else {
		m["i"] = f.Initial
		if c := r.replica(p[0]); c != nil && c.has {
			m["i"] = c.cur
		}
		if f.Sync {
			m["sy"] = 1
			if c := r.replica(p[0]); c != nil && c.ver != 0 {
				m["ver"] = c.ver
				if c.srv {
					m["sw"] = 1
				} else {
					m["bn"] = c.lastN
				}
			}
		}
		if f.Keep != "" {
			m["k"] = f.Keep
		}
		if f.Shared {
			m["sh"] = r.siteOf(p[0])
			if f.Keep != "" {
				m["sh"] = "k:" + f.Keep
			}
		}
		if f.Notify != nil && r.id != "" {
			w, err := r.notifyChain(f.Notify)
			if err != nil {
				return nil, err
			}
			m["w"] = json.RawMessage(w)
		}
	}
	if r.def != nil && developing() {
		m["n"] = r.def.Name + "." + p[0]
	}
	if len(p) > 1 {
		m["p"] = []string(p[1:])
	}
	return m, nil
}

// siteOf is a shared signal's name across tabs: the component's and the
// field's.
func (r *renderer) siteOf(name string) string {
	if r.def == nil {
		return name
	}
	return r.def.Name + "." + name
}

// notifyChain is the push a notify signal runs with each browser write: the
// pace, then the event, its one argument a placeholder the browser fills
// with the value.
func (r *renderer) notifyChain(n *Notify) ([]byte, error) {
	var ops []Op
	args := func(kv ...any) []OpArg {
		var out []OpArg
		for i := 0; i < len(kv); i += 2 {
			j, _ := marshal(kv[i+1])
			out = append(out, OpArg{K: kv[i].(string), V: j})
		}
		return out
	}
	switch {
	case n.Debounce > 0:
		ops = append(ops, Op{Name: "debounce", Args: args("ms", n.Debounce)})
	case n.Throttle > 0:
		ops = append(ops, Op{Name: "throttle", Args: args("ms", n.Throttle)})
	}
	ops = append(ops, Op{Name: "push", Args: args("event", n.Event, "args", []any{map[string]any{"lit": nil}})})
	return r.ops(ops)
}

// developing reports whether the app runs in development: state
// references then carry their fields' names for the toolbar's States panel.
func developing() bool {
	return os.Getenv("VUKA_ENV") == "development" || os.Getenv("VUKA_DEV") == "1" || os.Getenv("VUKA_DEV_DIR") != ""
}

// infoSignals are the signals an info call carries: none for a component
// with a broadcast key, whose viewers share the call and the render, as
// they share the state.
func (h *HostComponent) infoSignals() map[string]any {
	if h.def != nil && h.def.Key != nil {
		return nil
	}
	return h.signalValues()
}
