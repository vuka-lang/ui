package host

import (
	"encoding/json"
	"fmt"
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

// Expr is a binding's expression: a literal, a state path (its value at
// render), a signal's read, or an operation of the runtime's.
type Expr struct {
	Lit   any
	IsLit bool
	P     Path
	Sig   Path
	Op    string
	Args  []Expr
}

// exprOps are an Expr's operations by their operand count; the runtime's
// own (live.js ev), less those only client components use.
var exprOps = map[string]int{"!": 1, "neg": 1, "len": 1, "&&": 2, "||": 2, "==": 2, "!=": 2, "<": 2, "<=": 2, ">": 2, ">=": 2, "+": 2, "-": 2}

func decodeExpr(raw json.RawMessage, at string) (*Expr, error) {
	m, err := fields(raw, at, "lit", "p", "sig", "op", "args")
	if err != nil {
		return nil, fmt.Errorf("%s (an expression is {\"lit\"}, {\"p\"}, {\"sig\"} or {\"op\",\"args\"})", err)
	}
	x := &Expr{}
	switch {
	case m["op"] != nil:
		if len(m) != 2 || m["args"] == nil {
			return nil, fmt.Errorf("%s: an operation has op and args", at)
		}
		if err := json.Unmarshal(m["op"], &x.Op); err != nil {
			return nil, fmt.Errorf("%s.op: want a string", at)
		}
		n, ok := exprOps[x.Op]
		if !ok {
			return nil, fmt.Errorf("%s.op: %q isn't one of the runtime's operations", at, x.Op)
		}
		var args []json.RawMessage
		if err := json.Unmarshal(m["args"], &args); err != nil || len(args) != n {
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

func (x Expr) MarshalJSON() ([]byte, error) {
	switch {
	case x.Op != "":
		return json.Marshal(struct {
			Op   string `json:"op"`
			Args []Expr `json:"args"`
		}{x.Op, x.Args})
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
	nodeFields[TStyle] = struct{ required, optional []string }{[]string{"t", "props"}, []string{"style"}}
	c := nodeFields[TCat]
	c.optional = append(slices.Clone(c.optional), "classes")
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

// checkServerExpr checks an expression the server evaluates: its paths
// against the scope; a signal's read is the browser's, never the server's.
func checkServerExpr(x *Expr, at string, sc *scope) error {
	switch {
	case x.Op != "":
		for i := range x.Args {
			if err := checkServerExpr(&x.Args[i], fmt.Sprintf("%s.args[%d]", at, i), sc); err != nil {
				return err
			}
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
		if sc == nil || sc.fields == nil || sc.tpl != nil || len(d.P) != 1 || slices.Contains(sc.loops, d.P[0]) {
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
	case x.Sig != nil:
		return nil, fmt.Errorf("a signal (%s) is the browser's, and this expression renders on the server", strings.Join(x.Sig, "."))
	case x.P != nil:
		return Canon(r.path(x.P))
	case x.Op == "":
		return Canon(x.Lit)
	}
	arg := func(i int) (any, error) { return r.value(&x.Args[i]) }
	a, err := arg(0)
	if err != nil {
		return nil, err
	}
	switch x.Op {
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
	switch v := r.path(d.P).(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	default:
		return nil, &RenderError{"value " + strings.Join(d.P, "."), fmt.Errorf("markup is a string, not %s", jsonType(v))}
	}
}
