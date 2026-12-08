package host

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/internal/bridge"
	"github.com/vuka-lang/ui/v2/live/host/internal/kitreg"
)

// The ui kit on host pages (vuka-lang/vuka docs/design/host-engine.md,
// "The ui kit"): a <ui.Button …> tag in a host template compiles to a kit
// node, which the engine renders with the kit's own Go component — the
// same code, at the same speed, as a Go page's tag — inside the host
// component's tree:
//
//	kit  {"t":"kit", "component":"ui.Button", "props":{"variant":{"lit":"primary"}, "on":{"event":"save"}}, "children":<tree-or-null>}
//
// A prop's value is one of:
//
//	{"p":[…]} or {"lit":…}       a value, read in the scope the node renders in
//	{"event":"close", "args":[…]} an event of the page's: the component calls it as a Go handler, and the host gets the page's event
//	{"tree":<tree>, "let":"row"}  markup: a slot (<slot:footer>), let naming the value a func slot passes
//	{"items":[{"props":{…}, "tree":<tree>, "let":"row"}]}  a repeated slot (<slot:column>), one element each
//	{"icon":"plus", "class":"size-4"}  a node prop holding a built-in icon (ui.Icon(name, class))
//
// and "attrs", for a component that forwards attributes it has no prop
// for (ui.Fallthrough), lists them in order: [{"name":"data-id", "value":<value-or-literal>}].
// The props a component takes are kitschema.json's, generated from the
// kit's Go types (internal/kitgen): the schema the vuka compiler checks a
// host template against, so the compiler, the schema and the renderer are
// one list (internal/kitreg).

//go:generate go run ./internal/kitgen

//go:embed kitschema.json
var kitSchemaJSON []byte

// TKit is a kit node's type.
const TKit = "kit"

// KitSchema is the kit's schema: the components a host page renders and
// their props, as JSON (kitschema.json). The vuka CLI checks a host
// template's <ui.…> tags against it.
func KitSchema() []byte { return bytes.Clone(kitSchemaJSON) }

// KitStyles is the kit's stylesheet, ui.Styles: what a page using the kit
// links.
func KitStyles() string { return ui.Styles }

type kitSchema struct {
	V           int               `json:"v"`
	Components  []*kitComp        `json:"components"`
	Unavailable map[string]string `json:"unavailable"`
}

type kitComp struct {
	Name        string     `json:"name"`
	Children    bool       `json:"children"`
	Fallthrough bool       `json:"fallthrough"`
	Props       []*kitProp `json:"props"`

	entry kitreg.Entry
	props map[string]*kitProp
	state bool // a stateful component (ui.Stateful): an instance of its own
}

type kitProp struct {
	Name     string     `json:"name"`
	Field    string     `json:"field"`
	Kind     string     `json:"kind"`
	Type     string     `json:"type"`
	Values   []string   `json:"values"`
	Consts   []string   `json:"consts"`
	Required bool       `json:"required"`
	Slot     string     `json:"slot"`
	Content  string     `json:"content"`
	Props    []*kitProp `json:"props"`
	// Args is how many values the component passes an event prop's
	// handler: 0, or 1 (a page's number, a search's text).
	Args int `json:"args"`

	props map[string]*kitProp
}

var (
	kitOnce   sync.Once
	kitByName map[string]*kitComp
	kitAway   map[string]string
)

// kit is the kit's components by tag.
func kit() map[string]*kitComp {
	kitOnce.Do(func() {
		var s kitSchema
		if err := json.Unmarshal(kitSchemaJSON, &s); err != nil {
			panic("host: kitschema.json: " + err.Error())
		}
		entries := map[string]kitreg.Entry{}
		for _, e := range kitreg.Kit {
			entries[e.Name] = e
		}
		kitByName = map[string]*kitComp{}
		for _, c := range s.Components {
			e, ok := entries[c.Name]
			if !ok {
				panic("host: kitschema.json names " + c.Name + ", which kitreg doesn't: run go generate")
			}
			c.entry = e
			c.props = indexProps(c.Props)
			c.state = reflect.PointerTo(e.Type).Implements(reflect.TypeFor[ui.Stateful]())
			kitByName[c.Name] = c
		}
		kitAway = s.Unavailable
	})
	return kitByName
}

func indexProps(ps []*kitProp) map[string]*kitProp {
	m := make(map[string]*kitProp, len(ps))
	for _, p := range ps {
		m[p.Name] = p
		if p.Kind == "slots" {
			p.props = indexProps(p.Props)
		}
	}
	return m
}

// KitNode is a kit node's content: the component, its props by name, the
// attributes it forwards, and its content.
type KitNode struct {
	Component string
	Props     map[string]KitValue
	Attrs     []KitAttr
	Children  *Tree

	comp *kitComp
	site string // its place, for a stateful component's instance
}

