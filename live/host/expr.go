package host

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Expressions and attributes (vuka-lang/vuka docs/design/host-engine.md,
// "Expressions and attributes"). A hole, a condition, an attribute's value,
// a class toggle, a CSS property and an event's argument may be an
// expression: state paths and literals combined by the operations signal
// bindings take, which the engine evaluates where it renders, with the IR's
// JSON semantics. The nodes that hold one:
//
//	expr   {"t":"expr", "x":<expr>, "esc":"text"}         a value, escaped as a v node's
//	attr   {"t":"attr", "name":"disabled", "x":<expr>}    an attribute written as a Go component writes it
//	style  {"t":"style", "style":<expr-or-null>, "props":[{"name":"--w", "x":<expr>}]}
//
// and, as an operand of a cat, a send, or an if's condition, {"op", "args"}.
// A cat with "classes" is a class list with toggles, {"lit":"on", "if":<expr>}
// its conditional parts; a v node with "esc":"html" writes a state field of
// kind html as markup.

// Node types of expressions and attributes.
const (
	TExpr  = "expr"
	TAttr  = "attr"
	TStyle = "style"
)

// EscHTML is a v node's escaping that writes markup as is: a state field of
// kind html (KindHTML), the host's mark of markup it trusts.
const EscHTML = "html"

// KindHTML is a state field holding markup the host trusts: a string the
// engine writes unescaped where a hole reads the field between tags, as a
// Go component writes a ui.RawHTML.
const KindHTML Kind = "html"

// Expr, exprOps and decodeExpr — the expression and its operations — are
// signal.go's: a binding's expression and these are one form.

// serverOps are the operations only the server evaluates, where it renders:
// arithmetic, an index, and a list or an object built from its operands
// (any number; an object's are a string key and its value in turn). A
// signal's expression, which the browser evaluates, takes none.
var serverOps = map[string]int{"*": 2, "/": 2, "%": 2, "index": 2, "list": -1, "object": -1, "has": 1, "suffix": 2, "autoid": 1, "ftclass": 1, "ftmerge": -1, "fthas": 2, "ftor": 3}

// MarshalJSON writes an expression as the IR holds it.
func (x Expr) MarshalJSON() ([]byte, error) {
	switch {
	case x.Slot != nil:
		return x.Slot.marshal()
	case x.Call != nil:
		return x.Call.marshal()
	case x.Link != nil:
		return x.Link.marshal()
	case x.Op != "":
		return json.Marshal(struct {
			Op   string `json:"op"`
			Args []Expr `json:"args"`
		}{x.Op, x.Args})
	case x.SigVal != nil:
		return json.Marshal(struct {
			SigVal Path `json:"sigval"`
		}{x.SigVal})
	case x.Sig != nil:
		return json.Marshal(struct {
			Sig Path `json:"sig"`
		}{x.Sig})
	case x.P != nil:
		return json.Marshal(struct {
			P Path `json:"p"`
		}{x.P})
	}
	return Operand{Lit: x.Lit, IsLit: true}.MarshalJSON()
}

func init() {
	nodeFields[TExpr] = struct{ required, optional []string }{[]string{"t", "x", "esc"}, nil}
	nodeFields[TAttr] = struct{ required, optional []string }{[]string{"t", "name", "x"}, []string{"omit"}}
	nodeFields[TLet] = struct{ required, optional []string }{[]string{"t", "name", "x"}, []string{"set"}}
	nodeFields[TStyle] = struct{ required, optional []string }{[]string{"t", "props"}, []string{"style"}}
	c := nodeFields[TCat]
	c.optional = append(slices.Clone(c.optional), "classes", "merge")
	nodeFields[TCat] = c
}

// marshalExprNode is d's JSON when it is an expr, attr or style node, or a
// cat with classes; false for another.
func (d Dyn) marshalExprNode() ([]byte, bool, error) {
	var v any
	switch {
	case d.T == TExpr:
		v = struct {
			T   string `json:"t"`
			X   *Expr  `json:"x"`
			Esc string `json:"esc"`
		}{d.T, d.X, d.Esc}
	case d.T == TLet:
		v = struct {
			T    string `json:"t"`
			Name string `json:"name"`
			X    *Expr  `json:"x"`
			Set  bool   `json:"set,omitempty"`
		}{d.T, d.Name, d.X, d.Rebind}
	case d.T == TAttr:
		v = struct {
			T    string `json:"t"`
			Name string `json:"name"`
			X    *Expr  `json:"x"`
			Omit bool   `json:"omit,omitempty"`
		}{d.T, d.Name, d.X, d.Omit}
	case d.T == TStyle:
		props := d.Props
		if props == nil {
			props = []StyleProp{}
		}
		v = struct {
			T     string      `json:"t"`
			Style *Expr       `json:"style"`
			Props []StyleProp `json:"props"`
		}{d.T, d.Style, props}
	case d.T == TCat && d.Merge != "":
		v = struct {
			T     string    `json:"t"`
			Parts []Operand `json:"parts"`
			Merge string    `json:"merge"`
		}{d.T, d.Parts, d.Merge}
	case d.T == TCat && d.Classes:
		v = struct {
			T       string    `json:"t"`
			Parts   []Operand `json:"parts"`
			Classes bool      `json:"classes"`
		}{d.T, d.Parts, true}
	default:
		return nil, false, nil
	}
	b, err := json.Marshal(v)
	return b, true, err
}

// StyleProp is a style node's style:prop={v}.
type StyleProp struct {
	Name string `json:"name"`
	X    Expr   `json:"x"`
}

// decodeExprNode decodes the nodes of expressions and attributes, d.T one
// of them.
func (d *Dyn) decodeExprNode(m map[string]json.RawMessage, at string) error {
	var err error
	switch d.T {
	case TExpr:
		if d.X, err = decodeExpr(m["x"], at+".x"); err != nil {
			return err
		}
		if err := json.Unmarshal(m["esc"], &d.Esc); err != nil || d.Esc != EscText && d.Esc != EscAttr {
			return fmt.Errorf("%s.esc: %s, not \"text\" or \"attr\"", at, short(m["esc"]))
		}
	case TLet:
		if err := json.Unmarshal(m["name"], &d.Name); err != nil || !isIdent(d.Name) || d.Name == "_" || d.Name == CtxName {
			return fmt.Errorf("%s.name: %s isn't a name a statement binds", at, short(m["name"]))
		}
		if d.X, err = decodeExpr(m["x"], at+".x"); err != nil {
			return err
		}
		if s, ok := m["set"]; ok {
			if err := json.Unmarshal(s, &d.Rebind); err != nil {
				return fmt.Errorf("%s.set: want a bool", at)
			}
		}
	case TAttr:
		if err := json.Unmarshal(m["name"], &d.Name); err != nil || !attrNameOK(d.Name) {
			return fmt.Errorf("%s.name: %s isn't an attribute's name", at, short(m["name"]))
		}
		if l := strings.ToLower(d.Name); strings.HasPrefix(l, "on") || l == "srcdoc" || l == "key" || l == "ref" {
			return fmt.Errorf("%s.name: %s takes no value from the state: an event binding is a send, and srcdoc, key and ref are no attributes of a value", at, d.Name)
		}
		if d.X, err = decodeExpr(m["x"], at+".x"); err != nil {
			return err
		}
		if o, ok := m["omit"]; ok {
			if err := json.Unmarshal(o, &d.Omit); err != nil {
				return fmt.Errorf("%s.omit: want a bool", at)
			}
		}
	case TStyle:
		if s, ok := m["style"]; ok && !isNull(s) {
			if d.Style, err = decodeExpr(s, at+".style"); err != nil {
				return err
			}
		}
		var props []json.RawMessage
		if err := json.Unmarshal(m["props"], &props); err != nil {
			return fmt.Errorf("%s.props: want a list: %v", at, err)
		}
		for i, raw := range props {
			pat := fmt.Sprintf("%s.props[%d]", at, i)
			pm, err := fields(raw, pat, "name", "x")
			if err != nil {
				return err
			}
			var p StyleProp
			if err := json.Unmarshal(pm["name"], &p.Name); err != nil || p.Name == "" || strings.ContainsAny(p.Name, ":;{}\"'<>\\ \t\n\f\r\x00") {
				return fmt.Errorf("%s.name: %s isn't a CSS property's name", pat, short(pm["name"]))
			}
			x, err := decodeExpr(pm["x"], pat+".x")
			if err != nil {
				return err
			}
			p.X = *x
			d.Props = append(d.Props, p)
		}
	}
	return nil
}

// attrNameOK reports whether s is an attribute's name the Go renderer
// writes: a letter, then letters, digits, - _ : and .
func attrNameOK(s string) bool {
	if s == "" || !('a' <= s[0] && s[0] <= 'z' || 'A' <= s[0] && s[0] <= 'Z') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("-_:.", c) >= 0) {
			return false
		}
	}
	return true
}

