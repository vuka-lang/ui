package host

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/vuka-lang/ui/v2"
)

// Template components (vuka-lang/vuka docs/design/host-engine.md,
// "Template components"): the stateless templates of a host build's
// components directory, which a tree renders with a call node:
//
//	call      {"t":"call", "component":"components.Card", "args":{"title":<value-or-literal>…}, "children":<tree-or-null>}
//	children  {"t":"children"}
//
// A call renders the template's tree against its args, each read in the
// caller's scope, as a *ui.Tree of its own: the template's statics and
// fingerprint, whoever calls it and however often, so a session sends
// them once. Children, the caller's content, renders in the caller's
// scope — its state and loops as they were at the call — where the
// template's tree holds a children node, a *ui.TreeList of it (empty
// without content). The manifest declares the templates; every call is
// checked against them when it is decoded.

// MaxCallDepth is how deep template calls nest in one render: a call
// beyond it fails the render, naming the template (a recursion that
// doesn't stop at these values).
const MaxCallDepth = 64

// Template is a template component: its name, its params, whether its
// tree renders its caller's content (children), and its tree.
type Template struct {
	Name     string  `json:"name"`
	Params   []Param `json:"params"`
	Children bool    `json:"children"`
	// HTMLMethods are the template's own methods whose result is markup
	// it trusts, which a prop of markup may be given (trustedHTML).
	HTMLMethods []string `json:"html_methods,omitempty"`
	IR          *Tree    `json:"ir"`

	params map[string]ParamKind
	events []string  // the events its sends name, the templates it calls' too
	uses   *treeUses // the variables its tree reads, the templates it calls (cache.go)
}

// Param is a template's param: its name and its kind.
type Param struct {
	Name string    `json:"name"`
	Kind ParamKind `json:"kind"`
}

// ParamKind is how a template reads a param: a list it ranges over, an
// object whose member it reads, or any value.
type ParamKind string

const (
	ParamAny    ParamKind = "any"
	ParamObject ParamKind = "object"
	ParamList   ParamKind = "list"
	// ParamSignal is a signal of the caller's, handed on (signalprop.go).
	ParamSignal ParamKind = "signal"
	// ParamAttrs is a template's Attrs: what its call passes on, which
	// its markup spreads on an element (fwd.go).
	ParamAttrs ParamKind = "attrs"
	// ParamSlot is a slot a caller fills (slots.go): a value of markup, or
	// null when the caller left it out.
	ParamSlot ParamKind = "slot"
	// ParamHTML is markup its callers trust (a prop of full vuka's
	// ui.RawHTML): a call's argument is a state field of kind html, or one
	// of the caller's own params of this kind, and the template writes it
	// as is.
	ParamHTML ParamKind = "html"
)

func init() {
	nodeFields[TCall] = struct{ required, optional []string }{[]string{"t", "component", "args"}, []string{"children", "key", "fwd", "fwdtag", "aschild"}}
	nodeFields[TChildren] = struct{ required, optional []string }{[]string{"t"}, nil}
}

type dynJSON Dyn

// MarshalJSON is the node as the IR writes it: a call's args an object,
// its deps after its members.
func (d Dyn) MarshalJSON() ([]byte, error) {
	b, err := d.marshalNode()
	if err != nil || d.Deps == nil && d.BDeps == nil || len(b) < 2 || b[len(b)-1] != '}' {
		return b, err
	}
	var tail []byte
	if d.Deps != nil {
		j, _ := json.Marshal(d.Deps)
		tail = append(append(tail, `,"deps":`...), j...)
	}
	if d.BDeps != nil {
		j, _ := json.Marshal(d.BDeps)
		tail = append(append(tail, `,"bdeps":`...), j...)
	}
	return append(append(b[:len(b)-1:len(b)-1], tail...), '}'), nil
}