// KitValue is a prop's value: Op a value-or-literal; Event (with Args) an
// event of the page's; Tree markup, Let naming the value a func slot
// passes it; Items a repeated slot's elements.
type KitValue struct {
	Op    *Operand
	Event string
	Args  []Operand
	Tree  *Tree
	Let   string
	Items []KitItem
	// Ops is a chain prop's command list (kind "chain"): what a ui.JS chain
	// is, as a js node holds it.
	Ops []Op
	// Icon is a node prop's built-in icon, IconClass its class.
	Icon, IconClass string
}

// KitItem is a repeated slot's element: its props and its content.
type KitItem struct {
	Props map[string]KitValue
	Tree  *Tree
	Let   string
}

// KitAttr is an attribute the component forwards to its root.
type KitAttr struct {
	Name  string  `json:"name"`
	Value Operand `json:"value"`
}

func init() {
	nodeFields[TKit] = struct{ required, optional []string }{[]string{"t", "component", "props"}, []string{"attrs", "children"}}
}

var kitSites struct {
	sync.Mutex
	n int
}

func (d *Dyn) decodeKit(m map[string]json.RawMessage, at string) error {
	k := &KitNode{}
	if err := json.Unmarshal(m["component"], &k.Component); err != nil {
		return fmt.Errorf("%s.component: want a string: %v", at, err)
	}
	props, err := decodeKitProps(m["props"], at+".props")
	if err != nil {
		return err
	}
	k.Props = props
	if a, ok := m["attrs"]; ok && !isNull(a) {
		var raws []json.RawMessage
		if err := json.Unmarshal(a, &raws); err != nil {
			return fmt.Errorf("%s.attrs: want a list: %v", at, err)
		}
		for i, r := range raws {
			aat := fmt.Sprintf("%s.attrs[%d]", at, i)
			am, err := fields(r, aat, "name", "value")
			if err != nil {
				return err
			}
			var ka KitAttr
			if err := json.Unmarshal(am["name"], &ka.Name); err != nil || !isAttrName(ka.Name) {
				return fmt.Errorf("%s.name: %s isn't an attribute's name", aat, short(am["name"]))
			}
			if ka.Value, err = decodeOperand(am["value"], aat+".value"); err != nil {
				return err
			}
			k.Attrs = append(k.Attrs, ka)
		}
	}
	if c, ok := m["children"]; ok && !isNull(c) {
		if k.Children, err = decodeTree(c, at+".children"); err != nil {
			return err
		}
	}
	kitSites.Lock()
	kitSites.n++
	k.site = "host-kit:" + k.Component + "#" + strconv.Itoa(kitSites.n)
	kitSites.Unlock()
	d.Kit = k
	return nil
}

func decodeKitProps(raw json.RawMessage, at string) (map[string]KitValue, error) {
	var rs map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rs); err != nil || rs == nil {
		return nil, fmt.Errorf("%s: want an object of the props' values", at)
	}
	out := make(map[string]KitValue, len(rs))
	for name, r := range rs {
		if !isIdent(name) {
			return nil, fmt.Errorf("%s: %q isn't a prop's name", at, name)
		}
		v, err := decodeKitValue(r, at+"."+name)
		if err != nil {
			return nil, err
		}
		out[name] = v
	}
	return out, nil
}