// checkExprNode checks an expr, attr or style node where it stands.
func (d *Dyn) checkExprNode(at string, tk *tokenizer, sc *scope) error {
	switch d.T {
	case TExpr:
		if d.hc.kind != stText && d.hc.kind != stAttrValue {
			return fmt.Errorf("%s: a value renders in text or in a quoted attribute value, not %s", at, tk.where())
		}
		return checkServerExpr(d.X, at+".x", sc)
	case TLet:
		if d.hc.kind != stText {
			return fmt.Errorf("%s: a binding stands between tags, not %s", at, tk.where())
		}
		if d.Rebind && !sc.bound(d.Name) {
			return fmt.Errorf("%s: %s is no name bound by a let or a loop", at, d.Name)
		}
		if err := checkSlotArgs(d.X, at+".x", *tk, sc); err != nil {
			return err
		}
		return checkServerExpr(d.X, at+".x", sc)
	case TAttr:
		if d.hc.kind != stInTag {
			return fmt.Errorf("%s: an attribute renders between a start tag's attributes, not %s", at, tk.where())
		}
		return checkServerExpr(d.X, at+".x", sc)
	case TStyle:
		if d.hc.kind != stInTag {
			return fmt.Errorf("%s: a style renders between a start tag's attributes, not %s", at, tk.where())
		}
		if d.Style != nil {
			if err := checkServerExpr(d.Style, at+".style", sc); err != nil {
				return err
			}
		}
		for i := range d.Props {
			if err := checkServerExpr(&d.Props[i].X, fmt.Sprintf("%s.props[%d].x", at, i), sc); err != nil {
				return err
			}
		}
	}
	return nil
}

