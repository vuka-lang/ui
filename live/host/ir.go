package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
)

// The template IR v0 (vuka-lang/vuka docs/design/host-engine.md, "Template
// IR v0"): what the vuka compiler emits for a component of a host build,
// and what the engine renders against the state a host returns. A Tree is
// statics around dynamics, len(S) == len(D)+1, exactly the shape of the
// engine's own render tree, so a rendered IR tree is a *ui.Tree like any
// other.

// Tree is a tree of the IR: S, its statics, and D, its dynamics.
type Tree struct {
	S []string `json:"s"`
	D []Dyn    `json:"d"`

	key     uint64 // the statics' fingerprint: the rendered tree's Key
	rootTag int    // the root tree's ui.RootTagNode offset; 0 when not one element
	armRoot int    // an await's fallback's root element offset (await.go)
}

// Dynamic node types (Dyn.T).
const (
	TValue  = "v"
	TCat    = "cat"
	TIf     = "if"
	TFor    = "for"
	TLet    = "let"
	TSend   = "send"
	TSubmit = "submit"
	// a template component's call, and the place a template renders its
	// caller's content (template.go)
	TCall     = "call"
	TChildren = "children"
	TCSlot    = "cslot"
	// TSlot is a layout's slot: where the page, or the next layout of a
	// route's chain, renders (layout.go).
	TSlot = "slot"
	// TAwait is a section showing deferred groups (await.go).
	TAwait = "await"
	// TPart is a part of a document: the host method its body shows, which
	// streams in after the page's first paint (part.go).
	TPart = "part"
	// a chain of JS commands, a binding of signals between tags, and an
	// attribute binding them (signal.go)
	TJS       = "js"
	TBind     = "bind"
	TBindAttr = "battr"
	// TUpload is an upload field's control: the file input the runtime
	// sends a chosen file from (upload.go).
	TUpload = "upload"
)

// Escape modes of a value node (Dyn.Esc).
const (
	EscText = "text"
	EscAttr = "attr"
)