func (d Dyn) marshalNode() ([]byte, error) {
	if b, ok, err := d.marshalExprNode(); ok {
		return b, err
	}
	if d.T == TKit && d.Kit != nil {
		return d.Kit.marshal()
	}
	if d.T == TFwdEl {
		return d.marshalFwdEl()
	}
	if d.T == TSpread {
		return json.Marshal(struct {
			T   string `json:"t"`
			P   Path   `json:"p"`
			Tag string `json:"tag"`
		}{d.T, d.P, d.Tag})
	}
	if d.T == TIsland && d.Island != nil {
		return d.Island.marshal(d.Children)
	}
	if d.T == TFor && d.Key != nil && len(d.Key) == 0 {
		// "key": [] (the item keys itself) survives the round trip,
		// which omitempty would drop
		return json.Marshal(struct {
			T     string   `json:"t"`
			Over  Path     `json:"over,omitempty"`
			Count *Operand `json:"count,omitempty"`
			As    string   `json:"as"`
			Index string   `json:"index,omitempty"`
			Key   Path     `json:"key"`
			KeyAt []int    `json:"keyat,omitempty"`
			Tree  *Tree    `json:"tree"`
			At    string   `json:"at,omitempty"`
		}{d.T, d.Over, d.Count, d.As, d.Index, d.Key, d.KeyAt, d.Tree, d.At})
	}
	if d.T != TCall {
		return json.Marshal(dynJSON(d))
	}
	args := d.Bind
	if args == nil {
		args = map[string]Operand{}
	}
	return json.Marshal(struct {
		T         string             `json:"t"`
		Component string             `json:"component"`
		Args      map[string]Operand `json:"args"`
		Children  *Tree              `json:"children"`
		Key       *Operand           `json:"key,omitempty"`
		Fwd       []FwdAttr          `json:"fwd,omitempty"`
		FwdTag    string             `json:"fwdtag,omitempty"`
		AsChild   any                `json:"aschild,omitempty"`
	}{d.T, d.Component, args, d.Children, d.CallKey, d.Fwd, d.Tag, d.AsChild.marshal()})
}

// decodeCall reads a call's members, m, into d.
func (d *Dyn) decodeCall(m map[string]json.RawMessage, at string) error {
	if err := json.Unmarshal(m["component"], &d.Component); err != nil {
		return fmt.Errorf("%s.component: want a string: %v", at, err)
	}
	if !isComponentName(d.Component) {
		return fmt.Errorf("%s.component: %q isn't a component's name", at, d.Component)
	}
	var args map[string]json.RawMessage
	if err := json.Unmarshal(m["args"], &args); err != nil || args == nil {
		return fmt.Errorf("%s.args: want an object of the params' values", at)
	}
	d.Bind = make(map[string]Operand, len(args))
	for name, raw := range args {
		if !isIdent(name) {
			return fmt.Errorf("%s.args: %q isn't a param's name", at, name)
		}
		o, err := decodeOperand(raw, at+".args."+name)
		if err != nil {
			return err
		}
		if o.If != nil {
			return fmt.Errorf("%s.args.%s: a call's argument is a path, a literal or an expression", at, name)
		}
		d.Bind[name] = o
	}
	if k, ok := m["key"]; ok && !isNull(k) {
		o, err := decodeOperand(k, at+".key")
		if err != nil {
			return err
		}
		if o.X != nil || o.If != nil {
			return fmt.Errorf("%s.key: a call's key is a path or a literal", at)
		}
		d.CallKey = &o
	}
	liveSites.Lock()
	liveSites.n++
	d.site = "host-live:" + d.Component + "#" + strconv.Itoa(liveSites.n)
	liveSites.Unlock()
	if c, ok := m["children"]; ok && !isNull(c) {
		t, err := decodeTree(c, at+".children")
		if err != nil {
			return err
		}
		d.Children = t
	}
	return d.decodeCallFwd(m, at)
}

// checkChildren checks a children node where it stands: in text, in a
// template's tree that declares children.
func (d *Dyn) checkChildren(at string, tk *tokenizer, sc *scope) error {
	if d.hc.kind != stText {
		return fmt.Errorf("%s: a template's children render in text, not %s", at, tk.where())
	}
	if sc != nil && sc.fields != nil && sc.tpl == nil && !sc.children {
		return fmt.Errorf("%s: children render in a template's tree, and this is a component's", at)
	}
	if sc != nil && sc.tpl != nil && !sc.tpl.Children {
		return fmt.Errorf("%s: %s renders its children, and declares none (\"children\": false)", at, sc.tpl.Name)
	}
	return nil
}