func decodeKitValue(raw json.RawMessage, at string) (KitValue, error) {
	m, err := fields(raw, at, "p", "lit", "event", "args", "tree", "let", "items", "icon", "class", "ops")
	if err != nil {
		return KitValue{}, fmt.Errorf("%s (a prop's value is {\"p\"}, {\"lit\"}, {\"event\"}, {\"tree\"} or {\"items\"})", err)
	}
	var v KitValue
	has := func(k string) bool { _, ok := m[k]; return ok }
	switch {
	case has("p") || has("lit"):
		if len(m) != 1 {
			return v, fmt.Errorf("%s: a value-or-literal has p or lit alone", at)
		}
		o, err := decodeOperand(raw, at)
		if err != nil {
			return v, err
		}
		v.Op = &o
	case has("icon"):
		for k := range m {
			if k != "icon" && k != "class" {
				return v, fmt.Errorf("%s: an icon has icon and class, not %s", at, k)
			}
		}
		if err := json.Unmarshal(m["icon"], &v.Icon); err != nil || v.Icon == "" {
			return v, fmt.Errorf("%s.icon: %s isn't an icon's name", at, short(m["icon"]))
		}
		if c, ok := m["class"]; ok && !isNull(c) {
			if err := json.Unmarshal(c, &v.IconClass); err != nil {
				return v, fmt.Errorf("%s.class: want a string", at)
			}
		}
	case has("event"):
		for k := range m {
			if k != "event" && k != "args" {
				return v, fmt.Errorf("%s: an event has event and args, not %s", at, k)
			}
		}
		if err := json.Unmarshal(m["event"], &v.Event); err != nil || !isIdent(v.Event) {
			return v, fmt.Errorf("%s.event: %s isn't an event's name", at, short(m["event"]))
		}
		if a, ok := m["args"]; ok && !isNull(a) {
			if v.Args, err = decodeOperands(a, at+".args"); err != nil {
				return v, err
			}
		}
	case has("tree"):
		for k := range m {
			if k != "tree" && k != "let" {
				return v, fmt.Errorf("%s: markup has tree and let, not %s", at, k)
			}
		}
		if v.Tree, err = decodeTree(m["tree"], at+".tree"); err != nil {
			return v, err
		}
		if l, ok := m["let"]; ok && !isNull(l) {
			if err := json.Unmarshal(l, &v.Let); err != nil || !isIdent(v.Let) {
				return v, fmt.Errorf("%s.let: %s isn't a name", at, short(l))
			}
		}
	case has("ops"):
		if len(m) != 1 {
			return v, fmt.Errorf("%s: a chain has ops alone", at)
		}
		if v.Ops, err = decodeOps(m["ops"], at+".ops"); err != nil {
			return v, err
		}
		if v.Ops == nil {
			v.Ops = []Op{}
		}
	case has("items"):
		if len(m) != 1 {
			return v, fmt.Errorf("%s: a repeated slot has items alone", at)
		}
		var rs []json.RawMessage
		if err := json.Unmarshal(m["items"], &rs); err != nil {
			return v, fmt.Errorf("%s.items: want a list: %v", at, err)
		}
		v.Items = []KitItem{}
		for i, r := range rs {
			iat := fmt.Sprintf("%s.items[%d]", at, i)
			im, err := fields(r, iat, "props", "tree", "let")
			if err != nil {
				return v, err
			}
			var it KitItem
			if p, ok := im["props"]; ok && !isNull(p) {
				if it.Props, err = decodeKitProps(p, iat+".props"); err != nil {
					return v, err
				}
			}
			if t, ok := im["tree"]; ok && !isNull(t) {
				if it.Tree, err = decodeTree(t, iat+".tree"); err != nil {
					return v, err
				}
			}
			if l, ok := im["let"]; ok && !isNull(l) {
				if err := json.Unmarshal(l, &it.Let); err != nil || !isIdent(it.Let) {
					return v, fmt.Errorf("%s.let: %s isn't a name", iat, short(l))
				}
			}
			v.Items = append(v.Items, it)
		}
	default:
		return v, fmt.Errorf("%s: a prop's value is {\"p\"}, {\"lit\"}, {\"event\"}, {\"tree\"} or {\"items\"}", at)
	}
	return v, nil
}

// isAttrName reports whether s may name a forwarded attribute: lower-case
// letters, digits, - and :, from a letter.
func isAttrName(s string) bool {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == ':' || c == '_') {
			return false
		}
	}
	return true
}

func (v KitValue) MarshalJSON() ([]byte, error) {
	switch {
	case v.Op != nil:
		return json.Marshal(*v.Op)
	case v.Icon != "":
		return json.Marshal(struct {
			Icon  string `json:"icon"`
			Class string `json:"class,omitempty"`
		}{v.Icon, v.IconClass})
	case v.Event != "":
		return json.Marshal(struct {
			Event string    `json:"event"`
			Args  []Operand `json:"args,omitempty"`
		}{v.Event, v.Args})
	case v.Ops != nil:
		var b bytes.Buffer
		b.WriteString(`{"ops":[`)
		for i, o := range v.Ops {
			if i > 0 {
				b.WriteByte(',')
			}
			name, _ := json.Marshal(o.Name)
			b.WriteString("[" + string(name) + ",{")
			for j, a := range o.Args {
				if j > 0 {
					b.WriteByte(',')
				}
				k, _ := json.Marshal(a.K)
				b.Write(k)
				b.WriteByte(':')
				b.Write(a.V)
			}
			b.WriteString("}]")
		}
		b.WriteString("]}")
		return b.Bytes(), nil
	case v.Tree != nil:
		return json.Marshal(struct {
			Tree *Tree  `json:"tree"`
			Let  string `json:"let,omitempty"`
		}{v.Tree, v.Let})
	}
	items := v.Items
	if items == nil {
		items = []KitItem{}
	}
	return json.Marshal(struct {
		Items []KitItem `json:"items"`
	}{items})
}

func (it KitItem) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Props map[string]KitValue `json:"props,omitempty"`
		Tree  *Tree               `json:"tree,omitempty"`
		Let   string              `json:"let,omitempty"`
	}{it.Props, it.Tree, it.Let})
}