// Dyn is a dynamic of a tree, one of the node types by T:
//
//	value   {"t":"v", "p":["user","name"], "esc":"text"}
//	concat  {"t":"cat", "parts":[<value-or-literal>…]}  ("merge":"tailwind": a class list, merge.go)
//	if      {"t":"if", "c":<cond>, "then":<tree>, "else":<tree-or-null>}
//	for     {"t":"for", "over":["items"], "as":"it", "key":["id"], "tree":<tree>}
//	send    {"t":"send", "event":"Add", "args":[<value-or-literal>…], "on":"click"}
//	submit  {"t":"submit", "event":"Save", "on":"submit"}
//	call    {"t":"call", "component":"components.Card", "args":{"title":<value-or-literal>}, "children":<tree-or-null>}
//	children {"t":"children"}
//	slot    {"t":"slot"}  (a layout's alone: Layout)
//	await   {"t":"await", "groups":["orders"], "then":<tree>, "fallback":<tree-or-null>, …}  (await.go)
//	js      {"t":"js", "on":"click", "ops":[["toggle_class",{…}], ["push",{"event":"Save"}]…]}
//	bind    {"t":"bind", "x":<expr>}
//	battr   {"t":"battr", "name":"hidden", "x":<expr>}
//	upload  {"t":"upload", "field":"avatar", "class":"photo"}  (class optional)
//
// Only the fields of its type are set. On is the DOM event a send or submit
// binds (default "click", "submit"), an addition to the v0 spec, which
// doesn't say which DOM event a binding listens to.
type Dyn struct {
	T     string    `json:"t"`
	P     Path      `json:"p,omitempty"`
	Esc   string    `json:"esc,omitempty"`
	At    string    `json:"at,omitempty"` // "file:line": the node's template position, named in render errors
	Parts []Operand `json:"parts,omitempty"`
	C     *Cond     `json:"c,omitempty"`
	Then  *Tree     `json:"then,omitempty"`
	Else  *Tree     `json:"else,omitempty"`
	Over  Path      `json:"over,omitempty"`
	Count *Operand  `json:"count,omitempty"` // a for over a whole number: its count (range over int)
	As    string    `json:"as,omitempty"`
	Index string    `json:"index,omitempty"` // a for's item position name
	Key   Path      `json:"key,omitempty"`
	KeyAt []int     `json:"keyat,omitempty"` // where a for's item key attribute goes: [static, byte]
	Tree  *Tree     `json:"tree,omitempty"`
	Event string    `json:"event,omitempty"`
	Args  []Operand `json:"args,omitempty"`
	On    string    `json:"on,omitempty"`
	// a call's: the template it renders, its args by param, and the
	// caller's content
	Component string             `json:"component,omitempty"`
	Bind      map[string]Operand `json:"-"`
	Children  *Tree              `json:"children,omitempty"`
	// a call of an embedded live component: its key, once checked the
	// component, and its place
	CallKey *Operand `json:"-"`
	live    *Component
	site    string
	// an await's (await.go): the groups or deferred fields it waits for,
	// what it shows meanwhile and on a failure, the error's name in that,
	// and its timings in milliseconds
	Method   string   `json:"method,omitempty"` // a part's host method
	Groups   []string `json:"groups,omitempty"`
	Fields   []string `json:"fields,omitempty"`
	Fallback *Tree    `json:"fallback,omitempty"`
	Error    *Tree    `json:"error,omitempty"`
	Let      string   `json:"let,omitempty"`
	Wait     *int64   `json:"wait,omitempty"`
	Delay    *int64   `json:"delay,omitempty"`
	MinShow  *int64   `json:"minShow,omitempty"`
	// a js node's commands (signal.go); a bind's, battr's, expr's or
	// attr's expression, and a battr's or attr's name (signal.go,
	// expr.go); an attr's omit (name?={v}), a style's style and props, a
	// cat's classes (expr.go)
	Ops     []Op        `json:"-"`
	X       *Expr       `json:"-"`
	Name    string      `json:"-"`
	Omit    bool        `json:"-"`
	Style   *Expr       `json:"-"`
	Props   []StyleProp `json:"-"`
	Rebind  bool        `json:"-"` // a let's set: x = expr, not x := expr
	Classes bool        `json:"-"`
	Merge   string      `json:"-"` // a cat's merge: MergeTailwind (merge.go)
	// an upload's: the upload field it is the control of, and the classes
	// its box adds
	Field string `json:"field,omitempty"`
	Class string `json:"class,omitempty"`
	// a lazy region's (show.go): shown again each time, waits to be seen,
	// leaves showing to the element around it
	Toggles map[string]*Expr `json:"-"` // a bclass's toggles
	Names   []string         `json:"-"` // a scope's states
	Each    bool             `json:"-"`
	Seen    bool             `json:"-"`
	Bare    bool             `json:"-"`
	// an island's members but its content, Children (island.go)
	Island *Island `json:"-"`

	// a call's passed-on attributes and child, a fwdel's element
	// (fwd.go)
	Fwd     []FwdAttr `json:"-"`
	AsChild *FwdChild `json:"-"`
	Tag     string    `json:"-"`
	Mode    string    `json:"mode,omitempty"` // a spread's: "attrs" or "all" (fwd.go)
	Void    bool      `json:"-"`
	All     bool      `json:"-"`
	FAttrs  []FwdAttr `json:"-"`
	Kids    *Tree     `json:"-"`
	Init    *Tree     `json:"-"` // a lazy region's attributes (show.go)

	// Kit is a kit node's content (kit.go)
	Kit *KitNode `json:"-"`

	bind *bindSpec // a bindvalue's field and pace (bind.go)

	hc     htmlCtx   // where in the markup it renders
	tpl    *Template // a call's template, once checked against a manifest's
	skey   Path      // a stream node's: its rows' key, the manifest's (streams.go)
	raw    bool      // a v node reading a state field of kind html between tags: written as markup (expr.go)
	groups []string  // an await's groups, once checked against its component

	// Deps are the top segments of the state paths the node reads, its
	// children's included and the names a loop inside it binds left out
	// ("deps"); nil: it reads more than state, or the compiler didn't say,
	// and it renders every time. BDeps are a loop's body's alone: the
	// fields a kept item's frame depends on besides the item (track.go).
	Deps  []string `json:"-"`
	BDeps []string `json:"-"`

	guard *guardSite // the node kept across renders by its versions (track.go)
	keyed *keyedItem // a keyed loop's item markup with its key written on its element (track.go)
}

// Path is a path into the component's state, or into a loop's item when
// its first segment is the loop's as name. A segment indexing a list is
// its index in decimal.
type Path []string

// Operand is a value-or-literal: {"p":[…]}, a path, or {"lit":<json>}; or
// an expression's operation, {"op":…, "args":[…]} (X). In a cat, If is a
// part's condition, {"lit":"on", "if":<expr>} (expr.go). An event's
// argument may instead be an element read, {"el":…} (bind.go).
type Operand struct {
	P   Path
	Lit any // the literal, decoded (numbers as float64)
	// IsLit is set for {"lit":…}, whose value may be null.
	IsLit bool
	X     *Expr
	If    *Expr
	El    *ElRead
}

func (o Operand) MarshalJSON() ([]byte, error) {
	if o.If != nil {
		c := o
		c.If = nil
		b, err := c.MarshalJSON()
		if err != nil {
			return nil, err
		}
		x, err := json.Marshal(o.If)
		if err != nil {
			return nil, err
		}
		return append(append(append(b[:len(b)-1], `,"if":`...), x...), '}'), nil
	}
	if o.X != nil {
		return json.Marshal(o.X)
	}
	if o.El != nil {
		return json.Marshal(struct {
			El *ElRead `json:"el"`
		}{o.El})
	}
	if o.IsLit {
		lit, err := json.Marshal(o.Lit)
		if err != nil {
			return nil, err
		}
		return append(append([]byte(`{"lit":`), lit...), '}'), nil
	}
	return json.Marshal(struct {
		P Path `json:"p"`
	}{o.P})
}

