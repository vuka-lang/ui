package host

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Fallthrough and asChild (vuka-lang/vuka docs/design/host-engine.md,
// "Fallthrough and asChild"). A call passes attributes on to the template's
// forward element, and may give it a child:
//
//	call  {…, "fwd": [<attr>…], "aschild": {"tag":"a", "attrs":[<attr>…], "kids":<tree>}}
//	fwdel {"t":"fwdel", "tag":"div", "attrs":[<attr>…], "all":false, "kids":<tree>}
//	attr  {"name":"id", "x":<operand>}                   a value, written as a Go component writes it
//	      {"name":"href", "parts":[<operand>…]}          a value with holes: its parts, as text
//	      {"name":"onclick", "tree":<tree>}              the attribute text the markup writes
//
// with "omit" on a call's attribute set name?={v}, and on a fwdel's "or"
// for one written as text or bare, which a caller's replaces, and "class"
// for its class, which the caller's merges into. The engine writes the
// forward element's start tag as a Go component's renderer does.

// TFwdEl is a template's forward element, TSpread its Attrs on an element.
const (
	TFwdEl  = "fwdel"
	TSpread = "spread"
)

// FwdAttr is an attribute of a call or of a forward element.
type FwdAttr struct {
	Name  string
	X     *Operand
	Parts []Operand
	Tree  *Tree
	Omit  bool
	Or    bool
	Class bool
}

// FwdChild is the element a call's asChild gives the forward element.
type FwdChild struct {
	Tag   string
	Void  bool
	Attrs []FwdAttr
	Kids  *Tree
}

func init() {
	nodeFields[TSpread] = struct{ required, optional []string }{[]string{"t", "p", "tag"}, []string{"mode"}}
	nodeFields[TFwdEl] = struct{ required, optional []string }{[]string{"t", "tag", "attrs"}, []string{"kids", "void", "all"}}
}

type fwdAttrJSON struct {
	Name  string          `json:"name"`
	X     json.RawMessage `json:"x,omitempty"`
	Parts json.RawMessage `json:"parts,omitempty"`
	Tree  json.RawMessage `json:"tree,omitempty"`
	Omit  bool            `json:"omit,omitempty"`
	Or    bool            `json:"or,omitempty"`
	Class bool            `json:"class,omitempty"`
}

func (a FwdAttr) MarshalJSON() ([]byte, error) {
	j := struct {
		Name  string    `json:"name"`
		X     *Operand  `json:"x,omitempty"`
		Parts []Operand `json:"parts,omitempty"`
		Tree  *Tree     `json:"tree,omitempty"`
		Omit  bool      `json:"omit,omitempty"`
		Or    bool      `json:"or,omitempty"`
		Class bool      `json:"class,omitempty"`
	}{a.Name, a.X, a.Parts, a.Tree, a.Omit, a.Or, a.Class}
	return json.Marshal(j)
}

func decodeFwdAttrs(raw json.RawMessage, at string) ([]FwdAttr, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("%s: want a list of attributes: %v", at, err)
	}
	out := make([]FwdAttr, 0, len(items))
	for i, it := range items {
		aat := fmt.Sprintf("%s[%d]", at, i)
		m, err := fields(it, aat, "name", "x", "parts", "tree", "omit", "or", "class")
		if err != nil {
			return nil, err
		}
		var a FwdAttr
		if err := json.Unmarshal(m["name"], &a.Name); err != nil || !attrNameOK(a.Name) {
			return nil, fmt.Errorf("%s.name: %s isn't an attribute's name", aat, short(m["name"]))
		}
		for _, f := range []struct {
			name string
			dst  *bool
		}{{"omit", &a.Omit}, {"or", &a.Or}, {"class", &a.Class}} {
			if v, ok := m[f.name]; ok {
				if err := json.Unmarshal(v, f.dst); err != nil {
					return nil, fmt.Errorf("%s.%s: want a bool", aat, f.name)
				}
			}
		}
		n := 0
		if x, ok := m["x"]; ok {
			o, err := decodeOperand(x, aat+".x")
			if err != nil {
				return nil, err
			}
			a.X, n = &o, n+1
		}
		if p, ok := m["parts"]; ok {
			if a.Parts, err = decodeOperands(p, aat+".parts"); err != nil {
				return nil, err
			}
			n++
		}
		if t, ok := m["tree"]; ok {
			if a.Tree, err = decodeTree(t, aat+".tree"); err != nil {
				return nil, err
			}
			n++
		}
		if n != 1 {
			return nil, fmt.Errorf("%s: an attribute has x, parts or tree, one of them", aat)
		}
		out = append(out, a)
	}
	return out, nil
}