// bound reports whether name is bound by a loop or a let around.
func (sc *scope) bound(name string) bool { return sc == nil || slices.Contains(sc.loops, name) }

// checkServerExpr checks an expression the server evaluates: its paths
// against the scope; a signal's read is the browser's, never the server's.
func checkServerExpr(x *Expr, at string, sc *scope) error {
	switch {
	case x.Slot != nil:
		return nil // checked with its call's arguments (checkSlotArgs)
	case x.Call != nil:
		return checkCall(x.Call, at, sc)
	case x.Link != nil:
		return checkLink(x.Link, at, sc)
	case x.Op == "can":
		if sc != nil && sc.cvars != nil && sc.cvars[CtxName] != nil && sc.uses != nil {
			sc.uses.vars[CtxName] = true
		}
		for i := range x.Args {
			if err := checkServerExpr(&x.Args[i], fmt.Sprintf("%s.args[%d]", at, i), sc); err != nil {
				return err
			}
		}
		return nil
	case x.Op != "":
		for i := range x.Args {
			if err := checkServerExpr(&x.Args[i], fmt.Sprintf("%s.args[%d]", at, i), sc); err != nil {
				return err
			}
		}
	case x.SigVal != nil:
		if err := sc.signal(x.SigVal, at+".sigval", ""); err != nil {
			return err
		}
		if sc != nil && sc.fields != nil && sc.tpl == nil && !sc.fields[x.SigVal[0]].Sync {
			return fmt.Errorf("%s.sigval: %s isn't a synced signal (sync: true): the server holds no replica of it", at, x.SigVal[0])
		}
	case x.Sig != nil:
		return fmt.Errorf("%s.sig: a signal is read by the browser, and this expression renders on the server", at)
	case x.P != nil:
		return sc.check(x.P, at+".p")
	}
	return nil
}

// checkOperand checks an operand's paths, its operation's and its
// condition's.
func checkOperand(o Operand, at string, sc *scope) error {
	if o.If != nil {
		if err := checkServerExpr(o.If, at+".if", sc); err != nil {
			return err
		}
	}
	switch {
	case o.X != nil:
		return checkServerExpr(o.X, at, sc)
	case !o.IsLit:
		return sc.check(o.P, at)
	}
	return nil
}