// Cond is a condition: a path, true when its value is (JSON truthiness:
// false, null, 0, "", [] and {} are false), or a comparison, Op "eq" or
// "ne" of L and R. It decodes from a path, ["done"] or {"p":["done"]}, or
// {"op":…, "l":…, "r":…}; or, X, an expression's operation, {"op":…,
// "args":[…]}, true as a path is (expr.go).
type Cond struct {
	P    Path
	Op   string
	L, R Operand
	X    *Expr
}

func (c Cond) MarshalJSON() ([]byte, error) {
	if c.X != nil {
		return json.Marshal(c.X)
	}
	if c.Op == "" {
		return json.Marshal(c.P)
	}
	return json.Marshal(struct {
		Op string  `json:"op"`
		L  Operand `json:"l"`
		R  Operand `json:"r"`
	}{c.Op, c.L, c.R})
}

// DecodeTree decodes a tree of the IR strictly: an unknown node type, a
// field its type doesn't have, a missing one, statics that don't fit the
// dynamics, or markup a dynamic can't render in is an error naming the
// node ("ir.d[2].then.d[0] (send)").
func DecodeTree(data []byte) (*Tree, error) {
	t, err := decodeTree(data, "ir")
	if err != nil {
		return nil, err
	}
	if err := t.compile("ir", nil); err != nil {
		return nil, err
	}
	return t, nil
}

// UnmarshalJSON is DecodeTree's decoding, without the analysis Compile
// does: Manifest decoding does both.
func (t *Tree) UnmarshalJSON(data []byte) error {
	d, err := decodeTree(data, "tree")
	if err != nil {
		return err
	}
	*t = *d
	return nil
}

// fields reads a JSON object's members, failing on duplicates and on
// members outside allowed.
func fields(data []byte, at string, allowed ...string) (map[string]json.RawMessage, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return nil, fmt.Errorf("%s: want an object, have %s", at, short(data))
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s: %v", at, err)
	}
	for k := range m {
		if !slices.Contains(allowed, k) {
			return nil, fmt.Errorf("%s: unknown field %q (it takes %s)", at, k, strings.Join(allowed, ", "))
		}
	}
	return m, nil
}

func short(data []byte) string {
	if len(data) > 40 {
		return string(data[:40]) + "…"
	}
	if len(data) == 0 {
		return "nothing"
	}
	return string(data)
}

func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

