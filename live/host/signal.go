package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/a-h/templ"
	"github.com/vuka-lang/ui/v2"
)

// JS command chains and signals (vuka-lang/vuka docs/design/host-engine.md,
// "Chains and signals"). A js node is an on… attribute's chain: the op list
// the browser runtime runs, as the Go backend encodes it, which the engine
// renders as the runtime's data-vk-js-<event> attribute, resolving what
// only a render knows — a push's handler and its state arguments, a
// signal's key and initial value. A signal is a component's state field of
// kind "signal": the browser keeps it, from its manifest's initial value,
// and it is never part of the state the host sees. Its reads are bindings
// (a bind node between tags, a battr node an attribute) the engine renders
// as the runtime's data-vk-b / data-vk-b-<name> with their values at
// render, so they follow the signal in the browser; its writes are a
// chain's state ops. A server patch renders a signal's initial value again,
// and the runtime puts the browser's back: the browser's value wins.

// Op is a command of a js node: its name and its arguments, in order, each
// the JSON the browser takes but for those the engine resolves.
type Op struct {
	Name string
	Args []OpArg
}

// OpArg is a command's argument.
type OpArg struct {
	K string
	V json.RawMessage
}

func (o Op) get(k string) (json.RawMessage, bool) {
	for _, a := range o.Args {
		if a.K == k {
			return a.V, true
		}
	}
	return nil, false
}

// Expr is a binding's expression: a literal, a state path (its value at
// render), a signal's read, or an operation of the runtime's.
type Expr struct {
	Lit   any
	IsLit bool
	P     Path
	Sig   Path
	// SigVal is a server read of a synced signal: its replica's value at
	// render, as the host would be given it (signalsync.go).
	SigVal Path
	Op     string
	Args   []Expr
	// Link is a url expression, a link to a route by name (routes.go):
	// the server's to evaluate.
	Link *Link
	// Call is a call expression, a function of the host's run where the
	// template renders (call.go): the server's to evaluate.
	Call *CallExpr
	// Slot is markup a caller writes between a component's tags, handed to
	// it as a value (slots.go): the server's to evaluate.
	Slot *SlotArg
}

// exprOps are an Expr's operations by their operand count; the runtime's
// own (live.js ev), less those only client components use.
//
// "can" (ctx.can, context.go) is the server's alone: the browser holds no
// identity, so a signal binding's expression takes none. It takes a perm,
// or an ability and the record it is asked of (can.go).
var exprOps = map[string]int{"can": 1, "!": 1, "neg": 1, "len": 1, "&&": 2, "||": 2, "==": 2, "!=": 2, "<": 2, "<=": 2, ">": 2, ">=": 2, "+": 2, "-": 2, "*": 2}

// passOps are the commands a js node carries as they are: the browser
// runtime's (ui.Commands' encoding).
var passOps = setOf("add_class remove_class toggle_class set_attr remove_attr toggle_attr show hide toggle transition remove focus focus_first push_focus pop_focus dispatch exec copy copy_text scroll_to set_value set_text patch navigate reload debounce throttle key prevent stop once optimistic confirm if else_if else end busy call")

// stateOps are the commands writing a signal.
var stateOps = setOf("state_set state_toggle state_inc")

func setOf(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

func decodeOps(raw json.RawMessage, at string) ([]Op, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%s: want a list of ops: %v", at, err)
	}
	out := make([]Op, len(list))
	for i, r := range list {
		oat := fmt.Sprintf("%s[%d]", at, i)
		var pair []json.RawMessage
		if err := json.Unmarshal(r, &pair); err != nil || len(pair) != 2 {
			return nil, fmt.Errorf("%s: an op is [name, {args}], not %s", oat, short(r))
		}
		if err := json.Unmarshal(pair[0], &out[i].Name); err != nil {
			return nil, fmt.Errorf("%s: an op's name is a string, not %s", oat, short(pair[0]))
		}
		name := out[i].Name
		if !passOps[name] && !stateOps[name] && name != "push" {
			return nil, fmt.Errorf("%s: unknown command %q", oat, name)
		}
		oat += " (" + name + ")"
		args, err := orderedObject(pair[1])
		if err != nil {
			return nil, fmt.Errorf("%s: %v", oat, err)
		}
		out[i].Args = args
		if err := checkOp(out[i], oat); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// orderedObject is a JSON object's members in their order.
func orderedObject(b []byte) ([]OpArg, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return nil, fmt.Errorf("its args are an object, not %s", short(b))
	}
	out := []OpArg{}
	seen := map[string]bool{}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		key := k.(string)
		if seen[key] {
			return nil, fmt.Errorf("%q twice", key)
		}
		seen[key] = true
		var c bytes.Buffer
		if err := json.Compact(&c, v); err != nil {
			return nil, err
		}
		out = append(out, OpArg{K: key, V: c.Bytes()})
	}
	return out, nil
}