func (k *KitNode) marshal() ([]byte, error) {
	props := k.Props
	if props == nil {
		props = map[string]KitValue{}
	}
	return json.Marshal(struct {
		T         string              `json:"t"`
		Component string              `json:"component"`
		Props     map[string]KitValue `json:"props"`
		Attrs     []KitAttr           `json:"attrs,omitempty"`
		Children  *Tree               `json:"children,omitempty"`
	}{TKit, k.Component, props, k.Attrs, k.Children})
}

// checkKit checks a kit node where it stands: in text, naming a kit
// component, each prop one the component has, of a value its kind takes
// (a literal of its kind, an enum's literal one of its values), each
// event one the component declares, the required props set, content only
// for a component taking it, attributes only for one forwarding them.
func (d *Dyn) checkKit(at string, tk *tokenizer, sc *scope) error {
	k := d.Kit
	if d.hc.kind != stText {
		return fmt.Errorf("%s: a kit component renders in text, not %s", at, tk.where())
	}
	c := kit()[k.Component]
	if c == nil {
		if why, ok := kitAway[k.Component]; ok {
			return fmt.Errorf("%s: %s doesn't render on a host page: %s", at, k.Component, why)
		}
		return fmt.Errorf("%s: %s isn't a component of the ui kit%s", at, k.Component, didYouMean(k.Component, keys(kit())))
	}
	k.comp = c
	if _, ok := k.Props["for"]; isFormTag(c.Name) && !ok {
		return fmt.Errorf("%s: ui.Form renders a form field of the state: for={signup} (a plain form is a <form onSubmit={…}>)", at)
	}
	if err := checkKitProps(at+".props", c.Name, c.props, k.Props, *tk, sc); err != nil {
		return err
	}
	for i, a := range k.Attrs {
		aat := fmt.Sprintf("%s.attrs[%d]", at, i)
		if !c.Fallthrough {
			return fmt.Errorf("%s: %s forwards no attributes, and has no prop %q", aat, c.Name, a.Name)
		}
		if !a.Value.IsLit {
			if err := sc.check(a.Value.P, aat+".value"); err != nil {
				return err
			}
		}
	}
	if k.Children != nil {
		if !c.Children {
			return fmt.Errorf("%s.children: %s takes no content", at, c.Name)
		}
		if err := armBalanced(k.Children, at+".children", *tk, sc); err != nil {
			return err
		}
	}
	return nil
}

func checkKitProps(at, comp string, props map[string]*kitProp, vals map[string]KitValue, tk tokenizer, sc *scope) error {
	names := make([]string, 0, len(vals))
	for n := range vals {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		p := props[n]
		pat := at + "." + n
		if p == nil {
			return fmt.Errorf("%s: %s has no prop %q%s", pat, comp, n, didYouMean(n, keys(props)))
		}
		if err := checkKitValue(pat, comp, p, vals[n], tk, sc); err != nil {
			return err
		}
	}
	for _, n := range keys(props) {
		if p := props[n]; p.Required {
			if _, ok := vals[n]; !ok {
				return fmt.Errorf("%s: %s's %s is required", at, comp, n)
			}
		}
	}
	return nil
}

func checkKitValue(at, comp string, p *kitProp, v KitValue, tk tokenizer, sc *scope) error {
	want := func(what string) error {
		return fmt.Errorf("%s: %s's %s is %s", at, comp, p.Name, what)
	}
	switch p.Kind {
	case kindForm:
		return checkFormProp(at, comp, v, sc) // form.go
	case "go":
		return fmt.Errorf("%s: %s's %s takes a Go value (%s), which a host page has none of", at, comp, p.Name, p.Type)
	case "chain":
		if v.Ops == nil {
			return want("a chain: {\"ops\":[…]}")
		}
		return checkOps(v.Ops, at+".ops", sc)
	case "event":
		if v.Event == "" {
			return want("an event: {\"event\":…}")
		}
		if sc != nil && sc.slots != nil {
			return fmt.Errorf("%s: a layout binds no events: layouts are stateless (bind %s in the page)", at, v.Event)
		}
		if sc != nil && sc.events != nil && !sc.events[v.Event] {
			return fmt.Errorf("%s: event %q isn't one the component declares (events)", at, v.Event)
		}
		return checkOperands(at+".args", v.Args, sc)
	case "slot":
		if v.Tree == nil {
			return want("markup: {\"tree\":…, \"let\":…}")
		}
		return armBalanced(v.Tree, at+".tree", tk, letScope(sc, v.Let))
	case "slots":
		if v.Op != nil && p.Content == "" {
			return checkKitLit(at, comp, p, v, sc)
		}
		if v.Items == nil {
			return want("a repeated slot: {\"items\":[…]}")
		}
		for i, it := range v.Items {
			iat := fmt.Sprintf("%s.items[%d]", at, i)
			if it.Tree != nil {
				if p.Content == "" {
					return fmt.Errorf("%s: a %s element takes no content", iat, p.Slot)
				}
				if _, set := it.Props[p.Content]; set {
					return fmt.Errorf("%s: %s is the content, and set as a prop too", iat, p.Content)
				}
				if err := armBalanced(it.Tree, iat+".tree", tk, letScope(sc, it.Let)); err != nil {
					return err
				}
			}
			if err := checkKitProps(iat+".props", comp+"'s "+p.Slot, p.props, it.Props, tk, sc); err != nil {
				return err
			}
		}
		return nil
	case "node":
		if v.Icon != "" {
			return nil
		}
		if v.Tree != nil {
			if v.Let != "" {
				return fmt.Errorf("%s: %s's %s takes no let: it is a Node", at, comp, p.Name)
			}
			return armBalanced(v.Tree, at+".tree", tk, sc)
		}
	}
	return checkKitLit(at, comp, p, v, sc)
}