func decodeTree(data []byte, at string) (*Tree, error) {
	m, err := fields(data, at, "s", "d")
	if err != nil {
		return nil, err
	}
	t := &Tree{}
	rs, ok := m["s"]
	if !ok || isNull(rs) {
		return nil, fmt.Errorf("%s: a tree has statics (s)", at)
	}
	if err := json.Unmarshal(rs, &t.S); err != nil {
		return nil, fmt.Errorf("%s.s: want a list of strings: %v", at, err)
	}
	var ds []json.RawMessage
	if rd, ok := m["d"]; ok && !isNull(rd) {
		if err := json.Unmarshal(rd, &ds); err != nil {
			return nil, fmt.Errorf("%s.d: want a list of dynamics: %v", at, err)
		}
	}
	if len(t.S) != len(ds)+1 {
		return nil, fmt.Errorf("%s: %d statics around %d dynamics: a tree has one static more than it has dynamics", at, len(t.S), len(ds))
	}
	t.D = make([]Dyn, len(ds))
	for i, raw := range ds {
		if err := decodeDyn(raw, fmt.Sprintf("%s.d[%d]", at, i), &t.D[i]); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// nodeFields are each node type's fields, the required first.
var nodeFields = map[string]struct{ required, optional []string }{
	TValue:    {[]string{"t", "p", "esc"}, []string{"at"}},
	TCat:      {[]string{"t", "parts"}, []string{"at"}},
	TIf:       {[]string{"t", "c", "then"}, []string{"else"}},
	TFor:      {[]string{"t", "as", "tree"}, []string{"over", "count", "key", "at", "index", "keyat"}},
	TSend:     {[]string{"t", "event"}, []string{"args", "on"}},
	TSubmit:   {[]string{"t", "event"}, []string{"on"}},
	TSlot:     {[]string{"t"}, nil},
	TJS:       {[]string{"t", "on", "ops"}, nil},
	TBind:     {[]string{"t", "x"}, nil},
	TBindAttr: {[]string{"t", "name", "x"}, nil},
	TUpload:   {[]string{"t", "field"}, []string{"class"}},
	// bind.go
	TBindValue: {[]string{"t", "field"}, []string{"pace"}},
}

func decodeDyn(raw json.RawMessage, at string, d *Dyn) error {
	var head struct {
		T *string `json:"t"`
	}
	if bytes.TrimSpace(raw)[0] != '{' || json.Unmarshal(raw, &head) != nil || head.T == nil {
		return fmt.Errorf("%s: a dynamic is an object with a node type (t), not %s", at, short(raw))
	}
	spec, ok := nodeFields[*head.T]
	if !ok {
		return fmt.Errorf("%s: unknown node type %q (v0 has v, expr, let, cat, if, for, send, submit, attr, style, js, bind, battr, call, children, upload, stream, rows, island, bindvalue, kit, await, and slot in a layout)", at, *head.T)
	}
	at = at + " (" + *head.T + ")"
	m, err := fields(raw, at, slices.Concat(spec.required, spec.optional, []string{"deps", "bdeps"})...)
	if err != nil {
		return err
	}
	if v, ok := m["deps"]; ok && !isNull(v) {
		if d.Deps, err = decodeDeps(v, at+".deps"); err != nil {
			return err
		}
	}
	if v, ok := m["bdeps"]; ok && !isNull(v) {
		if d.BDeps, err = decodeDeps(v, at+".bdeps"); err != nil {
			return err
		}
	}
	for _, f := range spec.required {
		if v, ok := m[f]; !ok || isNull(v) && f != "else" {
			return fmt.Errorf("%s: missing %q", at, f)
		}
	}
	d.T = *head.T
	str := func(name string, dst *string) error {
		if err := json.Unmarshal(m[name], dst); err != nil {
			return fmt.Errorf("%s.%s: want a string: %v", at, name, err)
		}
		return nil
	}
	optAt := func() error {
		if a, ok := m["at"]; ok && !isNull(a) {
			return str("at", &d.At)
		}
		return nil
	}
	switch d.T {
	case TValue:
		if d.P, err = decodePath(m["p"], at+".p"); err != nil {
			return err
		}
		if err := str("esc", &d.Esc); err != nil {
			return err
		}
		if d.Esc != EscText && d.Esc != EscAttr && d.Esc != EscHTML {
			return fmt.Errorf("%s.esc: %q, not text, attr or html", at, d.Esc)
		}
		if err := optAt(); err != nil {
			return err
		}
	case TCat:
		if d.Parts, err = decodeOperands(m["parts"], at+".parts"); err != nil {
			return err
		}
		if c, ok := m["classes"]; ok {
			if err := json.Unmarshal(c, &d.Classes); err != nil {
				return fmt.Errorf("%s.classes: want a bool", at)
			}
		}
		if err := d.decodeMerge(m, at); err != nil {
			return err
		}
		for i, o := range d.Parts {
			if o.If != nil && !d.Classes {
				return fmt.Errorf("%s.parts[%d]: a part with a condition (if) is a class list's: the cat has classes", at, i)
			}
		}
		if err := optAt(); err != nil {
			return err
		}
	case TIf:
		c, err := decodeCond(m["c"], at+".c")
		if err != nil {
			return err
		}
		d.C = c
		if d.Then, err = decodeTree(m["then"], at+".then"); err != nil {
			return err
		}
		if e, ok := m["else"]; ok && !isNull(e) {
			if d.Else, err = decodeTree(e, at+".else"); err != nil {
				return err
			}
		}
	case TFor:
		_, hasOver := m["over"]
		_, hasCount := m["count"]
		switch {
		case hasOver == hasCount:
			return fmt.Errorf("%s: a loop is over a list or a count, one of them", at)
		case hasCount:
			o, err := decodeOperand(m["count"], at+".count")
			if err != nil {
				return err
			}
			if o.If != nil {
				return fmt.Errorf("%s.count: a loop's count is a path, a literal or an expression", at)
			}
			d.Count = &o
		default:
			if d.Over, err = decodePath(m["over"], at+".over"); err != nil {
				return err
			}
		}
		if err := str("as", &d.As); err != nil {
			return err
		}
		if !isIdent(d.As) {
			return fmt.Errorf("%s.as: %q isn't a name", at, d.As)
		}
		if d.As == CtxName {
			return fmt.Errorf("%s.as: ctx is the engine's template built-in (ctx.user, ctx.can(\"perm\")), so no loop's item takes its name: name the item otherwise", at)
		}
		if _, ok := m["index"]; ok {
			if err := str("index", &d.Index); err != nil {
				return err
			}
			if !isIdent(d.Index) || d.Index == CtxName || d.Index == d.As {
				return fmt.Errorf("%s.index: %q isn't a name another than the item's, and ctx", at, d.Index)
			}
		}
		if k, ok := m["key"]; ok && !isNull(k) {
			if d.Key, err = decodeItemKey(k, at+".key"); err != nil {
				return err
			}
		}
		if k, ok := m["keyat"]; ok && !isNull(k) {
			if d.Key == nil {
				return fmt.Errorf("%s.keyat: an item key attribute goes where it is written, and this loop has no key", at)
			}
			if err := json.Unmarshal(k, &d.KeyAt); err != nil || len(d.KeyAt) != 2 {
				return fmt.Errorf("%s.keyat: want [static, byte]", at)
			}
		}
		if d.Tree, err = decodeTree(m["tree"], at+".tree"); err != nil {
			return err
		}
		if d.KeyAt != nil && (d.KeyAt[0] < 0 || d.KeyAt[0] >= len(d.Tree.S) || d.KeyAt[1] < 0 || d.KeyAt[1] > len(d.Tree.S[d.KeyAt[0]])) {
			return fmt.Errorf("%s.keyat: %v is no place in the item's statics", at, d.KeyAt)
		}
		if err := optAt(); err != nil {
			return err
		}
	case TSend, TSubmit:
		if err := str("event", &d.Event); err != nil {
			return err
		}
		if !isIdent(d.Event) {
			return fmt.Errorf("%s.event: %q isn't an event's name", at, d.Event)
		}
		if a, ok := m["args"]; ok && !isNull(a) {
			if d.Args, err = decodeArgs(a, at+".args"); err != nil {
				return err
			}
		}
		if _, ok := m["on"]; ok {
			if err := str("on", &d.On); err != nil {
				return err
			}
			if !isDOMEvent(d.On) {
				return fmt.Errorf("%s.on: %q isn't a DOM event's name", at, d.On)
			}
		}
	case TCall:
		return d.decodeCall(m, at)
	case TCSlot:
		return d.decodeCSlot(m, at)
	case TAct:
		var err error
		if d.P, err = decodePath(m["p"], at+".p"); err != nil {
			return err
		}
		if err := str("on", &d.On); err != nil {
			return err
		}
		if !isDOMEvent(d.On) {
			return fmt.Errorf("%s.on: %q isn't a DOM event's name", at, d.On)
		}
	case TAwait:
		return d.decodeAwait(m, at)
	case TPart:
		return d.decodePart(m, at)
	case TExpr, TAttr, TStyle, TLet:
		return d.decodeExprNode(m, at)
	case TJS, TBind, TBindAttr:
		return d.decodeChain(m, at)
	case TUpload:
		if err := str("field", &d.Field); err != nil {
			return err
		}
		if !isIdent(d.Field) {
			return fmt.Errorf("%s.field: %q isn't a state field's name", at, d.Field)
		}
		if _, ok := m["class"]; ok {
			if err := str("class", &d.Class); err != nil {
				return err
			}
		}
	case TIcon:
		if err := str("name", &d.Name); err != nil {
			return err
		}
		if !isIdent(strings.ReplaceAll(d.Name, "-", "_")) {
			return fmt.Errorf("%s.name: %q isn't an icon's name", at, d.Name)
		}
		if _, ok := m["class"]; ok {
			if err := str("class", &d.Class); err != nil {
				return err
			}
		}
	case TStream, TRows:
		return d.decodeStream(m, at)
	case TIsland:
		return d.decodeIsland(m, at)
	case TBindValue:
		return d.decodeBindValue(m, at)
	case TKit:
		return d.decodeKit(m, at)
	case TShow, TTemporary, TLazy, TBindClass, TScope:
		return d.decodeShow(m, at)
	case TFwdEl:
		return d.decodeFwdEl(m, at)
	case TSpread:
		return d.decodeSpread(m, at)
	}
	return nil
}

// decodeDeps reads a node's deps: a list of state field names, empty for a
// node that reads none, never nil.
func decodeDeps(raw json.RawMessage, at string) ([]string, error) {
	out := []string{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%s: want a list of state fields' names: %v", at, err)
	}
	for _, f := range out {
		if !isIdent(f) {
			return nil, fmt.Errorf("%s: %q isn't a state field's name", at, f)
		}
	}
	return out, nil
}

func decodePath(raw json.RawMessage, at string) (Path, error) {
	var p Path
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("%s: a path is a list of strings: %v", at, err)
	}
	if len(p) == 0 {
		return nil, fmt.Errorf("%s: an empty path", at)
	}
	for _, s := range p {
		if s == "" {
			return nil, fmt.Errorf("%s: a path's segment is empty", at)
		}
	}
	return p, nil
}

// decodeItemKey is a for's key: a path relative to the item, or [] —
// present and empty — for the item itself (key={it}, a list of scalars).
func decodeItemKey(raw json.RawMessage, at string) (Path, error) {
	var p Path
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("%s: a path is a list of strings: %v", at, err)
	}
	if len(p) == 0 {
		return Path{}, nil
	}
	return decodePath(raw, at)
}