// checkOp checks the arguments the engine resolves, and those a command
// may never take: an event handler's attribute, a script URL is sanitized
// at render.
func checkOp(o Op, at string) error {
	switch o.Name {
	case "push":
		ev, ok := o.get("event")
		var name string
		if !ok || json.Unmarshal(ev, &name) != nil || !isIdent(name) {
			return fmt.Errorf("%s: a push names its event (event)", at)
		}
		for _, a := range o.Args {
			switch a.K {
			case "event":
			case "args":
				if _, err := decodeChainArgs(a.V, at+".args"); err != nil {
					return err
				}
			case "before", "on_ok", "on_error", "after":
				if _, err := decodeOps(a.V, at+"."+a.K); err != nil {
					return err
				}
			case "timeout":
				var n float64
				if json.Unmarshal(a.V, &n) != nil || n < 0 {
					return fmt.Errorf("%s.timeout: want milliseconds", at)
				}
			case "keep", "result", "read":
				var b bool
				if json.Unmarshal(a.V, &b) != nil {
					return fmt.Errorf("%s.%s: want a bool", at, a.K)
				}
			case "into":
				// a target, as a command's "to": a selector, or a ref, a
				// closest or an inner the runtime finds
				var t any
				if json.Unmarshal(a.V, &t) != nil {
					return fmt.Errorf("%s.into: want a target", at)
				}
				switch t.(type) {
				case string, map[string]any:
				default:
					return fmt.Errorf("%s.into: want a target", at)
				}
			case "mode":
				var m string
				if json.Unmarshal(a.V, &m) != nil || m != "append" && m != "prepend" {
					return fmt.Errorf("%s.mode: want \"append\" or \"prepend\"", at)
				}
			default:
				return fmt.Errorf("%s: unknown field %q (a push takes event, args, read, result, into, mode, before, on_ok, on_error, after, timeout, keep)", at, a.K)
			}
		}
	case "state_set", "state_toggle", "state_inc":
		allowed := map[string][]string{"state_set": {"sig", "v"}, "state_toggle": {"sig"}, "state_inc": {"sig", "by"}}[o.Name]
		for _, a := range o.Args {
			if !slices.Contains(allowed, a.K) {
				return fmt.Errorf("%s: unknown field %q (it takes %s)", at, a.K, strings.Join(allowed, ", "))
			}
		}
		for _, k := range allowed {
			v, ok := o.get(k)
			if !ok {
				return fmt.Errorf("%s: missing %q", at, k)
			}
			switch k {
			case "sig":
				if _, err := decodePath(v, at+".sig"); err != nil {
					return err
				}
			case "v":
				if _, err := decodeOperand(v, at+".v"); err != nil {
					return err
				}
			case "by":
				var n float64
				if json.Unmarshal(v, &n) != nil {
					return fmt.Errorf("%s.by: want a number", at)
				}
			}
		}
	case "set_value", "set_text":
		key := map[string]string{"set_value": "value", "set_text": "text"}[o.Name]
		v, ok := o.get(key)
		if !ok {
			return fmt.Errorf("%s: missing %q", at, key)
		}
		if _, err := decodeArg(v, at+"."+key); err != nil {
			return err
		}
	case "call":
		if v, ok := o.get("args"); ok {
			if _, err := decodeChainArgs(v, at+".args"); err != nil {
				return err
			}
		}
	case "reload":
		if v, ok := o.get("sel"); ok && !jsonString(v) {
			a, err := decodeArg(v, at+".sel")
			if err != nil {
				return err
			}
			if a.read != nil {
				return fmt.Errorf("%s.sel: a region's id is no element read", at)
			}
		}
	case "set_attr", "remove_attr", "toggle_attr":
		var name string
		v, _ := o.get("name")
		if json.Unmarshal(v, &name) != nil || name == "" || strings.ContainsAny(name, " \t\n\f\r\"'>/=\x00") {
			return fmt.Errorf("%s: name: not an attribute's name", at)
		}
		if l := strings.ToLower(name); strings.HasPrefix(l, "on") || l == "srcdoc" {
			return fmt.Errorf("%s: %s: commands don't set event handler attributes or srcdoc", at, name)
		}
	}
	return nil
}