// checkKitLit checks a prop set to a value-or-literal.
func checkKitLit(at, comp string, p *kitProp, v KitValue, sc *scope) error {
	if v.Op == nil {
		return fmt.Errorf("%s: %s's %s is a value: {\"p\":…} or {\"lit\":…}", at, comp, p.Name)
	}
	if !v.Op.IsLit {
		return sc.check(v.Op.P, at)
	}
	if why := kitLitFits(p, v.Op.Lit); why != "" {
		return fmt.Errorf("%s: %s, and %s's %s %s", at, jsonType(v.Op.Lit), comp, p.Name, why)
	}
	return nil
}

// kitLitFits is why a literal isn't a value of p's kind; "" when it is.
func kitLitFits(p *kitProp, lit any) string {
	if lit == nil {
		return ""
	}
	switch p.Kind {
	case "string":
		if _, ok := lit.(string); !ok {
			return "is a string"
		}
	case "enum":
		s, ok := lit.(string)
		if !ok {
			return "is a " + p.Type + ", one of " + quoteAll(p.Values)
		}
		if !slices.Contains(p.Values, s) {
			return fmt.Sprintf("is a %s, one of %s, and %q isn't", p.Type, quoteAll(p.Values), s)
		}
	case "bool":
		if _, ok := lit.(bool); !ok {
			return "is a bool"
		}
	case "int":
		f, ok := lit.(float64)
		if !ok || f != math.Trunc(f) {
			return "is a whole number"
		}
	case "float":
		if _, ok := lit.(float64); !ok {
			return "is a number"
		}
	case "node":
		switch lit.(type) {
		case string, float64, bool:
		default:
			return "is text or markup"
		}
	case "list", "slots":
		if _, ok := lit.([]any); !ok {
			return "is a list"
		}
	case "object":
		if _, ok := lit.(map[string]any); !ok {
			return "is an object"
		}
	}
	return ""
}

func quoteAll(ss []string) string {
	q := make([]string, len(ss))
	for i, s := range ss {
		q[i] = strconv.Quote(s)
	}
	return strings.Join(q, ", ")
}