func decodeOperands(raw json.RawMessage, at string) ([]Operand, error) {
	var rs []json.RawMessage
	if err := json.Unmarshal(raw, &rs); err != nil {
		return nil, fmt.Errorf("%s: want a list: %v", at, err)
	}
	out := make([]Operand, len(rs))
	for i, r := range rs {
		o, err := decodeOperand(r, fmt.Sprintf("%s[%d]", at, i))
		if err != nil {
			return nil, err
		}
		out[i] = o
	}
	return out, nil
}

func decodeOperand(raw json.RawMessage, at string) (Operand, error) {
	m, err := fields(raw, at, "p", "lit", "op", "args", "if", "url", "query", "path", "call", "then", "self", "on", "sig", "slot")
	if err != nil {
		return Operand{}, fmt.Errorf("%s (a value-or-literal, {\"p\":[…]} or {\"lit\":…}, or an operation {\"op\",\"args\"})", err)
	}
	if _, ok := m["sig"]; ok && m["op"] == nil {
		// a signal handed on: a component's or an island's prop (signalprop.go)
		x, err := decodeExpr(raw, at)
		return Operand{X: x}, err
	}
	if c, ok := m["if"]; ok {
		cond, err := decodeExpr(c, at+".if")
		if err != nil {
			return Operand{}, err
		}
		delete(m, "if")
		rest, _ := json.Marshal(m)
		o, err := decodeOperand(rest, at)
		o.If = cond
		return o, err
	}
	if _, ok := m["op"]; ok {
		x, err := decodeExpr(raw, at)
		return Operand{X: x}, err
	}
	if _, ok := m["call"]; ok {
		x, err := decodeExpr(raw, at)
		return Operand{X: x}, err
	}
	if _, ok := m["slot"]; ok {
		x, err := decodeExpr(raw, at)
		return Operand{X: x}, err
	}
	if _, ok := m["url"]; ok {
		x, err := decodeExpr(raw, at)
		return Operand{X: x}, err
	}
	if _, ok := m["args"]; ok {
		return Operand{}, fmt.Errorf("%s: args without op", at)
	}
	p, hasP := m["p"]
	lit, hasLit := m["lit"]
	switch {
	case hasP && hasLit, !hasP && !hasLit:
		return Operand{}, fmt.Errorf("%s: a value-or-literal has p or lit, one of them", at)
	case hasP:
		path, err := decodePath(p, at+".p")
		return Operand{P: path}, err
	}
	var v any
	if err := json.Unmarshal(lit, &v); err != nil {
		return Operand{}, fmt.Errorf("%s.lit: %v", at, err)
	}
	return Operand{Lit: v, IsLit: true}, nil
}