// arg is a push's or a call's argument, or a set_value's or set_text's
// value: an operand, or an element read the browser makes.
type arg struct {
	op   Operand
	read json.RawMessage // {"$read": …} as it is
}

func decodeChainArgs(raw json.RawMessage, at string) ([]arg, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%s: want a list: %v", at, err)
	}
	out := make([]arg, len(list))
	for i, r := range list {
		a, err := decodeArg(r, fmt.Sprintf("%s[%d]", at, i))
		if err != nil {
			return nil, err
		}
		out[i] = a
	}
	return out, nil
}

func decodeArg(raw json.RawMessage, at string) (arg, error) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) == nil && len(m) == 1 && m["$read"] != nil {
		return arg{read: raw}, nil
	}
	o, err := decodeOperand(raw, at)
	if err != nil {
		return arg{}, fmt.Errorf("%s, or an element read {\"$read\":…}", err)
	}
	return arg{op: o}, nil
}

func decodeExpr(raw json.RawMessage, at string) (*Expr, error) {
	m, err := fields(raw, at, "lit", "p", "sig", "op", "args", "url", "query", "path", "call", "then", "self", "on", "slot", "sigval")
	if err != nil {
		return nil, fmt.Errorf("%s (an expression is {\"lit\"}, {\"p\"}, {\"sig\"}, {\"op\",\"args\"} or {\"url\"})", err)
	}
	x := &Expr{}
	switch {
	case m["slot"] != nil:
		if x.Slot, err = decodeSlotArg(m["slot"], at+".slot"); err != nil {
			return nil, err
		}
	case m["call"] != nil:
		if x.Call, err = decodeCall(m, at); err != nil {
			return nil, err
		}
	case m["then"] != nil:
		return nil, fmt.Errorf("%s: then is a call's", at)
	case m["url"] != nil:
		if x.Link, err = decodeLink(m, at); err != nil {
			return nil, err
		}
	case m["query"] != nil || m["path"] != nil:
		return nil, fmt.Errorf("%s: query and path are a link's, {\"url\"}", at)
	case m["op"] != nil:
		if len(m) != 2 || m["args"] == nil {
			return nil, fmt.Errorf("%s: an operation has op and args", at)
		}
		if err := json.Unmarshal(m["op"], &x.Op); err != nil {
			return nil, fmt.Errorf("%s.op: want a string", at)
		}
		n, ok := exprOps[x.Op]
		if !ok {
			if n, ok = serverOps[x.Op]; !ok {
				return nil, fmt.Errorf("%s.op: %q isn't one of the runtime's operations", at, x.Op)
			}
		}
		var args []json.RawMessage
		if err := json.Unmarshal(m["args"], &args); err != nil || n >= 0 && len(args) != n && !(x.Op == "can" && len(args) == 2) || x.Op == "object" && len(args)%2 != 0 {
			if x.Op == "can" {
				return nil, fmt.Errorf("%s.args: can takes a perm, or an ability and a record", at)
			}
			return nil, fmt.Errorf("%s.args: %s takes %d operands", at, x.Op, n)
		}
		for i, a := range args {
			e, err := decodeExpr(a, fmt.Sprintf("%s.args[%d]", at, i))
			if err != nil {
				return nil, err
			}
			x.Args = append(x.Args, *e)
		}
	case len(m) != 1:
		return nil, fmt.Errorf("%s: an expression has one of lit, p, sig, op", at)
	case m["sigval"] != nil:
		if x.SigVal, err = decodePath(m["sigval"], at+".sigval"); err != nil {
			return nil, err
		}
	case m["sig"] != nil:
		if x.Sig, err = decodePath(m["sig"], at+".sig"); err != nil {
			return nil, err
		}
	case m["p"] != nil:
		if x.P, err = decodePath(m["p"], at+".p"); err != nil {
			return nil, err
		}
	default:
		if err := json.Unmarshal(m["lit"], &x.Lit); err != nil {
			return nil, fmt.Errorf("%s.lit: %v", at, err)
		}
		x.IsLit = true
	}
	return x, nil
}