func checkOperands(at string, ops []Operand, sc *scope) error {
	for i, o := range ops {
		if !o.IsLit {
			if err := sc.check(o.P, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// letScope is sc with name, a slot's let, bound as a loop's item is.
func letScope(sc *scope, name string) *scope {
	if sc == nil || name == "" {
		return sc
	}
	in := *sc
	in.loops = append(slices.Clip(sc.loops), name)
	return &in
}

// kitTrees are the trees inside a kit node: its content, its slots', its
// repeated slots' elements'.
func (k *KitNode) kitTrees() []*Tree {
	var out []*Tree
	if k == nil {
		return nil
	}
	out = append(out, k.Children)
	var props func(map[string]KitValue)
	props = func(ps map[string]KitValue) {
		for _, n := range keys(ps) {
			v := ps[n]
			if v.Tree != nil {
				out = append(out, v.Tree)
			}
			for _, it := range v.Items {
				out = append(out, it.Tree)
				props(it.Props)
			}
		}
	}
	props(k.Props)
	return out
}

// kitEvents are the events a kit node's props name, its elements' too.
func (k *KitNode) kitEvents() []string {
	var out []string
	var props func(map[string]KitValue)
	props = func(ps map[string]KitValue) {
		for _, n := range keys(ps) {
			v := ps[n]
			if v.Event != "" {
				out = append(out, v.Event)
			}
			for _, it := range v.Items {
				props(it.Props)
			}
		}
	}
	props(k.Props)
	return out
}

// Rendering. The node's props fill a value of the component's Go type,
// which the kit renders as it does in a Go page: a *ui.Tree the engine's
// tree builder makes of it (ui.BuildTree), with the kit's own frames and
// fingerprints, in the render's context — so a handler the component
// renders registers with the host component's instance, and a stateful
// component's tag places an instance of its own under it.

// kit renders a kit node.
func (r *renderer) kit(d *Dyn) (any, error) {
	k := d.Kit
	c := k.comp
	if c == nil {
		return nil, &RenderError{"kit " + k.Component, fmt.Errorf("the node isn't checked: decode its tree with DecodeTree or in a manifest")}
	}
	if c.Name == "ui.RowForm" {
		n, err := r.rowForm(k)
		if err != nil {
			return nil, &RenderError{"kit " + k.Component, err}
		}
		t, err := ui.BuildTree(r.context(), n, false)
		if err != nil {
			return nil, &RenderError{"kit " + k.Component, err}
		}
		return t, nil
	}
	v := reflect.New(c.entry.Type).Elem()
	if err := r.setKitProps(v, c.Name, c.props, k.Props); err != nil {
		return nil, &RenderError{"kit " + k.Component, err}
	}
	if k.Children != nil {
		v.FieldByName("Children").Set(reflect.ValueOf(ui.Node(r.markup(k.Children, "", nil))))
	}
	if len(k.Attrs) > 0 {
		attrs := make(ui.Fallthrough, len(k.Attrs))
		for i, a := range k.Attrs {
			attrs[i] = ui.Attr{Name: a.Name, Value: attrValue(r.operand(a.Value))}
		}
		for _, f := range reflect.VisibleFields(c.entry.Type) {
			switch {
			case f.Type == reflect.TypeFor[ui.Fallthrough]():
				v.FieldByIndex(f.Index).Set(reflect.ValueOf(attrs))
			case c.Name == "ui.FormElement" && f.Name == "Attrs":
				v.FieldByIndex(f.Index).Set(reflect.ValueOf([]ui.Attr(attrs)))
			}
		}
	}
	var n ui.Node
	switch {
	case c.state:
		p := reflect.New(c.entry.Type)
		p.Elem().Set(v)
		n = &ui.ComponentNode{Site: k.site, Props: p.Interface().(ui.Stateful)}
	case c.entry.Func != nil:
		n = c.entry.Func(v.Interface())
	default:
		n = v.Interface().(ui.Node)
	}
	t, err := ui.BuildTree(r.context(), n, false)
	if err != nil {
		return nil, &RenderError{"kit " + k.Component, err}
	}
	return t, nil
}

func (r *renderer) context() context.Context {
	if r.ctx == nil {
		return context.Background()
	}
	return r.ctx
}

// attrValue is a forwarded attribute's value as a Go attribute takes it:
// true writes it bare, false or null leaves it out, a whole number is an
// int.
func attrValue(v any) any {
	switch x := normalNumber(v).(type) {
	case nil:
		return nil
	case bool, string:
		return x
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int(x)
		}
		return x
	}
	s, _ := text(v)
	return s
}

func (r *renderer) setKitProps(v reflect.Value, comp string, props map[string]*kitProp, vals map[string]KitValue) error {
	for _, n := range keys(vals) {
		p := props[n]
		if p == nil {
			return fmt.Errorf("%s has no prop %q", comp, n)
		}
		f := v.FieldByName(p.Field)
		if !f.IsValid() || !f.CanSet() {
			return fmt.Errorf("%s's %s isn't a field of %s", comp, n, v.Type())
		}
		switch {
		case p.Kind == kindForm:
			// a host form, or one of its fields (form.go)
			x, err := r.formProp(comp, vals[n])
			if err != nil {
				return fmt.Errorf("%s's %s: %w", comp, n, err)
			}
			f.Set(reflect.ValueOf(x))
			continue
		case isFormTag(comp) && p.Kind == "event":
			// the form's events run as its handlers, its values their
			// first argument (form.go)
			if fv, ok := vals["for"]; ok && fv.Op != nil && !fv.Op.IsLit && len(fv.Op.P) > 0 {
				f.Set(reflect.ValueOf(r.formHandler(p.Name, vals[n], fv.Op.P[0])))
				continue
			}
		}
		if err := r.setKitProp(f, p, vals[n]); err != nil {
			return fmt.Errorf("%s's %s: %w", comp, n, err)
		}
	}
	return nil
}

func (r *renderer) setKitProp(f reflect.Value, p *kitProp, kv KitValue) error {
	if f.Kind() == reflect.Pointer && p.Kind != "node" && p.Kind != "slots" {
		x := reflect.New(f.Type().Elem())
		if kv.Op != nil && r.operand(*kv.Op) != nil {
			if err := setKitValue(x.Elem(), p.Kind, r.operand(*kv.Op)); err != nil {
				return err
			}
			f.Set(x)
		}
		return nil
	}
	switch p.Kind {
	case "chain":
		j, err := r.ops(kv.Ops)
		if err != nil {
			return &RenderError{"chain " + p.Name, err}
		}
		if c := bridge.RawJS(j); c != nil {
			f.Set(reflect.ValueOf(c))
		}
		return nil
	case "event":
		f.Set(reflect.ValueOf(r.callback(p, kv.Event, kv.Args)))
		return nil
	case "slot":
		f.Set(r.slotFunc(f.Type(), kv.Tree, kv.Let))
		return nil
	case "slots":
		if kv.Op != nil {
			return setKitValue(f, "list", r.operand(*kv.Op))
		}
		return r.setSlots(f, p, kv.Items)
	case "node":
		if kv.Icon != "" {
			var class []string
			if kv.IconClass != "" {
				class = append(class, kv.IconClass)
			}
			f.Set(reflect.ValueOf(ui.Icon(kv.Icon, class...)))
			return nil
		}
		if kv.Tree != nil {
			f.Set(reflect.ValueOf(ui.Node(r.markup(kv.Tree, "", nil))))
			return nil
		}
		v := r.operand(*kv.Op)
		if v == nil {
			return nil
		}
		s, err := text(v)
		if err != nil {
			return err
		}
		f.Set(reflect.ValueOf(ui.Node(ui.Text(s))))
		return nil
	}
	return setKitValue(f, p.Kind, r.operand(*kv.Op))
}

// setKitValue sets f, of a prop of kind, to the JSON value v.
func setKitValue(f reflect.Value, kind string, v any) error {
	if v == nil {
		return nil
	}
	switch kind {
	case "string", "enum":
		s, err := text(v)
		if err != nil {
			return err
		}
		f.SetString(s)
	case "bool":
		f.SetBool(truthy(v))
	case "int":
		n, ok := normalNumber(v).(float64)
		if !ok {
			s, _ := text(v)
			x, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			if err != nil {
				return fmt.Errorf("%s isn't a number", jsonType(v))
			}
			n = x
		}
		f.SetInt(int64(n))
	case "float":
		n, ok := normalNumber(v).(float64)
		if !ok {
			return fmt.Errorf("%s isn't a number", jsonType(v))
		}
		f.SetFloat(n)
	case "any":
		f.Set(reflect.ValueOf(goValue(v)))
	case "list", "object":
		j, err := marshal(v)
		if err != nil {
			return err
		}
		x := reflect.New(f.Type())
		if err := json.Unmarshal(j, x.Interface()); err != nil {
			return fmt.Errorf("%s doesn't fit %s: %v", jsonType(v), f.Type(), err)
		}
		fixKitValue(x.Elem())
		f.Set(x.Elem())
	default:
		return fmt.Errorf("a prop of kind %s", kind)
	}
	return nil
}

// goValue is a JSON value as Go code would hold it for an any prop: a
// whole number an int64 (12840, which a Tile shows as 12,840), lists and
// objects element by element.
func goValue(v any) any {
	switch x := normalNumber(v).(type) {
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x)
		}
		return x
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = goValue(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = goValue(e)
		}
		return out
	}
	return v
}

var pageAny = reflect.TypeFor[ui.Page[any]]()

// fixKitValue completes a value decoded from JSON: a page without its
// counts (Pages, HasPrev, HasNext) gets them from its items, total, page
// and size, as ui.NewPage makes one; an event a list's element holds
// (a Tab's On) is dropped, as no JSON names a Go handler.
func fixKitValue(v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		if v.Type() == pageAny {
			p := v.Interface().(ui.Page[any])
			if p.Pages == 0 && p.Total > 0 {
				all := p.All
				p = ui.NewPage(p.Items, p.Total, p.Page, p.Size)
				p.All = all
				v.Set(reflect.ValueOf(p))
			}
			return
		}
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			if f.Type == reflect.TypeFor[any]() && strings.HasPrefix(f.Name, "On") {
				v.Field(i).Set(reflect.Zero(f.Type))
				continue
			}
			fixKitValue(v.Field(i))
		}
	case reflect.Slice:
		for i := range v.Len() {
			fixKitValue(v.Index(i))
		}
	}
}