func decodeTemplate(raw json.RawMessage, at string) (*Template, error) {
	var t struct {
		Name     string          `json:"name"`
		Params   []Param         `json:"params"`
		Children bool            `json:"children"`
		HTMLM    []string        `json:"html_methods"`
		IR       json.RawMessage `json:"ir"`
	}
	if err := strict(raw, &t); err != nil {
		return nil, fmt.Errorf("%s: %v", at, err)
	}
	if t.Name != "" {
		at += " (" + t.Name + ")"
	}
	if len(t.IR) == 0 || isNull(t.IR) {
		return nil, fmt.Errorf("%s: missing \"ir\"", at)
	}
	tr, err := decodeTree(t.IR, at+".ir")
	if err != nil {
		return nil, err
	}
	return &Template{Name: t.Name, Params: t.Params, Children: t.Children, HTMLMethods: t.HTMLM, IR: tr}, nil
}

// isComponentName reports whether s names a template: names joined by
// dots, components.Card.
func isComponentName(s string) bool {
	for _, p := range strings.Split(s, ".") {
		if !isIdent(p) {
			return false
		}
	}
	return true
}

// checkTemplates checks the manifest's templates and analyzes their
// trees, returning them by name.
func (m *Manifest) checkTemplates() (map[string]*Template, error) {
	tpls := map[string]*Template{}
	for i, t := range m.Templates {
		at := fmt.Sprintf("templates[%d]", i)
		if t == nil {
			return nil, fmt.Errorf("%s: null", at)
		}
		if !isComponentName(t.Name) {
			return nil, fmt.Errorf("%s: name %q isn't a component's: names joined by dots, components.Card", at, t.Name)
		}
		at += " (" + t.Name + ")"
		if tpls[t.Name] != nil {
			return nil, fmt.Errorf("%s: a second template named %s", at, t.Name)
		}
		if t.IR == nil {
			return nil, fmt.Errorf("%s: missing \"ir\"", at)
		}
		t.params = map[string]ParamKind{}
		for j, p := range t.Params {
			pat := fmt.Sprintf("%s.params[%d]", at, j)
			switch {
			case !isIdent(p.Name) || p.Name == "children":
				return nil, fmt.Errorf("%s: %q isn't a param's name", pat, p.Name)
			case t.params[p.Name] != "":
				return nil, fmt.Errorf("%s: %s twice", pat, p.Name)
			}
			switch p.Kind {
			case ParamAny, ParamObject, ParamList, ParamSignal, ParamAttrs, ParamSlot, ParamHTML:
			default:
				return nil, fmt.Errorf("%s (%s): kind %q, not any, object, list or signal", pat, p.Name, p.Kind)
			}
			t.params[p.Name] = p.Kind
		}
		tpls[t.Name] = t
	}
	for i, t := range m.Templates {
		at := fmt.Sprintf("templates[%d] (%s)", i, t.Name)
		fields := make(map[string]StateField, len(t.params))
		for n, k := range t.params {
			fields[n] = StateField{Kind: KindAny}
			if k == ParamSignal {
				fields[n] = StateField{Kind: KindSignal}
			}
			if k == ParamHTML {
				fields[n] = StateField{Kind: KindHTML}
			}
		}
		if err := t.IR.compile(at+".ir", &scope{fields: fields, tpls: tpls, live: m.live, tpl: t, htmlMethods: nameSet(t.HTMLMethods), cvars: m.vars, uses: t.collectUses()}); err != nil {
			return nil, err
		}
		placeIslands(t.IR, t.Name)
	}
	for _, t := range m.Templates {
		t.events = templateEvents(t, map[*Template]bool{})
	}
	return tpls, nil
}