func (d *Dyn) decodeChain(m map[string]json.RawMessage, at string) error {
	var err error
	switch d.T {
	case TJS:
		if err := json.Unmarshal(m["on"], &d.On); err != nil || !isDOMEvent(d.On) {
			return fmt.Errorf("%s.on: %s isn't a DOM event's name", at, short(m["on"]))
		}
		d.Ops, err = decodeOps(m["ops"], at+".ops")
		return err
	case TBindAttr:
		if err := json.Unmarshal(m["name"], &d.Name); err != nil || d.Name == "" || strings.ContainsAny(d.Name, " \t\n\f\r\"'>/=\x00") {
			return fmt.Errorf("%s.name: %s isn't an attribute's name", at, short(m["name"]))
		}
		if l := strings.ToLower(d.Name); strings.HasPrefix(l, "on") || l == "srcdoc" || l == "key" || l == "ref" {
			return fmt.Errorf("%s.name: %s can't read a signal", at, d.Name)
		}
	}
	d.X, err = decodeExpr(m["x"], at+".x")
	return err
}

// checkChain checks a js, bind or battr node where it stands.
func (d *Dyn) checkChain(at string, tk *tokenizer, sc *scope) error {
	switch d.T {
	case TJS:
		if d.hc.kind != stInTag {
			return fmt.Errorf("%s: a chain renders between a start tag's attributes, not %s", at, tk.where())
		}
		return checkOps(d.Ops, at+".ops", sc)
	case TBind:
		if d.hc.kind != stText {
			return fmt.Errorf("%s: a binding renders between tags, not %s", at, tk.where())
		}
	case TBindAttr:
		if d.hc.kind != stInTag {
			return fmt.Errorf("%s: a bound attribute renders between a start tag's attributes, not %s", at, tk.where())
		}
	}
	return checkExpr(d.X, at+".x", sc)
}

func checkExpr(x *Expr, at string, sc *scope) error {
	switch {
	case x.Call != nil:
		return checkCall(x.Call, at, sc)
	case x.Link != nil:
		return checkLink(x.Link, at, sc)
	case x.Op == "can":
		return fmt.Errorf("%s: ctx.can is the server's, and a signal binding is evaluated by the browser, which holds no identity: test it in an if around the binding", at)
	case serverOps[x.Op] != 0:
		return fmt.Errorf("%s: %s is the server's operation, and a signal binding is evaluated by the browser, which takes !, -, &&, ||, comparisons, + and len: compute the value on the server", at, x.Op)
	case x.Op != "":
		for i := range x.Args {
			if err := checkExpr(&x.Args[i], fmt.Sprintf("%s.args[%d]", at, i), sc); err != nil {
				return err
			}
		}
	case x.SigVal != nil:
		return fmt.Errorf("%s.sigval: a server read of a signal renders on the server, and a signal binding is evaluated by the browser: read the signal itself", at)
	case x.Sig != nil:
		return sc.signal(x.Sig, at+".sig", "")
	case x.P != nil:
		return sc.check(x.P, at+".p")
	}
	return nil
}