// checkHTMLValue checks a v node writing markup (esc html), and marks a v
// node between tags reading a field of kind html to write it as markup.
func (d *Dyn) checkHTMLValue(at string, sc *scope) error {
	field := func() (StateField, bool) {
		if sc == nil || sc.fields == nil || len(d.P) != 1 || slices.Contains(sc.loops, d.P[0]) {
			return StateField{}, false
		}
		f, ok := sc.fields[d.P[0]]
		return f, ok
	}
	f, ok := field()
	if d.Esc != EscHTML {
		d.raw = ok && f.Kind == KindHTML && d.hc.kind == stText
		return nil
	}
	switch {
	case d.hc.kind != stText:
		return fmt.Errorf("%s: markup renders between tags", at)
	case sc != nil && sc.slots != nil:
		return fmt.Errorf("%s: a layout writes no markup as is: write innerHTML={%s} in the page", at, strings.Join(d.P, "."))
	case sc == nil || sc.fields == nil:
		return nil
	case !ok || f.Kind != KindHTML:
		return fmt.Errorf("%s: path %s: markup is written as is only from a state field of kind html, the host's mark that it trusts it", at, strings.Join(d.P, "."))
	}
	return nil
}

// Rendering.

// EvalError is an expression that has no value for the values it read: an
// ordering of a number and a string, a negation of a list.
type EvalError struct {
	Op  string
	Why string
}

func (e *EvalError) Error() string { return e.Op + ": " + e.Why }

// value is x's value against the state, as the IR's JSON: null, a bool, a
// float64, a string, []any or map[string]any.
func (r *renderer) value(x *Expr) (any, error) {
	switch {
	case x.Slot != nil:
		return r.slotValue(x.Slot), nil
	case x.Op == "has":
		return hasSlot(r.slotOperand(&x.Args[0])), nil
	case x.Call != nil:
		return r.hostCall(x.Call)
	case x.Link != nil:
		return r.link(x.Link), nil
	case x.SigVal != nil:
		return Canon(r.sigValue(x.SigVal))
	case x.Sig != nil:
		return nil, fmt.Errorf("a signal (%s) is the browser's, and this expression renders on the server", strings.Join(x.Sig, "."))
	case x.P != nil:
		return Canon(r.path(x.P))
	case x.Op == "":
		return Canon(x.Lit)
	}
	if x.Op == "len" && len(x.Args) == 1 && x.Args[0].P != nil {
		// counting reads the value and keeps nothing of it: no copy
		switch v := r.path(x.Args[0].P).(type) {
		case nil:
			return float64(0), nil
		case string:
			return float64(len(v)), nil
		case []any:
			return float64(len(v)), nil
		case map[string]any:
			return float64(len(v)), nil
		}
	}
	arg := func(i int) (any, error) { return r.value(&x.Args[i]) }
	switch x.Op {
	case "list", "object":
		return r.build(x)
	case "ftclass", "ftmerge", "fthas", "ftor":
		return r.fallthroughOp(x)
	}
	a, err := arg(0)
	if err != nil {
		return nil, err
	}
	switch x.Op {
	case "autoid":
		site, _ := a.(string)
		return r.autoID(site), nil
	case "can":
		if len(x.Args) == 2 {
			rec, err := arg(1)
			if err != nil {
				return nil, err
			}
			return r.canRecord(a, rec)
		}
		return r.can(a)
	case "!":
		return !truthy(a), nil
	case "neg":
		n, ok := a.(float64)
		if !ok {
			return nil, &EvalError{"-", "negates a number, not " + jsonType(a)}
		}
		if n == 0 {
			return 0.0, nil // no -0: an int's negation, as Go writes it
		}
		return -n, nil
	case "len":
		switch v := a.(type) {
		case nil:
			return float64(0), nil
		case string:
			return float64(len(v)), nil
		case []any:
			return float64(len(v)), nil
		case map[string]any:
			return float64(len(v)), nil
		}
		return nil, &EvalError{"len", "counts a string's bytes, a list's items or an object's members, not " + jsonType(a)}
	case "&&":
		if !truthy(a) {
			return a, nil
		}
		return arg(1)
	case "||":
		if truthy(a) {
			return a, nil
		}
		return arg(1)
	}
	b, err := arg(1)
	if err != nil {
		return nil, err
	}
	switch x.Op {
	case "*", "/", "%":
		return arith(x.Op, a, b)
	case "index":
		return index(a, b)
	case "suffix":
		as, _ := a.(string)
		bs, _ := b.(string)
		if as == "" {
			return "", nil
		}
		return as + "-" + bs, nil
	case "==", "!=":
		eq, err := jsonEqual(a, b)
		if err != nil {
			return nil, err
		}
		return eq == (x.Op == "=="), nil
	case "<", "<=", ">", ">=":
		var c int
		an, aNum := a.(float64)
		bn, bNum := b.(float64)
		as, aStr := a.(string)
		bs, bStr := b.(string)
		switch {
		case aNum && bNum:
			c = cmpNumber(an, bn)
		case aStr && bStr:
			c = strings.Compare(as, bs)
		default:
			return nil, &EvalError{x.Op, "orders two numbers or two strings, not " + jsonType(a) + " and " + jsonType(b)}
		}
		switch x.Op {
		case "<":
			return c < 0, nil
		case "<=":
			return c <= 0, nil
		case ">":
			return c > 0, nil
		}
		return c >= 0, nil
	case "+":
		an, aNum := a.(float64)
		bn, bNum := b.(float64)
		if aNum && bNum {
			return an + bn, nil
		}
		_, aStr := a.(string)
		_, bStr := b.(string)
		if (aStr || aNum) && (bStr || bNum) {
			sa, _ := text(a)
			sb, _ := text(b)
			return sa + sb, nil
		}
		return nil, &EvalError{"+", "adds two numbers or joins strings and numbers, not " + jsonType(a) + " and " + jsonType(b)}
	case "-":
		an, aNum := a.(float64)
		bn, bNum := b.(float64)
		if !aNum || !bNum {
			return nil, &EvalError{"-", "subtracts two numbers, not " + jsonType(a) + " and " + jsonType(b)}
		}
		return an - bn, nil
	}
	return nil, fmt.Errorf("unknown operation %q", x.Op)
}