func marshalFwdAttrs(as []FwdAttr) []FwdAttr {
	if as == nil {
		return []FwdAttr{}
	}
	return as
}

// marshalFwdEl is a fwdel's JSON.
func (d Dyn) marshalFwdEl() ([]byte, error) {
	return json.Marshal(struct {
		T     string    `json:"t"`
		Tag   string    `json:"tag"`
		Void  bool      `json:"void,omitempty"`
		All   bool      `json:"all,omitempty"`
		Attrs []FwdAttr `json:"attrs"`
		Kids  *Tree     `json:"kids"`
	}{d.T, d.Tag, d.Void, d.All, marshalFwdAttrs(d.FAttrs), d.Kids})
}

func (c *FwdChild) marshal() any {
	if c == nil {
		return nil
	}
	return struct {
		Tag   string    `json:"tag"`
		Void  bool      `json:"void,omitempty"`
		Attrs []FwdAttr `json:"attrs"`
		Kids  *Tree     `json:"kids"`
	}{c.Tag, c.Void, marshalFwdAttrs(c.Attrs), c.Kids}
}

func (d *Dyn) decodeFwdEl(m map[string]json.RawMessage, at string) error {
	var err error
	if err := json.Unmarshal(m["tag"], &d.Tag); err != nil || !isIdent(strings.ReplaceAll(d.Tag, "-", "_")) {
		return fmt.Errorf("%s.tag: %s isn't an element's name", at, short(m["tag"]))
	}
	for _, f := range []struct {
		name string
		dst  *bool
	}{{"void", &d.Void}, {"all", &d.All}} {
		if v, ok := m[f.name]; ok {
			if err := json.Unmarshal(v, f.dst); err != nil {
				return fmt.Errorf("%s.%s: want a bool", at, f.name)
			}
		}
	}
	if d.FAttrs, err = decodeFwdAttrs(m["attrs"], at+".attrs"); err != nil {
		return err
	}
	if k, ok := m["kids"]; ok && !isNull(k) {
		if d.Void {
			return fmt.Errorf("%s.kids: a void element has none", at)
		}
		if d.Kids, err = decodeTree(k, at+".kids"); err != nil {
			return err
		}
	} else if !d.Void {
		return fmt.Errorf("%s.kids: %s has content", at, d.Tag)
	}
	return nil
}

// decodeCallFwd reads a call's fwd and aschild members.
func (d *Dyn) decodeCallFwd(m map[string]json.RawMessage, at string) error {
	var err error
	if t, ok := m["fwdtag"]; ok {
		if err := json.Unmarshal(t, &d.Tag); err != nil || d.Tag == "" {
			return fmt.Errorf("%s.fwdtag: %s isn't an element's name", at, short(t))
		}
	}
	if f, ok := m["fwd"]; ok && !isNull(f) {
		if d.Fwd, err = decodeFwdAttrs(f, at+".fwd"); err != nil {
			return err
		}
	}
	if c, ok := m["aschild"]; ok && !isNull(c) {
		cm, err := fields(c, at+".aschild", "tag", "void", "attrs", "kids")
		if err != nil {
			return err
		}
		ch := &FwdChild{}
		if err := json.Unmarshal(cm["tag"], &ch.Tag); err != nil || ch.Tag == "" {
			return fmt.Errorf("%s.aschild.tag: %s isn't an element's name", at, short(cm["tag"]))
		}
		if v, ok := cm["void"]; ok {
			if err := json.Unmarshal(v, &ch.Void); err != nil {
				return fmt.Errorf("%s.aschild.void: want a bool", at)
			}
		}
		if ch.Attrs, err = decodeFwdAttrs(cm["attrs"], at+".aschild.attrs"); err != nil {
			return err
		}
		if k, ok := cm["kids"]; ok && !isNull(k) {
			if ch.Kids, err = decodeTree(k, at+".aschild.kids"); err != nil {
				return err
			}
		}
		d.AsChild = ch
	}
	return nil
}