// setSlots sets f, a slice of structs, to the repeated slot's elements.
func (r *renderer) setSlots(f reflect.Value, p *kitProp, items []KitItem) error {
	out := reflect.MakeSlice(f.Type(), len(items), len(items))
	for i, it := range items {
		e := out.Index(i)
		if err := r.setKitProps(e, p.Slot, p.props, it.Props); err != nil {
			return err
		}
		if it.Tree != nil {
			cp := p.props[p.Content]
			cf := e.FieldByName(cp.Field)
			if cp.Kind == "slot" {
				cf.Set(r.slotFunc(cf.Type(), it.Tree, it.Let))
			} else {
				cf.Set(reflect.ValueOf(ui.Node(r.markup(it.Tree, "", nil))))
			}
		}
	}
	f.Set(out)
	return nil
}

// slotFunc is a func of type ft (func(T) ui.Node) rendering t with let
// naming its argument.
func (r *renderer) slotFunc(ft reflect.Type, t *Tree, let string) reflect.Value {
	return reflect.MakeFunc(ft, func(in []reflect.Value) []reflect.Value {
		var arg any
		if len(in) == 1 {
			arg = in[0].Interface()
		}
		return []reflect.Value{reflect.ValueOf(ui.Node(r.markup(t, let, rowValue(arg)))).Convert(ft.Out(0))}
	})
}