// build is a list or an object operation's value.
func (r *renderer) build(x *Expr) (any, error) {
	vals := make([]any, len(x.Args))
	for i := range x.Args {
		v, err := r.value(&x.Args[i])
		if err != nil {
			return nil, err
		}
		vals[i] = v
	}
	if x.Op == "list" {
		return vals, nil
	}
	m := make(map[string]any, len(vals)/2)
	for i := 0; i < len(vals); i += 2 {
		k, ok := vals[i].(string)
		if !ok {
			return nil, &EvalError{"object", "has string keys, not " + jsonType(vals[i])}
		}
		m[k] = vals[i+1]
	}
	return m, nil
}

// arith is a * b, a / b or a % b of two numbers: whole numbers divide as
// Go's ints do, truncating toward zero, and a zero divisor is an error
// where Go panics. A float64 field holding a whole number divides as an int
// too, the one place JSON can't tell a float from an int.
func arith(op string, a, b any) (any, error) {
	an, aNum := a.(float64)
	bn, bNum := b.(float64)
	if !aNum || !bNum {
		return nil, &EvalError{op, "takes two numbers, not " + jsonType(a) + " and " + jsonType(b)}
	}
	whole := an == math.Trunc(an) && bn == math.Trunc(bn)
	switch op {
	case "*":
		return an * bn, nil
	case "/":
		if bn == 0 {
			return nil, &EvalError{op, "integer divide by zero"}
		}
		if whole {
			return math.Trunc(an / bn), nil
		}
		return an / bn, nil
	}
	if !whole {
		return nil, &EvalError{op, "takes two whole numbers, not " + jsonType(a) + " and " + jsonType(b) + " with a fraction"}
	}
	if bn == 0 {
		return nil, &EvalError{op, "integer divide by zero"}
	}
	return math.Mod(an, bn), nil
}

// index is a[i]: a list's or a string's byte at a whole number in range, as
// Go's, or an object's member by a string, null without it, as a map's
// zero value. Out of range is an error, where Go panics.
func index(a, i any) (any, error) {
	switch v := a.(type) {
	case nil:
		if _, ok := i.(string); ok {
			return nil, nil
		}
		return nil, outOfRange(i, 0)
	case map[string]any:
		k, ok := i.(string)
		if !ok {
			if s, err := text(i); err == nil && jsonType(i) == "a number" {
				k = s
			} else {
				return nil, &EvalError{"index", "an object's member is read by a string, not " + jsonType(i)}
			}
		}
		return v[k], nil
	case []any:
		n, err := position(i, len(v))
		if err != nil {
			return nil, err
		}
		return v[n], nil
	case string:
		n, err := position(i, len(v))
		if err != nil {
			return nil, err
		}
		return float64(v[n]), nil
	}
	return nil, &EvalError{"index", "reads a list, a string or an object, not " + jsonType(a)}
}