func checkOps(ops []Op, at string, sc *scope) error {
	for i, o := range ops {
		oat := fmt.Sprintf("%s[%d] (%s)", at, i, o.Name)
		switch o.Name {
		case "push":
			ev, _ := o.get("event")
			var name string
			json.Unmarshal(ev, &name)
			if sc != nil && sc.slots != nil {
				return fmt.Errorf("%s: a layout binds no events: layouts are stateless (push %s from the page)", oat, name)
			}
			if sc != nil && sc.events != nil && !sc.events[name] {
				return fmt.Errorf("%s: event %q isn't one the component declares (events)", oat, name)
			}
			if v, ok := o.get("args"); ok {
				args, _ := decodeChainArgs(v, oat)
				for j, a := range args {
					if a.read == nil && !a.op.IsLit {
						if err := sc.check(a.op.P, fmt.Sprintf("%s.args[%d]", oat, j)); err != nil {
							return err
						}
					}
				}
			}
			for _, h := range []string{"before", "on_ok", "on_error", "after"} {
				if v, ok := o.get(h); ok {
					inner, _ := decodeOps(v, oat+"."+h)
					if err := checkOps(inner, oat+"."+h, sc); err != nil {
						return err
					}
				}
			}
		case "state_set", "state_toggle", "state_inc":
			v, _ := o.get("sig")
			p, _ := decodePath(v, oat+".sig")
			if err := sc.signal(p, oat+".sig", o.Name); err != nil {
				return err
			}
			if v, ok := o.get("v"); ok {
				op, _ := decodeOperand(v, oat+".v")
				if err := checkOperand(op, oat+".v", sc); err != nil {
					return err
				}
			}
		case "reload":
			if v, ok := o.get("sel"); ok && !jsonString(v) {
				a, _ := decodeArg(v, oat)
				if err := checkOperand(a.op, oat+".sel", sc); err != nil {
					return err
				}
			}
		case "set_value", "set_text", "call":
			key := map[string]string{"set_value": "value", "set_text": "text", "call": "args"}[o.Name]
			v, ok := o.get(key)
			if !ok {
				continue
			}
			var args []arg
			if o.Name == "call" {
				args, _ = decodeChainArgs(v, oat)
			} else {
				a, _ := decodeArg(v, oat)
				args = []arg{a}
			}
			for _, a := range args {
				if a.read == nil && !a.op.IsLit {
					if err := sc.check(a.op.P, oat+"."+key); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// signal checks p, a signal's read or write (op), against the scope: a
// component's field of kind signal, a write's of the kind it takes.
func (sc *scope) signal(p Path, at, op string) error {
	switch {
	case sc == nil:
		return nil
	case sc.slots != nil:
		return fmt.Errorf("%s: a layout reads no signal: layouts are stateless (%s is the page's)", at, p[0])
	case sc.tpl != nil && sc.fields[p[0]].Kind != KindSignal:
		return fmt.Errorf("%s: template %s has no signal %s: a template component reads its params, and the signals its caller hands it (a param of kind signal)", at, sc.tpl.Name, p[0])
	case sc.fields == nil:
		return nil
	}
	f, ok := sc.fields[p[0]]
	if !ok || f.Kind != KindSignal {
		return fmt.Errorf("%s: %s isn't a signal the component's state declares (kind signal)", at, p[0])
	}
	if f.from != nil && op != "" {
		return fmt.Errorf("%s: %s is derived (from): the browser computes it, so write the signals it reads", at, p[0])
	}
	if len(p) > 1 || f.Initial == nil {
		return nil
	}
	switch v := f.Initial.(type) {
	case bool:
		if op == "state_inc" {
			return fmt.Errorf("%s: state_inc counts a number, and signal %s is a bool", at, p[0])
		}
	case float64:
		if op == "state_toggle" {
			return fmt.Errorf("%s: state_toggle flips a bool, and signal %s is a number", at, p[0])
		}
	default:
		if op == "state_toggle" || op == "state_inc" {
			return fmt.Errorf("%s: %s takes a bool or a number signal, and %s's initial value is %s", at, op, p[0], jsonType(v))
		}
	}
	return nil
}

// Rendering.

// exprJSON is x as the runtime's expression: a signal's reference, a
// value of the server's as a literal, an operation as ["op", …].
func (r *renderer) exprJSON(x *Expr) (any, error) {
	switch {
	case x.Call != nil:
		v, err := r.hostCall(x.Call)
		if err != nil {
			return nil, err
		}
		return literal(v)
	case x.Link != nil:
		return literal(r.link(x.Link))
	case x.Op != "":
		out := []any{x.Op}
		for i := range x.Args {
			a, err := r.exprJSON(&x.Args[i])
			if err != nil {
				return nil, err
			}
			out = append(out, a)
		}
		return out, nil
	case x.Sig != nil:
		m, err := r.ref(x.Sig)
		if err != nil {
			return nil, err
		}
		if e, ok := m[exprKey]; ok {
			return e, nil
		}
		return m, nil
	case x.P != nil:
		return literal(r.path(x.P))
	}
	return literal(x.Lit)
}

// literal is a server's value in an expression: a scalar as itself,
// anything else as {"v": value}.
func literal(v any) (any, error) {
	j, err := marshal(v)
	if err != nil {
		return nil, err
	}
	if len(j) > 0 && (j[0] == '{' || j[0] == '[') {
		return map[string]any{"v": json.RawMessage(j)}, nil
	}
	return json.RawMessage(j), nil
}

// eval is x's value at render, the signals at their initial values: what
// the runtime's ev gives.
func (r *renderer) eval(x *Expr) any {
	switch {
	case x.Call != nil:
		v, _ := r.hostCall(x.Call)
		return v
	case x.Link != nil:
		return r.link(x.Link)
	case x.Sig != nil:
		v, _ := Canon(r.sigValue(x.Sig))
		return v
	case x.P != nil:
		v, _ := Canon(r.path(x.P))
		return v
	case x.Op == "":
		v, _ := Canon(x.Lit)
		return v
	}
	a := func(i int) any { return r.eval(&x.Args[i]) }
	switch x.Op {
	case "!":
		return !jsTruthy(a(0))
	case "neg":
		return -jsNum(a(0))
	case "len":
		return float64(goLen(a(0)))
	case "&&":
		if l := a(0); !jsTruthy(l) {
			return l
		}
		return a(1)
	case "||":
		if l := a(0); jsTruthy(l) {
			return l
		}
		return a(1)
	case "==", "!=":
		eq, _ := jsonEqual(a(0), a(1))
		return eq == (x.Op == "==")
	case "<", "<=", ">", ">=":
		l, rr := a(0), a(1)
		var c int
		ls, lok := l.(string)
		rs, rok := rr.(string)
		if lok && rok {
			c = strings.Compare(ls, rs)
		} else {
			ln, rn := jsNum(l), jsNum(rr)
			if math.IsNaN(ln) || math.IsNaN(rn) {
				return false
			}
			c = cmpFloat(ln, rn)
		}
		return map[string]bool{"<": c < 0, "<=": c <= 0, ">": c > 0, ">=": c >= 0}[x.Op]
	case "+":
		l, rr := a(0), a(1)
		_, ls := l.(string)
		_, rs := rr.(string)
		if ls || rs {
			return jsString(l) + jsString(rr)
		}
		return jsNum(l) + jsNum(rr)
	case "-":
		return jsNum(a(0)) - jsNum(a(1))
	case "*":
		return jsNum(a(0)) * jsNum(a(1))
	}
	return nil
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// jsTruthy is JavaScript's truthiness, as the runtime evaluates !, && and
// ||: an empty list or object is true there.
func jsTruthy(v any) bool {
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

func jsNum(v any) float64 {
	switch x := v.(type) {
	case nil:
		return 0
	case bool:
		if x {
			return 1
		}
		return 0
	case float64:
		return x
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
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
	}
	s, _ := text(v)
	return s
}

// goLen is the runtime's len: a string's UTF-8 bytes, a list's items, an
// object's keys.
func goLen(v any) int {
	switch x := v.(type) {
	case string:
		return len(x)
	case []any:
		return len(x)
	case map[string]any:
		return len(x)
	}
	return 0
}

// bind renders a binding between tags: a <vk-t> holding its value's text
// and its expression, which the runtime keeps up to date.
func (r *renderer) bind(d *Dyn) (any, error) {
	x, err := r.exprJSON(d.X)
	if err != nil {
		return nil, &RenderError{"bind", err}
	}
	j, err := marshal(x)
	if err != nil {
		return nil, &RenderError{"bind", err}
	}
	s, err := text(r.eval(d.X))
	if err != nil {
		return nil, &RenderError{"bind", err}
	}
	return `<vk-t data-vk-b="` + ui.EscapeText(string(j)) + `">` + ui.EscapeText(s) + `</vk-t>`, nil
}

// battr renders an attribute reading signals: its value at render — a
// bool its presence, an aria-* attribute's "true" or "false" — then the
// runtime's data-vk-b-<name> holding its expression.
func (r *renderer) battr(d *Dyn) (any, error) {
	what := "attribute " + d.Name
	x, err := r.exprJSON(d.X)
	if err != nil {
		return nil, &RenderError{what, err}
	}
	j, err := marshal(x)
	if err != nil {
		return nil, &RenderError{what, err}
	}
	lower := strings.ToLower(d.Name)
	var b strings.Builder
	switch v := r.eval(d.X).(type) {
	case nil:
	case bool:
		switch {
		case strings.HasPrefix(lower, "aria-"):
			b.WriteString(" " + d.Name + `="` + fmt.Sprint(v) + `"`)
		case v:
			b.WriteString(" " + d.Name)
		}
	default:
		s, err := text(v)
		if err != nil {
			return nil, &RenderError{what, err}
		}
		esc, err := ui.EscapeAttr(d.hc.tag, d.Name, s)
		if err != nil {
			return nil, &RenderError{what, err}
		}
		b.WriteString(" " + d.Name + `="` + esc + `"`)
	}
	b.WriteString(` data-vk-b-` + lower + `="` + ui.EscapeText(string(j)) + `"`)
	return b.String(), nil
}

// js renders a chain as the runtime's data-vk-js-<event> attribute.
func (r *renderer) js(d *Dyn) (any, error) {
	j, err := r.ops(d.Ops)
	if err != nil {
		return nil, &RenderError{"js " + d.On, err}
	}
	on := d.On
	if r.actOn != "" {
		on = r.actOn
	}
	return ` data-vk-js-` + on + `="` + ui.EscapeText(string(j)) + `"`, nil
}

// ops is a chain's JSON as the browser runtime runs it, as ui.EncodeJS
// writes a Go chain: each push naming the instance's handler of its event,
// each signal its key and initial value.
func (r *renderer) ops(ops []Op) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, o := range ops {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`["` + o.Name + `",{`)
		kvs, err := r.opArgs(o)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", o.Name, err)
		}
		for j, kv := range kvs {
			if j > 0 {
				b.WriteByte(',')
			}
			b.Write(appendJSONString(b.AvailableBuffer(), kv.K))
			b.WriteByte(':')
			b.Write(kv.V)
		}
		b.WriteString("}]")
	}
	b.WriteByte(']')
	return b.Bytes(), nil
}

func kv(k string, v any) (OpArg, error) {
	j, err := marshal(v)
	return OpArg{K: k, V: j}, err
}

func (r *renderer) opArgs(o Op) ([]OpArg, error) {
	var out []OpArg
	add := func(k string, v any) error {
		a, err := kv(k, v)
		out = append(out, a)
		return err
	}
	switch o.Name {
	case "push":
		ev, _ := o.get("event")
		var name string
		json.Unmarshal(ev, &name)
		if _, read := o.get("read"); read {
			// a read (Options) goes over HTTP to the page's URL: the
			// component's event, signed for the page, as a Go method's
			// reference is (ui.HostPushRef)
			if r.ctx == nil || r.def == nil {
				return nil, nil
			}
			if err := add("m", ui.HostPushRef(r.ctx, r.def.Name, name)); err != nil {
				return nil, err
			}
		} else {
			if r.id == "" {
				return nil, nil // no session: no handler, as a Go chain's push renders
			}
			if err := add("h", r.id+":"+name); err != nil {
				return nil, err
			}
		}
		for _, a := range o.Args {
			switch a.K {
			case "event":
			case "args":
				args, _ := decodeChainArgs(a.V, "args")
				vals, err := r.args(args)
				if err != nil {
					return nil, err
				}
				if err := add("args", vals); err != nil {
					return nil, err
				}
			case "before", "on_ok", "on_error", "after":
				inner, _ := decodeOps(a.V, a.K)
				j, err := r.ops(inner)
				if err != nil {
					return nil, err
				}
				out = append(out, OpArg{K: a.K, V: j})
			default:
				out = append(out, a)
			}
		}
		return out, nil
	case "state_set", "state_toggle", "state_inc":
		v, _ := o.get("sig")
		p, _ := decodePath(v, "sig")
		ref, err := r.ref(p)
		if err != nil {
			return nil, err
		}
		if _, ro := ref[exprKey]; ro {
			return nil, fmt.Errorf("%s writes %s, which its caller passed as an expression of signals: it is read only", o.Name, p[0])
		}
		for _, k := range []string{"s", "i", "p", "w", "k", "sh", "sy"} {
			if rv, ok := ref[k]; ok {
				if err := add(k, rv); err != nil {
					return nil, err
				}
			}
		}
		for _, a := range o.Args {
			switch a.K {
			case "sig":
			case "v":
				op, _ := decodeOperand(a.V, "v")
				if err := add("v", r.operand(op)); err != nil {
					return nil, err
				}
			default:
				out = append(out, a)
			}
		}
		return out, nil
	}
	for _, a := range o.Args {
		switch {
		case (o.Name == "set_value" && a.K == "value") || (o.Name == "set_text" && a.K == "text"):
			x, _ := decodeArg(a.V, a.K)
			vals, err := r.args([]arg{x})
			if err != nil {
				return nil, err
			}
			if err := add(a.K, vals[0]); err != nil {
				return nil, err
			}
		case o.Name == "reload" && a.K == "sel" && !jsonString(a.V):
			x, _ := decodeArg(a.V, a.K)
			vals, err := r.args([]arg{x})
			if err != nil {
				return nil, err
			}
			if err := add(a.K, vals[0]); err != nil {
				return nil, err
			}
		case o.Name == "call" && a.K == "args":
			args, _ := decodeChainArgs(a.V, "args")
			vals, err := r.args(args)
			if err != nil {
				return nil, err
			}
			if err := add("args", vals); err != nil {
				return nil, err
			}
		case (o.Name == "patch" || o.Name == "navigate") && a.K == "href":
			var href string
			json.Unmarshal(a.V, &href)
			if !ui.LoadableURL(href) {
				href = string(templ.FailedSanitizationURL)
			}
			if err := add("href", href); err != nil {
				return nil, err
			}
		case o.Name == "set_attr" && a.K == "value" || o.Name == "toggle_attr" && a.K == "values":
			name, _ := o.get("name")
			var n string
			json.Unmarshal(name, &n)
			if !urlAttrName(n) {
				out = append(out, a)
				continue
			}
			if o.Name == "set_attr" {
				var s string
				json.Unmarshal(a.V, &s)
				if err := add("value", string(templ.URL(s))); err != nil {
					return nil, err
				}
				continue
			}
			var vs []string
			json.Unmarshal(a.V, &vs)
			for i := range vs {
				vs[i] = string(templ.URL(vs[i]))
			}
			if err := add("values", vs); err != nil {
				return nil, err
			}
		default:
			out = append(out, a)
		}
	}
	if o.Name == "confirm" {
		if _, native := o.get("native"); !native {
			ctx := r.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			if err := add("yes", ui.Tr(ctx, "confirm.yes")); err != nil {
				return nil, err
			}
			if err := add("no", ui.Tr(ctx, "confirm.no")); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// args are arguments as the runtime takes them: operands resolved, element
// reads as they are.
func (r *renderer) args(as []arg) ([]any, error) {
	out := make([]any, len(as))
	for i, a := range as {
		if a.read != nil {
			out[i] = a.read
			continue
		}
		out[i] = r.operand(a.op)
	}
	return out, nil
}

// urlAttrName reports whether a command's attribute holds a URL, which it
// sanitizes as a Go chain's SetAttr does.
func urlAttrName(name string) bool {
	switch strings.ToLower(name) {
	case "href", "src", "action", "formaction", "xlink:href", "poster", "data":
		return true
	}
	return false
}

// pushEvents is the events a chain's pushes name, its hooks' too.
func pushEvents(ops []Op) []string {
	var out []string
	for _, o := range ops {
		if o.Name != "push" {
			continue
		}
		ev, _ := o.get("event")
		var name string
		json.Unmarshal(ev, &name)
		out = append(out, name)
		for _, h := range []string{"before", "on_ok", "on_error", "after"} {
			if v, ok := o.get(h); ok {
				inner, _ := decodeOps(v, h)
				out = append(out, pushEvents(inner)...)
			}
		}
	}
	return out
}

// jsonString reports whether raw is a JSON string.
func jsonString(raw json.RawMessage) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil
}