func decodeCond(raw json.RawMessage, at string) (*Cond, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '[' {
		p, err := decodePath(raw, at)
		return &Cond{P: p}, err
	}
	m, err := fields(raw, at, "p", "op", "l", "r", "args", "call", "then", "self", "on")
	if err != nil {
		return nil, fmt.Errorf("%s (a cond is a path, {\"op\",\"l\",\"r\"} or an operation {\"op\",\"args\"})", err)
	}
	if _, ok := m["call"]; ok {
		x, err := decodeExpr(raw, at)
		if err != nil {
			return nil, err
		}
		return &Cond{X: x}, nil
	}
	if _, ok := m["args"]; ok {
		x, err := decodeExpr(raw, at)
		if err != nil {
			return nil, err
		}
		if x.Op == "" {
			return nil, fmt.Errorf("%s: args without op", at)
		}
		return &Cond{X: x}, nil
	}
	if p, ok := m["p"]; ok {
		if len(m) != 1 {
			return nil, fmt.Errorf("%s: a path cond has p alone", at)
		}
		path, err := decodePath(p, at+".p")
		return &Cond{P: path}, err
	}
	c := &Cond{}
	for _, f := range []string{"op", "l", "r"} {
		if _, ok := m[f]; !ok {
			return nil, fmt.Errorf("%s: missing %q", at, f)
		}
	}
	if err := json.Unmarshal(m["op"], &c.Op); err != nil || c.Op != "eq" && c.Op != "ne" {
		return nil, fmt.Errorf("%s.op: %s, not \"eq\" or \"ne\"", at, short(m["op"]))
	}
	if c.L, err = decodeOperand(m["l"], at+".l"); err != nil {
		return nil, err
	}
	if c.R, err = decodeOperand(m["r"], at+".r"); err != nil {
		return nil, err
	}
	return c, nil
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '_', 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		case i > 0 && '0' <= c && c <= '9':
		default:
			return false
		}
	}
	return true
}