func position(i any, n int) (int, error) {
	f, ok := i.(float64)
	if !ok || f != math.Trunc(f) {
		return 0, &EvalError{"index", "a list's position is a whole number, not " + jsonType(i)}
	}
	if f < 0 || f >= float64(n) {
		return 0, outOfRange(i, n)
	}
	return int(f), nil
}

func outOfRange(i any, n int) error {
	s, _ := text(i)
	return &EvalError{"index", fmt.Sprintf("index out of range [%s] with length %d", s, n)}
}

func cmpNumber(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// operandValue is an operand's value: its literal, its path's value, or its
// operation's.
func (r *renderer) operandValue(o Operand) (any, error) {
	if o.X != nil {
		return r.value(o.X)
	}
	return r.operand(o), nil
}

// exprNode renders an expr, attr or style node.
func (r *renderer) exprNode(d *Dyn) (any, error) {
	switch d.T {
	case TLet:
		v, err := r.value(d.X)
		if err != nil {
			return nil, &RenderError{"let " + d.Name, err}
		}
		if sv, ok := v.(*slotVal); ok && d.Rebind {
			sv.self = d.Name
			// the markup funcs bound so far saw the name as it was declared:
			// they see the func it is assigned now, so funcs call each other
			for _, o := range r.vars {
				if other, ok := o.item.(*slotVal); ok && other != sv {
					for i := range other.r.vars {
						if other.r.vars[i].name == d.Name {
							other.r.vars[i].item = sv
						}
					}
				}
			}
		}
		if d.Rebind {
			for i := len(r.vars) - 1; i >= 0; i-- {
				if r.vars[i].name == d.Name {
					r.vars[i].item = v
					break
				}
			}
		} else {
			r.vars = append(r.vars, loopVar{name: d.Name, item: v})
		}
		return "", nil
	case TExpr:
		v, err := r.value(d.X)
		if err != nil {
			return nil, &RenderError{"expr", err}
		}
		s, err := text(v)
		if err != nil {
			return nil, &RenderError{"expr", err}
		}
		return escape(d.hc, s)
	case TAttr:
		what := "attribute " + d.Name
		v, err := r.value(d.X)
		if err != nil {
			return nil, &RenderError{what, err}
		}
		if d.Omit && zero(v) {
			return "", nil
		}
		s, err := ui.AttrHTML(d.hc.tag, d.Name, attrGo(v))
		if err != nil {
			return nil, &RenderError{what, err}
		}
		return s, nil
	case TStyle:
		var base any
		if d.Style != nil {
			v, err := r.value(d.Style)
			if err != nil {
				return nil, &RenderError{"style", err}
			}
			base = styleBase(v)
		}
		vars := make([]any, 0, 2*len(d.Props))
		for _, p := range d.Props {
			v, err := r.value(&p.X)
			if err != nil {
				return nil, &RenderError{"style " + p.Name, err}
			}
			vars = append(vars, p.Name, attrGo(v))
		}
		s, err := ui.AttrHTML(d.hc.tag, "style", ui.CSSVars(base, vars...))
		if err != nil {
			return nil, &RenderError{"style", err}
		}
		return s, nil
	}
	return nil, fmt.Errorf("host: unknown node type %q", d.T)
}

// zero reports whether v is its kind's zero value, as a Go value's under
// name?={v}: null, false, 0 or "". A list or an object is never zero, as a
// Go slice or map that is there isn't.
func zero(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case float64:
		return x == 0
	case string:
		return x == ""
	}
	return false
}

// attrGo is a value of the IR's JSON as a Go component's attribute takes
// it: a list or an object as its JSON text.
func attrGo(v any) any {
	switch v.(type) {
	case []any, map[string]any:
		s, err := text(v)
		if err != nil {
			return nil
		}
		return s
	}
	return v
}