// templateEvents is the events t's tree sends, and the templates it calls
// send, sorted.
func templateEvents(t *Template, seen map[*Template]bool) []string {
	if seen[t] {
		return nil
	}
	seen[t] = true
	set := map[string]bool{}
	walk(t.IR, func(d *Dyn) {
		switch d.T {
		case TSend, TSubmit:
			set[d.Event] = true
		case TJS:
			for _, e := range pushEvents(d.Ops) {
				set[e] = true
			}
		case TCall:
			if d.tpl != nil {
				for _, e := range templateEvents(d.tpl, seen) {
					set[e] = true
				}
			}
		case TKit:
			for _, e := range d.Kit.kitEvents() {
				set[e] = true
			}
		case TIsland:
			for _, e := range d.Island.Events {
				set[e] = true
			}
		}
	})
	out := make([]string, 0, len(set))
	for e := range set {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// walk calls fn for every dynamic of t, the trees inside them included.
func walk(t *Tree, fn func(*Dyn)) {
	if t == nil {
		return
	}
	for i := range t.D {
		d := &t.D[i]
		fn(d)
		for _, sub := range d.subTrees() {
			walk(sub, fn)
		}
		if d.T == TKit {
			for _, sub := range d.Kit.kitTrees() {
				walk(sub, fn)
			}
		}
	}
}

// checkCall checks a call where it stands against the template it names,
// resolving it: the args are its params exactly, each a path the scope
// has, an expression of them or a literal of the param's kind; content only for a template with
// children; and, in a live component's tree, the events the template
// sends among the component's.
func (d *Dyn) checkCall(at string, tk *tokenizer, sc *scope) error {
	if d.hc.kind != stText {
		return fmt.Errorf("%s: a call renders in text, not %s", at, tk.where())
	}
	names := make([]string, 0, len(d.Bind))
	for n := range d.Bind {
		names = append(names, n)
	}
	sort.Strings(names)
	sigs := d.signalParams(sc)
	for _, n := range names {
		o := d.Bind[n]
		switch {
		case sigs[n]:
			if err := checkSignalArg(o, at+".args."+n, sc); err != nil {
				return err
			}
		case o.X != nil:
			if err := checkServerExpr(o.X, at+".args."+n, sc); err != nil {
				return err
			}
		case !o.IsLit:
			if err := sc.check(o.P, at+".args."+n); err != nil {
				return err
			}
		}
		if o.X != nil {
			if err := checkSlotArgs(o.X, at+".args."+n, *tk, sc); err != nil {
				return err
			}
		}
	}
	if d.CallKey != nil && !d.CallKey.IsLit {
		if err := sc.check(d.CallKey.P, at+".key"); err != nil {
			return err
		}
	}
	if d.Children != nil {
		if err := armBalanced(d.Children, at+".children", *tk, sc); err != nil {
			return err
		}
	}
	if err := d.checkCallFwd(at, sc); err != nil {
		return err
	}
	if sc != nil && sc.uses != nil {
		sc.uses.calls[d.Component] = true
	}
	if sc == nil || sc.tpls == nil {
		return nil // no manifest: Render reports the call
	}
	if c := sc.live[d.Component]; c != nil {
		return d.checkLiveCall(at, c, names, sc)
	}
	t := sc.tpls[d.Component]
	if t == nil {
		return fmt.Errorf("%s: template %q isn't one the manifest declares (templates)", at, d.Component)
	}
	for _, name := range names {
		o := d.Bind[name]
		kind, ok := t.params[name]
		if !ok {
			return fmt.Errorf("%s.args: %s has no param %q", at, t.Name, name)
		}
		if kind == ParamSignal {
			continue
		}
		if kind == ParamHTML {
			if err := trustedHTML(o, fmt.Sprintf("%s.args.%s", at, name), sc); err != nil {
				return err
			}
			continue
		}
		if o.IsLit && o.Lit != nil && kind != ParamAny && !litOfKind(o.Lit, kind) {
			return fmt.Errorf("%s.args.%s: %s, and %s's %s is a %s param: a path or null", at, name, jsonType(o.Lit), t.Name, name, kind)
		}
	}
	for _, p := range t.Params {
		if _, ok := d.Bind[p.Name]; !ok {
			return fmt.Errorf("%s.args: missing %s's param %q", at, t.Name, p.Name)
		}
	}
	if d.Children != nil && !t.Children {
		return fmt.Errorf("%s.children: %s renders no children", at, t.Name)
	}
	d.tpl = t
	if sc.events != nil {
		for _, e := range t.events {
			if !sc.events[e] {
				return fmt.Errorf("%s: %s sends event %q, which the component doesn't declare (events)", at, t.Name, e)
			}
		}
	}
	return nil
}

// call renders a call: the template's tree against its args, in a
// renderer of its own, its children the caller's.
func (r *renderer) call(d *Dyn) (any, error) {
	if d.tpl == nil {
		return nil, &RenderError{"call " + d.Component, fmt.Errorf("the call isn't resolved: decode its tree in a manifest declaring the template")}
	}
	if r.depth >= MaxCallDepth {
		return nil, &RenderError{"call " + d.Component, fmt.Errorf("calls nest deeper than %d: %s renders itself, or templates render each other, without end at these values", MaxCallDepth, d.Component)}
	}
	args := make(map[string]any, len(d.Bind))
	var links map[string]*sigLink
	for name, o := range d.Bind {
		if d.tpl.params[name] == ParamSignal {
			if links == nil {
				links = map[string]*sigLink{}
			}
			links[name] = r.linkOf(o)
			continue
		}
		args[name] = r.operand(o)
	}
	ft, child, err := r.callFwd(d)
	if err != nil {
		return nil, err
	}
	for name, kind := range d.tpl.params {
		if kind == ParamAttrs {
			args[name], ft = ft, nil
		}
	}
	caller := &renderer{fwd: r.fwd, child: r.child, id: r.id, state: r.state, vars: slices.Clone(r.vars), depth: r.depth, slot: r.slot, page: r.page, sigs: r.sigs, links: r.links, ctx: r.ctx, events: r.events, cvars: r.cvars, got: r.got, fail: r.fail, of: r.of, def: r.def, host: r.host, bridge: r.bridge}
	inner := &renderer{fwd: ft, child: child, id: r.id, state: args, links: links, depth: r.depth + 1, slot: &slot{tree: d.Children, r: caller}, ctx: r.ctx, events: r.events, cvars: r.cvars, got: r.got, fail: r.fail, bridge: r.bridge}
	return inner.tree(d.tpl.IR)
}

var liveSites struct {
	sync.Mutex
	n int
}

// slot is a call's content: its tree, and the caller's renderer it
// renders in.
type slot struct {
	tree *Tree
	r    *renderer
	done *ui.Tree // content a parent rendered already (an embedded component's)
}

// children renders the content of the call being rendered, in its
// caller's scope.
func (r *renderer) children() (any, error) {
	if r.slot != nil && r.slot.done != nil {
		return &ui.TreeList{Items: []*ui.Tree{r.slot.done}}, nil
	}
	if r.slot == nil || r.slot.tree == nil {
		return &ui.TreeList{}, nil
	}
	t, err := r.slot.r.tree(r.slot.tree)
	if err != nil {
		return nil, err
	}
	return &ui.TreeList{Items: []*ui.Tree{t}}, nil
}

// signalParams are the params of the component d calls that are signals: a
// template's of kind signal, a live component's props of kind signal.
func (d *Dyn) signalParams(sc *scope) map[string]bool {
	if sc == nil {
		return nil
	}
	out := map[string]bool{}
	if c := sc.live[d.Component]; c != nil {
		for n, f := range c.State {
			if f.Prop && f.Kind == KindSignal {
				out[n] = true
			}
		}
		return out
	}
	if t := sc.tpls[d.Component]; t != nil {
		for n, k := range t.params {
			if k == ParamSignal {
				out[n] = true
			}
		}
	}
	return out
}

// litOfKind reports whether a literal is a list or an object the param's
// kind takes: a composite literal's JSON.
func litOfKind(v any, kind ParamKind) bool {
	switch v.(type) {
	case []any:
		return kind == ParamList
	case map[string]any:
		return kind == ParamObject
	}
	return false
}