// isDOMEvent reports whether s may name a DOM event in a data-vk-on-
// attribute: lower-case letters, digits, - and _, starting with a letter.
func isDOMEvent(s string) bool {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// scope is what a tree's paths may start with: state fields (nil: any),
// or a template's params, and the as names of the loops around it; the
// manifest's templates its calls name, and the template whose tree it is
// (nil: a component's).
type scope struct {
	parts  map[string]string // the component's parts: group name → host method (part.go)
	fields map[string]StateField
	events map[string]bool
	loops  []string
	tpls   map[string]*Template
	live   map[string]*Component // the manifest's embedded components (embedded.go)
	tpl    *Template
	// children: the component's tree may hold a children node (embedded.go)
	children bool
	// htmlMethods: the methods of the component whose result is trusted markup
	htmlMethods map[string]bool

	// a layout's tree (layout.go): slots counts its slots, reads collects
	// the state fields it reads, and inArm is set inside an if or a for
	slots *int
	reads map[string]bool
	inArm bool

	// a component's deferred fields, by the group each loads in, and its
	// groups (await.go); nil outside a component's tree
	deferred map[string]string
	groups   map[string]bool
	noVars   bool // an error page's tree (errorpage.go): no engine variables
	// the streams whose containers the component's tree renders
	// (streams.go), shared by the scopes nested in it
	streams map[string]bool
	cvars   map[string]*ContextVar // the template variables a path may read (context.go); nil: none
	// the variables the tree reads and the templates it calls (cache.go),
	// shared by the scopes nested in it; nil: not collected
	uses *treeUses
}

func (sc *scope) check(p Path, at string) error {
	if p[0] == PageRoot {
		if sc != nil && sc.uses != nil {
			sc.uses.page = true
		}
		return checkPagePath(p, at, sc) // the page's title and crumbs (page.go)
	}
	if sc.readsShared(p) {
		return sc.checkShared(p, at)
	}
	if v := sc.contextRead(p); v != nil {
		if v.Name == SharedName {
			return fmt.Errorf("%s: path %s: the shared data is read as ctx.shared, not by its own name: ctx.%s", at, strings.Join(p, "."), strings.Join(p, "."))
		}
		return v.checkRead(p, at)
	}
	if sc != nil && sc.reads != nil && !slices.Contains(sc.loops, p[0]) {
		sc.reads[p[0]] = true
	}
	if sc == nil || sc.fields == nil || slices.Contains(sc.loops, p[0]) {
		return nil
	}
	if f, ok := sc.fields[p[0]]; ok && f.Kind == KindSignal {
		return fmt.Errorf("%s: path %s: %s is a signal, which the browser keeps: read it with a bind or battr node, write it with a js node's state ops", at, strings.Join(p, "."), p[0])
	}
	if f, ok := sc.fields[p[0]]; ok && f.Kind == KindStream {
		return fmt.Errorf("%s: path %s: %s is a stream, whose rows are the engine's: its container renders them (a rows node), and nothing else reads it", at, strings.Join(p, "."), p[0])
	}
	if _, ok := sc.fields[p[0]]; !ok {
		if sc.noVars {
			return fmt.Errorf("%s: path %s: an error page reads status, statusText and message, not %q", at, strings.Join(p, "."), p[0])
		}
		if sc.tpl != nil {
			return fmt.Errorf("%s: path %s: template %s has no param %q, and no template variable is named so%s", at, strings.Join(p, "."), sc.tpl.Name, p[0], didYouMean(p[0], append(keys(sc.fields), keys(sc.cvars)...)))
		}
		return fmt.Errorf("%s: path %s: the component's state declares no field %q, and no template variable is named so%s", at, strings.Join(p, "."), p[0], didYouMean(p[0], append(keys(sc.fields), keys(sc.cvars)...)))
	}
	return nil
}

// compile checks the tree, as its component's (sc: nil checks no paths),
// works out where each dynamic renders in the markup, and fingerprints
// the statics. at names it in errors.
func (t *Tree) compile(at string, sc *scope) error {
	var tk tokenizer
	if err := t.analyze(at, &tk, sc); err != nil {
		return err
	}
	if tk.st != stText || tk.depth != 0 {
		return fmt.Errorf("%s: the markup ends inside %s", at, tk.where())
	}
	t.rootTag = rootTag(t)
	return nil
}

// analyze runs the tokenizer over t's statics, from where tk is, noting
// each dynamic's place and checking it renders there.
func (t *Tree) analyze(at string, tk *tokenizer, sc *scope) error {
	h := fnv.New64a()
	h.Write([]byte("vuka host ir\x00"))
	for i, s := range t.S {
		h.Write([]byte(strconv.Itoa(len(s))))
		h.Write([]byte{0})
		h.Write([]byte(s))
		if err := tk.feed(s); err != nil {
			return fmt.Errorf("%s.s[%d]: %v", at, i, err)
		}
		if i == len(t.D) {
			break
		}
		d := &t.D[i]
		dat := fmt.Sprintf("%s.d[%d] (%s)", at, i, d.T)
		hc, err := tk.at()
		if err != nil {
			return fmt.Errorf("%s: %v", dat, err)
		}
		d.hc = hc
		if err := d.check(dat, tk, sc); err != nil {
			return err
		}
		if d.T == TLet && !d.Rebind && sc != nil {
			in := *sc
			in.loops = append(slices.Clip(sc.loops), d.Name) // bound to the end of this tree
			sc = &in
		}
	}
	t.key = h.Sum64()
	return t.checkStreams(at)
}

func (d *Dyn) check(at string, tk *tokenizer, sc *scope) error {
	inTag, inValue := d.hc.kind == stInTag, d.hc.kind == stAttrValue
	switch d.T {
	case TValue, TCat:
		if !inValue && d.hc.kind != stText {
			return fmt.Errorf("%s: a value renders in text or in a quoted attribute value, not %s", at, tk.where())
		}
		if d.T == TValue {
			if err := sc.check(d.P, at); err != nil {
				return err
			}
			return d.checkHTMLValue(at, sc)
		}
		for i, o := range d.Parts {
			if err := checkOperand(o, fmt.Sprintf("%s.parts[%d]", at, i), sc); err != nil {
				return err
			}
		}
	case TSend, TSubmit:
		if !inTag {
			return fmt.Errorf("%s: an event binding renders between a start tag's attributes, not %s", at, tk.where())
		}
		if sc != nil && sc.slots != nil {
			return fmt.Errorf("%s: a layout binds no events: layouts are stateless (bind %s in the page)", at, d.Event)
		}
		if sc != nil && sc.events != nil && !sc.events[d.Event] {
			return fmt.Errorf("%s: event %q isn't one the component declares (events)", at, d.Event)
		}
		for i, o := range d.Args {
			if o.El != nil {
				continue // an element read: the browser's (bind.go)
			}
			if err := checkOperand(o, fmt.Sprintf("%s.args[%d]", at, i), sc); err != nil {
				return err
			}
		}
	case TIf:
		if !inTag && d.hc.kind != stText {
			return fmt.Errorf("%s: a branch renders in text or between a start tag's attributes, not %s", at, tk.where())
		}
		if d.C.X != nil {
			if err := checkServerExpr(d.C.X, at+".c", sc); err != nil {
				return err
			}
		} else if d.C.Op == "" {
			if err := sc.check(d.C.P, at+".c"); err != nil {
				return err
			}
		} else {
			for _, o := range []Operand{d.C.L, d.C.R} {
				if !o.IsLit {
					if err := sc.check(o.P, at+".c"); err != nil {
						return err
					}
				}
			}
		}
		armSc := sc
		if sc != nil && sc.slots != nil {
			in := *sc
			in.inArm = true
			armSc = &in
		}
		for _, arm := range []struct {
			name string
			t    *Tree
		}{{"then", d.Then}, {"else", d.Else}} {
			if arm.t == nil {
				continue
			}
			if err := armBalanced(arm.t, at+"."+arm.name, *tk, armSc); err != nil {
				return err
			}
		}
	case TFor:
		if !inTag && d.hc.kind != stText {
			return fmt.Errorf("%s: a loop renders in text or between a start tag's attributes, not %s", at, tk.where())
		}
		if d.Count != nil {
			if err := checkOperand(*d.Count, at+".count", sc); err != nil {
				return err
			}
		} else if err := sc.check(d.Over, at+".over"); err != nil {
			return err
		}
		inner := sc
		if sc != nil {
			in := *sc
			in.loops, in.inArm = append(slices.Clip(sc.loops), d.As), true
			if d.Index != "" {
				in.loops = append(in.loops, d.Index)
			}
			inner = &in
		}
		if err := armBalanced(d.Tree, at+".tree", *tk, inner); err != nil {
			return err
		}
		d.keyed = keyedItemOf(d)
		return nil
	case TSlot:
		return checkSlot(at, d.hc, tk, sc)
	case TCall:
		return d.checkCall(at, tk, sc)
	case TChildren:
		return d.checkChildren(at, tk, sc)
	case TCSlot:
		return d.checkCSlot(at, tk, sc)
	case TAct:
		return d.checkAct(at, tk, sc)
	case TAwait:
		return d.checkAwait(at, tk, sc)
	case TPart:
		return d.checkPart(at, tk, sc)
	case TExpr, TAttr, TStyle, TLet:
		return d.checkExprNode(at, tk, sc)
	case TJS, TBind, TBindAttr:
		return d.checkChain(at, tk, sc)
	case TUpload:
		return d.checkUpload(at, tk, sc)
	case TStream, TRows:
		return d.checkStream(at, tk, sc)
	case TIsland:
		return d.checkIsland(at, tk, sc)
	case TBindValue:
		return d.checkBindValue(at, tk, sc)
	case TKit:
		return d.checkKit(at, tk, sc)
	case TShow, TTemporary, TLazy, TBindClass, TScope:
		return d.checkShow(at, tk, sc)
	case TIcon:
		if d.hc.kind != stText {
			return fmt.Errorf("%s: an icon renders between tags, not %s", at, tk.where())
		}
		return nil
	case TFwdEl:
		return d.checkFwdEl(at, tk, sc)
	case TSpread:
		return d.checkSpread(at, tk, sc)
	}
	return nil
}

// armBalanced analyzes a nested tree from where the dynamic holding it
// is, which it must leave as it found it: the markup around a branch or a
// loop is the same whatever it renders.
func armBalanced(t *Tree, at string, tk tokenizer, sc *scope) error {
	tk.stack = slices.Clone(tk.stack)
	tk.name = slices.Clone(tk.name)
	start := tk
	start.depth = 0
	tk.depth = 0
	if err := t.analyze(at, &tk, sc); err != nil {
		return err
	}
	tk.at() // a start tag's name or a bare attribute read to its end
	same := tk.st == start.st && tk.depth == 0
	switch {
	case !same:
	case start.st == stInTag:
		same = tk.tag == start.tag
	case start.st == stAttrValue:
		same = tk.tag == start.tag && tk.attr == start.attr && tk.quote == start.quote
	}
	if !same {
		return fmt.Errorf("%s: it ends inside %s, where it started in %s: a branch or loop body closes what it opens", at, tk.where(), start.where())
	}
	return nil
}

// rootTag is the length of the opening of the root element's start tag in
// t's first static ("<main"), when t's markup is that one element and
// whitespace; 0 otherwise.
func rootTag(t *Tree) int {
	var tk tokenizer
	opened := false
	for i, s := range t.S {
		for j := 0; j < len(s); j++ {
			if tk.st == stText && tk.depth == 0 {
				c := s[j]
				if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' {
					continue
				}
				if opened || c != '<' {
					return 0
				}
				opened = true
			}
			if err := tk.feed(s[j : j+1]); err != nil {
				return 0
			}
		}
		if i == len(t.D) {
			break
		}
		if _, err := tk.at(); err != nil {
			return 0
		}
		if tk.depth == 0 && tk.st == stText {
			return 0 // a dynamic beside the root
		}
	}
	if !opened || tk.depth != 0 {
		return 0
	}
	s0 := t.S[0]
	lt := strings.IndexByte(s0, '<')
	end := lt + 1
	for end < len(s0) && isNameByte(s0[end]) {
		end++
	}
	if end == lt+1 {
		return 0
	}
	return end
}