// styleBase is a style attribute's value for ui.CSSVars: a string's
// declarations, an object's members as properties.
func styleBase(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return attrGo(v)
	}
	out := make(map[string]string, len(m))
	for k, e := range m {
		out[k], _ = text(e)
	}
	return out
}

// catClasses renders a cat with classes: each run of parts without a
// condition adds its words, each part with one sets its words on or off by
// it, and the words on are written once each, sorted, as a Go component's
// class list with class:name toggles.
func (r *renderer) catClasses(d *Dyn) (string, error) {
	on := map[string]bool{}
	var run strings.Builder
	flush := func() {
		for _, w := range strings.Fields(run.String()) {
			on[w] = true
		}
		run.Reset()
	}
	for _, o := range d.Parts {
		v, err := r.operandValue(o)
		if err != nil {
			return "", err
		}
		s, err := text(v)
		if err != nil {
			return "", err
		}
		if o.If == nil {
			run.WriteString(s)
			continue
		}
		flush()
		c, err := r.value(o.If)
		if err != nil {
			return "", err
		}
		for _, w := range strings.Fields(s) {
			on[w] = truthy(c)
		}
	}
	flush()
	names := make([]string, 0, len(on))
	for n, ok := range on {
		if ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return strings.Join(names, " "), nil
}

// htmlValue renders a v node writing markup: a field of kind html's
// string, as is.
func (r *renderer) htmlValue(d *Dyn) (any, error) {
	v, err := r.strictValue(d.P)
	if err != nil {
		return nil, &RenderError{d.label("value " + strings.Join(d.P, ".")), err}
	}
	switch v := v.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	default:
		return nil, &RenderError{d.label("value " + strings.Join(d.P, ".")), fmt.Errorf("markup is a string, not %s", jsonType(v))}
	}
}

// trustedHTML checks the argument o of a prop that takes markup the caller
// trusts: a state field of kind html, or one of the caller's own props of
// that kind (a template's param), read whole; a string literal, which the
// template's author wrote; null for none; or an expression built of those
// (concatenation) and of the caller's own methods that return trusted
// markup, as a Go page's RawHTML expression is.
func trustedHTML(o Operand, at string, sc *scope) error {
	switch {
	case o.IsLit:
		if _, ok := o.Lit.(string); ok || o.Lit == nil {
			return nil // markup the template's author wrote, or none
		}
		return fmt.Errorf("%s: a prop of markup takes a string literal, a state field of kind html or null", at)
	case o.If != nil || o.El != nil:
		return fmt.Errorf("%s: a prop of markup the caller trusts takes a state field of kind html, read whole, a string literal, or an expression of those", at)
	case o.X != nil:
		if !trustedExpr(o.X, sc) {
			return fmt.Errorf("%s: a prop of markup the caller trusts takes an expression of markup it trusts (state fields of kind html, string literals, concatenation, and methods of the component that return markup), and this one holds something else", at)
		}
		return nil
	case sc == nil || sc.fields == nil:
		return nil
	case len(o.P) != 1 || slices.Contains(sc.loops, o.P[0]) || sc.fields[o.P[0]].Kind != KindHTML:
		return fmt.Errorf("%s: path %s: a prop of markup the caller trusts takes a state field of kind html (or a param of that kind), the host's mark that it trusts it", at, strings.Join(o.P, "."))
	}
	return nil
}

// trustedExpr reports whether x is markup the caller trusts: a literal
// string, a whole field of kind html, a concatenation of those, or a call
// of one of the component's own methods the manifest says returns markup.
func trustedExpr(x *Expr, sc *scope) bool {
	switch {
	case x.Call != nil:
		return x.Call.Self && x.Call.On == "" && len(x.Call.Then) == 0 && sc != nil && sc.htmlMethods[x.Call.Name]
	case x.Op == "+" && len(x.Args) > 0:
		for i := range x.Args {
			if !trustedExpr(&x.Args[i], sc) {
				return false
			}
		}
		return true
	case x.Op != "" || x.Sig != nil || x.Slot != nil || x.Link != nil:
		return false
	case x.P != nil:
		return sc == nil || sc.fields == nil || len(x.P) == 1 && !slices.Contains(sc.loops, x.P[0]) && sc.fields[x.P[0]].Kind == KindHTML
	}
	_, ok := x.Lit.(string)
	return ok
}

func nameSet(names []string) map[string]bool {
	if len(names) == 0 {
		return nil
	}
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}