// rowValue is a row a kit component passes a slot: what the host gave it,
// or, rows erased to pointers, the value pointed to.
func rowValue(v any) any {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer && !rv.IsNil() {
		return rv.Elem().Interface()
	}
	return v
}

// markup is t as a Node a kit component places: rendered, when the
// component renders it, in the scope the kit node renders in, let (when
// set) naming val as a loop names its item.
func (r *renderer) markup(t *Tree, let string, val any) *irMarkup {
	in := *r
	in.vars = slices.Clone(r.vars)
	if let != "" {
		in.vars = append(in.vars, loopVar{name: let, item: val})
	}
	return &irMarkup{r: &in, t: t}
}

// irMarkup is a tree of the IR as a ui.TreeNode: what a kit component's
// content and slots are.
type irMarkup struct {
	r *renderer
	t *Tree
}

func (m *irMarkup) RenderTree(ctx context.Context) (*ui.Tree, error) {
	r := *m.r
	r.ctx = ctx
	return r.tree(m.t)
}

func (m *irMarkup) Render(ctx context.Context, w io.Writer) error {
	t, err := m.RenderTree(ctx)
	if err != nil {
		return err
	}
	var b strings.Builder
	t.HTMLIn(ctx, &b)
	_, err = io.WriteString(w, b.String())
	return err
}

// callback is what an event prop holds: a handler the kit component
// renders as it renders any Go handler — registered with the session for
// the host component's instance — which, called, runs the page's event, a
// host event call. Its Go type is the one a Go page's handler of the prop
// has, as far as the kit's markup can tell (the schema's args): no
// parameter, or the one value the component passes (a page's number, a
// search box's text), so a push of it renders as a Go page's does. Bound
// arguments make it a Push of them, as on={Remove(o.ID)} is in Go: a
// handler taking each as the JSON it is sent as.
func (r *renderer) callback(p *kitProp, event string, args []Operand) any {
	call := func(ctx context.Context, args []any) error {
		if r.events == nil {
			return fmt.Errorf("host: event %s: no live component renders this markup", event)
		}
		return r.events(ctx, event, args)
	}
	if len(args) > 0 {
		vals := make([]any, len(args))
		in := []reflect.Type{reflect.TypeFor[context.Context]()}
		for i, o := range args {
			vals[i] = goValue(r.operand(o))
			in = append(in, reflect.TypeFor[json.RawMessage]())
		}
		ft := reflect.FuncOf(in, []reflect.Type{reflect.TypeFor[error]()}, false)
		fn := reflect.MakeFunc(ft, func(xs []reflect.Value) []reflect.Value {
			ctx := xs[0].Interface().(context.Context)
			got := make([]any, 0, len(xs)-1)
			for _, x := range xs[1:] {
				var v any
				if raw := x.Interface().(json.RawMessage); len(raw) > 0 {
					json.Unmarshal(raw, &v)
				}
				got = append(got, v)
			}
			err := call(ctx, got)
			return []reflect.Value{reflect.ValueOf(&err).Elem()}
		})
		return ui.JS.Push(fn.Interface(), vals...)
	}
	if p.Args == 1 {
		return func(ctx context.Context, v string) error { return call(ctx, []any{v}) }
	}
	return func(ctx context.Context) error { return call(ctx, nil) }
}

// UsesKit reports whether the manifest renders the ui kit: a kit node in a
// component's, a layout's or a template's tree. Its pages then link the
// kit's stylesheet (KitStyles), as a Go app's pages using the kit do.
func (m *Manifest) UsesKit() bool {
	var trees []*Tree
	for _, c := range m.Components {
		trees = append(trees, c.IR)
	}
	for _, l := range m.Layouts {
		trees = append(trees, l.IR)
	}
	for _, t := range m.Templates {
		trees = append(trees, t.IR)
	}
	found := false
	for _, t := range trees {
		walk(t, func(d *Dyn) {
			if d.T == TKit {
				found = true
			}
		})
	}
	return found
}
