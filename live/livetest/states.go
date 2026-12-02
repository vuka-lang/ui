package livetest

import (
	"encoding/json"
	"math"
	"reflect"
	"strconv"
	"strings"
)

// Client state (ui.State, a host component's signals), as the browser
// runtime keeps it: values by key, each set up from the initial value the
// first reference to it carries ("i"), and from then on the browser's.
// Bindings — an attribute's data-vk-b-<name>, a <vk-t>'s data-vk-b — are
// read through the store, so a server patch rendering a state's initial
// value again shows the browser's: the browser's value wins. A chain's
// state_set, state_toggle and state_inc write it, with no round trip.

// sref is a reference to a state: its key, its initial value and a path
// in its value.
type sref struct {
	S string          `json:"s"`
	I json.RawMessage `json:"i"`
	P []string        `json:"p"`
}

// sinit sets up the state r refers to, from its initial value, unless the
// store has it.
func (c *Client) sinit(r sref) {
	if c.states == nil {
		c.states = map[string]any{}
	}
	if _, ok := c.states[r.S]; ok {
		return
	}
	var v any
	if len(r.I) > 0 {
		json.Unmarshal(r.I, &v)
	}
	c.states[r.S] = v
}

func (c *Client) sread(r sref) any {
	c.sinit(r)
	v := c.states[r.S]
	for _, k := range r.P {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func (c *Client) swrite(r sref, v any) {
	c.sinit(r)
	if len(r.P) == 0 {
		c.states[r.S] = v
		return
	}
	var put func(o any, i int) any
	put = func(o any, i int) any {
		if i == len(r.P) {
			return v
		}
		m := map[string]any{}
		if om, ok := o.(map[string]any); ok {
			for k, x := range om {
				m[k] = x
			}
		}
		m[r.P[i]] = put(m[r.P[i]], i+1)
		return m
	}
	c.states[r.S] = put(c.states[r.S], 0)
}

// State is the value the browser keeps under key; false when no binding
// or command has set it up.
func (c *Client) State(key string) (any, bool) {
	v, ok := c.states[key]
	return v, ok
}

// stateOp runs a state_set, state_toggle or state_inc command.
func (c *Client) stateOp(name string, raw json.RawMessage) error {
	var a struct {
		sref
		V  json.RawMessage `json:"v"`
		By float64         `json:"by"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return err
	}
	switch name {
	case "state_set":
		var v any
		json.Unmarshal(a.V, &v)
		c.swrite(a.sref, v)
	case "state_toggle":
		b, _ := c.sread(a.sref).(bool)
		c.swrite(a.sref, !b)
	case "state_inc":
		n, _ := c.sread(a.sref).(float64)
		c.swrite(a.sref, n+a.By)
	}
	return nil
}

// bindStates sets up every state the page's bindings refer to, as the
// runtime binds a page it is given.
func (c *Client) bindStates(root *node) {
	root.walk(func(e *node) bool {
		for _, at := range e.attrs {
			if at[0] == "data-vk-b" || strings.HasPrefix(at[0], "data-vk-b-") {
				var x any
				if json.Unmarshal([]byte(at[1]), &x) == nil {
					c.deps(x)
				}
			}
		}
		return true
	})
}

func (c *Client) deps(x any) {
	switch x := x.(type) {
	case []any:
		for _, y := range x[1:] {
			c.deps(y)
		}
	case map[string]any:
		if r, ok := asRef(x); ok {
			c.sinit(r)
		}
	}
}

func asRef(m map[string]any) (sref, bool) {
	s, ok := m["s"].(string)
	if !ok {
		return sref{}, false
	}
	r := sref{S: s}
	r.I, _ = json.Marshal(m["i"])
	if p, ok := m["p"].([]any); ok {
		for _, k := range p {
			r.P = append(r.P, k.(string))
		}
	}
	return r, true
}

// bound is an element's attribute (or its text, textAttr, for a <vk-t>)
// as its binding shows it; false when it has none.
func (c *Client) bound(e *node, name string) (string, bool, bool) {
	key := "data-vk-b-" + strings.ToLower(name)
	if name == textAttr {
		if e.tag != "vk-t" {
			return "", false, false
		}
		key = "data-vk-b"
	}
	raw, ok := e.attr(key)
	if !ok {
		return "", false, false
	}
	var x any
	if json.Unmarshal([]byte(raw), &x) != nil {
		return "", false, false
	}
	v := c.ev(x)
	if name == textAttr {
		if v == nil {
			return "", true, true
		}
		return jsString(v), true, true
	}
	switch v := v.(type) {
	case bool:
		if strings.HasPrefix(name, "aria-") {
			return strconv.FormatBool(v), true, true
		}
		return "", v, true
	case nil:
		return "", false, true
	}
	return jsString(v), true, true
}

// ev evaluates a binding's expression as the runtime's ev does.
func (c *Client) ev(x any) any {
	switch x := x.(type) {
	case map[string]any:
		if r, ok := asRef(x); ok {
			return c.sread(r)
		}
		return x["v"]
	case []any:
		op, _ := x[0].(string)
		a := func(i int) any { return c.ev(x[i]) }
		switch op {
		case "!":
			return !truthy(a(1))
		case "neg":
			return -num(a(1))
		case "&&":
			if l := a(1); !truthy(l) {
				return l
			}
			return a(2)
		case "||":
			if l := a(1); truthy(l) {
				return l
			}
			return a(2)
		case "==":
			return reflect.DeepEqual(a(1), a(2))
		case "!=":
			return !reflect.DeepEqual(a(1), a(2))
		case "<", "<=", ">", ">=":
			l, r := a(1), a(2)
			ls, lok := l.(string)
			rs, rok := r.(string)
			cmp := 0
			if lok && rok {
				cmp = strings.Compare(ls, rs)
			} else if ln, rn := num(l), num(r); ln < rn {
				cmp = -1
			} else if ln > rn {
				cmp = 1
			}
			return map[string]bool{"<": cmp < 0, "<=": cmp <= 0, ">": cmp > 0, ">=": cmp >= 0}[op]
		case "+":
			l, r := a(1), a(2)
			_, ls := l.(string)
			_, rs := r.(string)
			if ls || rs {
				return jsString(l) + jsString(r)
			}
			return num(l) + num(r)
		case "-":
			return num(a(1)) - num(a(2))
		case "len":
			switch v := a(1).(type) {
			case string:
				return float64(len(v))
			case []any:
				return float64(len(v))
			case map[string]any:
				return float64(len(v))
			}
			return float64(0)
		case "class":
			out := map[string]any{}
			if m, ok := x[1].(map[string]any); ok {
				for k, y := range m {
					out[k] = truthy(c.ev(y))
				}
			}
			return out
		}
		return nil
	}
	return x
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	}
	return true
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case bool:
		if x {
			return 1
		}
		return 0
	case nil:
		return 0
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f
		}
	}
	return math.NaN()
}

func jsString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	j, _ := json.Marshal(v)
	return string(j)
}