// checkFwdAttrs checks attributes written in the scope sc: values read
// what the scope has, trees are attribute text in a start tag of tag.
func checkFwdAttrs(as []FwdAttr, tag, at string, sc *scope) error {
	for i, a := range as {
		aat := fmt.Sprintf("%s[%d]", at, i)
		switch {
		case a.X != nil && a.X.X != nil && exprSignals(a.X.X):
			if l := strings.ToLower(a.Name); strings.HasPrefix(l, "on") || l == "srcdoc" || l == "key" || l == "ref" {
				return fmt.Errorf("%s.name: %s can't read a signal", aat, a.Name)
			}
			if err := checkExpr(a.X.X, aat+".x", sc); err != nil {
				return err
			}
		case a.X != nil:
			if err := checkOperand(*a.X, aat+".x", sc); err != nil {
				return err
			}
		case a.Parts != nil:
			for j, o := range a.Parts {
				if err := checkOperand(o, fmt.Sprintf("%s.parts[%d]", aat, j), sc); err != nil {
					return err
				}
			}
		default:
			var tk tokenizer
			if err := tk.feed("<" + tag + " "); err != nil {
				return err
			}
			if err := armBalanced(a.Tree, aat+".tree", tk, sc); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkKids checks the content of an element of tag.
func checkKids(t *Tree, tag, at string, sc *scope) error {
	if t == nil {
		return nil
	}
	var tk tokenizer
	if err := tk.feed("<" + tag + ">"); err != nil {
		return err
	}
	return armBalanced(t, at, tk, sc)
}

func (d *Dyn) checkFwdEl(at string, tk *tokenizer, sc *scope) error {
	if d.hc.kind != stText {
		return fmt.Errorf("%s: a forward element renders in text, not %s", at, tk.where())
	}
	if err := checkFwdAttrs(d.FAttrs, d.Tag, at+".attrs", sc); err != nil {
		return err
	}
	return checkKids(d.Kids, d.Tag, at+".kids", sc)
}

// checkCallFwd checks a call's passed-on attributes and its child.
func (d *Dyn) checkCallFwd(at string, sc *scope) error {
	tag := d.Tag
	if tag == "" {
		tag = "div"
	}
	if err := checkFwdAttrs(d.Fwd, tag, at+".fwd", sc); err != nil {
		return err
	}
	if c := d.AsChild; c != nil {
		if err := checkFwdAttrs(c.Attrs, c.Tag, at+".aschild.attrs", sc); err != nil {
			return err
		}
		return checkKids(c.Kids, c.Tag, at+".aschild.kids", sc)
	}
	return nil
}

// rawAttr is attribute text a call passes on as it is rendered.
type rawAttr string

// fwdChild is the element a call's asChild gives, rendered in the caller's
// scope.
type fwdChild struct {
	tag   string
	void  bool
	attrs []renderedAttr
	kids  *ui.Tree
}

// renderedAttr is one attribute as text: its name, and its value as
// written between quotes ("" and has false for a bare attribute).
type renderedAttr struct {
	name  string
	value string
	has   bool
}

// flat renders a tree of attribute text.
func (r *renderer) flat(t *Tree) (string, error) {
	out, err := r.tree(t)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for i, s := range out.Statics {
		b.WriteString(s)
		if i < len(out.Dyn) {
			v, ok := out.Dyn[i].(string)
			if !ok {
				return "", fmt.Errorf("an attribute's text holds %T, not a string", out.Dyn[i])
			}
			b.WriteString(v)
		}
	}
	return b.String(), nil
}

// fwdValue is the attribute a: a Go component's attribute set to its value.
func (r *renderer) fwdValue(a FwdAttr) (ui.Attr, error) {
	switch {
	case a.X != nil && a.X.X != nil && exprSignals(a.X.X):
		// a signal's read passes on as the element's binding: its value as
		// rendered and the expression the browser follows
		s, err := r.battr(&Dyn{T: TBindAttr, Name: a.Name, X: a.X.X})
		if err != nil {
			return ui.Attr{}, err
		}
		return ui.Attr{Name: a.Name, Value: rawAttr(s.(string))}, nil
	case a.X != nil:
		v, err := r.operandValue(*a.X)
		if err != nil {
			return ui.Attr{}, &RenderError{"attribute " + a.Name, err}
		}
		if a.Omit && zero(v) {
			return ui.Attr{Name: a.Name}, nil
		}
		return ui.Attr{Name: a.Name, Value: attrGo(v)}, nil
	case a.Parts != nil:
		var b strings.Builder
		for _, o := range a.Parts {
			v, err := r.operandValue(o)
			if err != nil {
				return ui.Attr{}, &RenderError{"attribute " + a.Name, err}
			}
			s, err := text(v)
			if err != nil {
				return ui.Attr{}, &RenderError{"attribute " + a.Name, err}
			}
			b.WriteString(s)
		}
		return ui.Attr{Name: a.Name, Value: b.String()}, nil
	}
	s, err := r.flat(a.Tree)
	if err != nil {
		return ui.Attr{}, &RenderError{"attribute " + a.Name, err}
	}
	return ui.Attr{Name: a.Name, Value: rawAttr(s)}, nil
}

// callFwd renders what a call passes on, in the caller's scope.
func (r *renderer) callFwd(d *Dyn) (ui.Fallthrough, *fwdChild, error) {
	var ft ui.Fallthrough
	for _, a := range d.Fwd {
		at, err := r.fwdValue(a)
		if err != nil {
			return nil, nil, err
		}
		ft = append(ft, at)
	}
	c := d.AsChild
	if c == nil {
		return ft, nil, nil
	}
	ch := &fwdChild{tag: c.Tag, void: c.Void}
	for _, a := range c.Attrs {
		at, err := r.fwdValue(a)
		if err != nil {
			return nil, nil, err
		}
		s, err := attrText(c.Tag, at)
		if err != nil {
			return nil, nil, err
		}
		ch.attrs = append(ch.attrs, parseAttrs(s)...)
	}
	if c.Kids != nil {
		t, err := r.tree(c.Kids)
		if err != nil {
			return nil, nil, err
		}
		ch.kids = t
	}
	return ft, ch, nil
}

// attrText is the attribute at, as the element of tag writes it.
func attrText(tag string, at ui.Attr) (string, error) {
	if raw, ok := at.Value.(rawAttr); ok {
		return string(raw), nil
	}
	return ui.AttrHTML(tag, at.Name, at.Value)
}

// classOf merges the caller's classes into the element's class attribute
// text s (` class="a b"`).
func classOf(tag, s, caller string) (string, error) {
	as := parseAttrs(s)
	if len(as) != 1 {
		return s, nil
	}
	return ui.AttrHTML(tag, "class", ui.MergeClasses(html.UnescapeString(as[0].value), caller))
}

// fwdEl renders a forward element: the caller's attributes after its tag
// name, then its own, or, for a call that gave it a child, the child with
// the forward element's attributes.
func (r *renderer) fwdEl(d *Dyn) (any, error) {
	var own []renderedAttr
	spread := make([]renderedAttr, 0, len(r.fwd))
	for _, at := range r.fwd.Attrs() {
		s, err := attrText(d.Tag, at)
		if err != nil {
			return nil, &RenderError{"forward element " + d.Tag, err}
		}
		spread = append(spread, parseAttrs(s)...)
	}
	callerClass := r.fwd.Class()
	if d.All && callerClass != "" {
		s, err := ui.AttrHTML(d.Tag, "class", callerClass)
		if err != nil {
			return nil, &RenderError{"forward element " + d.Tag, err}
		}
		spread = append(spread, parseAttrs(s)...)
	}
	for _, e := range d.FAttrs {
		if e.Or && r.fwd.Has(e.Name) {
			continue
		}
		s, err := r.flat(e.Tree)
		if err != nil {
			return nil, &RenderError{"forward element " + d.Tag, err}
		}
		if e.Class && callerClass != "" {
			if s, err = classOf(d.Tag, s, callerClass); err != nil {
				return nil, &RenderError{"forward element " + d.Tag, err}
			}
		}
		own = append(own, parseAttrs(s)...)
	}
	attrs := append(spread, own...)
	tag, void, kids := d.Tag, d.Void, (*Tree)(d.Kids)
	var kt *ui.Tree
	if ch := r.child; ch != nil {
		merged, err := donate(ch, attrs)
		if err != nil {
			return nil, &RenderError{"asChild " + ch.tag, err}
		}
		attrs, tag, void, kt = merged, ch.tag, ch.void, ch.kids
		kids = nil
	}
	var b strings.Builder
	for _, a := range attrs {
		b.WriteString(" " + a.name)
		if a.has {
			b.WriteString(`="` + a.value + `"`)
		}
	}
	if void {
		return &ui.Tree{Statics: []string{"<" + tag, ">"}, Dyn: []any{b.String()}}, nil
	}
	if kids != nil {
		t, err := r.tree(kids)
		if err != nil {
			return nil, err
		}
		kt = t
	}
	if kt == nil {
		kt = &ui.Tree{Statics: []string{""}}
	}
	return &ui.Tree{Statics: []string{"<" + tag, ">", "</" + tag + ">"}, Dyn: []any{b.String(), kt}}, nil
}

// parseAttrs reads attribute text, name="value" pairs and bare names each
// after a space, as the renderer writes them.
func parseAttrs(s string) []renderedAttr {
	var out []renderedAttr
	for i := 0; i < len(s); {
		for i < len(s) && s[i] == ' ' {
			i++
		}
		j := i
		for j < len(s) && s[j] != ' ' && s[j] != '=' {
			j++
		}
		if j == i {
			break
		}
		a := renderedAttr{name: s[i:j]}
		if j < len(s) && s[j] == '=' && j+1 < len(s) && s[j+1] == '"' {
			end := strings.IndexByte(s[j+2:], '"')
			if end < 0 {
				end = len(s) - j - 2
			}
			a.value, a.has = s[j+2:j+2+end], true
			j += 3 + end
		}
		out = append(out, a)
		i = j
	}
	return out
}

// donate is the child's attributes taking the forward element's: its own
// kept, its class merged last, two handlers of one event composed, the
// child's first, as ui.AsChild does.
func donate(ch *fwdChild, fwd []renderedAttr) ([]renderedAttr, error) {
	out := append([]renderedAttr(nil), ch.attrs...)
	for _, d := range fwd {
		i := -1
		for j, a := range out {
			if strings.EqualFold(a.name, d.name) || a.name == "class" && d.name == "class" || eventKey(a.name) != "" && eventKey(a.name) == eventKey(d.name) {
				i = j
				break
			}
		}
		switch {
		case i < 0:
			out = append(out, d)
		case d.name == "class":
			s, err := ui.AttrHTML(ch.tag, "class", ui.MergeClasses(html.UnescapeString(d.value), html.UnescapeString(out[i].value)))
			if err != nil {
				return nil, err
			}
			out[i].value = parseAttrs(s)[0].value
		case eventKey(d.name) != "":
			out[i] = composeHandlers(out[i], d)
		}
	}
	return out, nil
}

// eventKey is the event a handler attribute is for, "" for another.
func eventKey(name string) string {
	for _, p := range []string{"data-vk-on-", "data-vk-js-"} {
		if e, ok := strings.CutPrefix(name, p); ok {
			return e
		}
	}
	return ""
}

// ops are a handler attribute's commands: a handler id is a push.
func (a renderedAttr) ops() ([]json.RawMessage, bool) {
	if strings.HasPrefix(a.name, "data-vk-on-") {
		h, _ := json.Marshal(html.UnescapeString(a.value))
		return []json.RawMessage{json.RawMessage(`["push",{"h":` + string(h) + `}]`)}, true
	}
	var ops []json.RawMessage
	if err := json.Unmarshal([]byte(html.UnescapeString(a.value)), &ops); err != nil {
		return nil, false
	}
	return ops, true
}

// composeHandlers is first running, then second.
func composeHandlers(first, second renderedAttr) renderedAttr {
	a, okA := first.ops()
	b, okB := second.ops()
	if !okA || !okB {
		return first
	}
	j, _ := json.Marshal(append(a, b...))
	return renderedAttr{name: "data-vk-js-" + eventKey(first.name), value: ui.EscapeText(string(j)), has: true}
}

// subTrees are the trees inside d, for the walks over a template.
func (d *Dyn) subTrees() []*Tree {
	subs := []*Tree{d.Then, d.Else, d.Tree, d.Children, d.Island.fallback(), d.Kids, d.Fallback, d.Init}
	subs = append(subs, d.slotTrees()...)
	for _, as := range [][]FwdAttr{d.Fwd, d.FAttrs} {
		for _, a := range as {
			subs = append(subs, a.Tree)
		}
	}
	if c := d.AsChild; c != nil {
		subs = append(subs, c.Kids)
		for _, a := range c.Attrs {
			subs = append(subs, a.Tree)
		}
	}
	return subs
}

func (d *Dyn) decodeSpread(m map[string]json.RawMessage, at string) error {
	var err error
	if d.P, err = decodePath(m["p"], at+".p"); err != nil {
		return err
	}
	if err := json.Unmarshal(m["tag"], &d.Tag); err != nil || d.Tag == "" {
		return fmt.Errorf("%s.tag: %s isn't an element's name", at, short(m["tag"]))
	}
	if v, ok := m["mode"]; ok {
		if err := json.Unmarshal(v, &d.Mode); err != nil || d.Mode != "attrs" && d.Mode != "all" {
			return fmt.Errorf("%s.mode: %s, not \"attrs\" or \"all\"", at, short(v))
		}
	}
	return nil
}

func (d *Dyn) checkSpread(at string, tk *tokenizer, sc *scope) error {
	if d.hc.kind != stInTag {
		return fmt.Errorf("%s: a spread stands between a start tag's attributes, not %s", at, tk.where())
	}
	if sc == nil || sc.tpl == nil || len(d.P) != 1 || sc.tpl.params[d.P[0]] != ParamAttrs {
		return fmt.Errorf("%s: %s isn't the Attrs param of a template", at, strings.Join(d.P, "."))
	}
	return sc.check(d.P, at+".p")
}

// fallthroughOp is a method of the Fallthrough a component declares, as
// ui.Fallthrough has it: the caller's classes (ftclass), the element's own
// class merged with them (ftmerge, over the pieces it is written in),
// whether the caller sets an attribute (fthas), and the element's own
// value of it unless the caller does (ftor).
func (r *renderer) fallthroughOp(x *Expr) (any, error) {
	if x.Args[0].P == nil {
		return nil, fmt.Errorf("%s reads the component's Fallthrough param", x.Op)
	}
	ft, _ := r.path(x.Args[0].P).(ui.Fallthrough)
	rest := make([]any, 0, len(x.Args)-1)
	for i := 1; i < len(x.Args); i++ {
		v, err := r.value(&x.Args[i])
		if err != nil {
			return nil, err
		}
		rest = append(rest, v)
	}
	switch x.Op {
	case "ftclass":
		return ft.Class(), nil
	case "ftmerge":
		own := make([]any, len(rest))
		for i, v := range rest {
			own[i] = attrGo(v)
		}
		return fmt.Sprint(ft.Merge(own...)), nil
	case "fthas":
		name, _ := rest[0].(string)
		return ft.Has(name), nil
	}
	name, _ := rest[0].(string)
	return ft.Or(name, attrGo(rest[1])), nil
}

// spread writes the attributes a call passed on: as they were passed, or,
// when the spread names Attrs() or All(), as ui.Fallthrough gives them.
func (r *renderer) spread(d *Dyn) (any, error) {
	ft, _ := r.path(d.P).(ui.Fallthrough)
	switch d.Mode {
	case "attrs":
		ft = ft.Attrs()
	case "all":
		ft = ft.All()
	}
	var b strings.Builder
	for _, at := range ft {
		s, err := attrText(d.Tag, at)
		if err != nil {
			return nil, &RenderError{"attrs spread on " + d.Tag, err}
		}
		b.WriteString(s)
	}
	return b.String(), nil
}
