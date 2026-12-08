package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Rendering: a tree of the IR executed against a state into the engine's
// render tree. Every tree of the IR becomes a *ui.Tree with the IR's
// statics (shared, never copied) and Key; a value or a concat a string of
// escaped text; an if a *ui.TreeList of the arm taken, as a Go
// component's {if} block is; a for a *ui.TreeList of an item per element,
// keyed when the loop has a key; a send or submit the event binding
// attribute of the instance rendering it.

// Render executes t against state, as the component instance id renders
// it ("" outside a live session: its event bindings render nothing). t
// must be decoded by DecodeTree or a manifest. state is JSON as
// encoding/json decodes it (map[string]any, []any, float64, string, bool,
// nil); other Go values are read as their JSON.
func Render(t *Tree, state map[string]any, id string) (*ui.Tree, error) {
	r := &renderer{id: id, state: state, ctx: context.Background()}
	return r.tree(t)
}

// RenderComponent executes c's tree against state, as the instance id
// renders it: Render, with c's signals at their initial values.
func RenderComponent(ctx context.Context, c *Component, state map[string]any, id string) (*ui.Tree, error) {
	r := &renderer{id: id, state: state, sigs: c.signals, ctx: ctx}
	return r.tree(c.IR)
}

type renderer struct {
	id    string
	state map[string]any        // a template's: its args
	vars  []loopVar             // the loops around, innermost last
	depth int                   // the template calls around
	slot  *slot                 // a template's: its call's content
	page  *ui.Tree              // what a layout's slot renders (layout.go); nil outside a layout
	sigs  map[string]StateField // the component's signals, by field (signal.go)
	links map[string]*sigLink   // the signals its params and props are, the caller's (signalprop.go)

	// the render's, whose template variables a path reads (context.go),
	// whose words a confirm takes and which a kit node renders its Go
	// component with (kit.go); nil for none
	ctx context.Context
	// its component's events by name, which a kit node's callbacks run
	// (kit.go); nil outside a session
	events func(ctx context.Context, name string, args []any) error

	of   ui.Deferring   // the instance whose groups an await shows (await.go); nil outside one
	def  *Component     // its component
	host *HostComponent // the instance whose forms a <ui.Form> renders (form.go); nil outside one

	cvars  map[string]*ContextVar // the template variables a path may read (context.go)
	bridge HostBridge             // the host it renders for, which ctx.can asks about a record (can.go)
	got    map[string]any         // the variables the render read so far, by name: one map for the render's renderers
	fail   *error                 // the render's deferred failure (a failed context call in development), shared by its renderers

	actOn string         // the DOM event an action renders for (act.go)
	fwd   ui.Fallthrough // what the call being rendered passes on (fwd.go)
	child *fwdChild      // the child it gave its forward element

	uploads map[string]uploadCtl // the upload fields' controls, by field (upload.go)
	// the instance's streams, and the batch each stream node rendered,
	// with the rows it read, for the rows node after it (streams.go)
	streams   map[string]*ui.Stream[any]
	blocks    map[string]*ui.StreamBlock
	blockRows map[string][]any
}

type loopVar struct {
	name string
	item any
}

func (r *renderer) tree(t *Tree) (*ui.Tree, error) { return r.keyedTree(t, nil, nil) }

// keyedTree is t rendered; for a loop's item (k set) its root element also
// carries the item's key, data-vk-key, as its first dynamic.
func (r *renderer) keyedTree(t *Tree, k *keyedItem, key any) (*ui.Tree, error) {
	if len(t.D) > 0 {
		n := len(r.vars)
		defer func() { r.vars = r.vars[:n] }() // the names its lets bound end with it
	}
	var out *ui.Tree
	if k != nil {
		out = &ui.Tree{Key: k.fp, Statics: k.s, Dyn: make([]any, len(t.D)+1)}
		out.Dyn[k.at] = k.attr(key)
	} else {
		out = &ui.Tree{Key: t.key, Statics: t.S, Dyn: make([]any, len(t.D))}
	}
	for i := range t.D {
		v, err := r.dyn(&t.D[i])
		if err == nil && r.fail != nil && *r.fail != nil {
			err = *r.fail
		}
		if err != nil {
			return nil, err
		}
		if k != nil && i >= k.at {
			out.Dyn[i+1] = v
		} else {
			out.Dyn[i] = v
		}
	}
	return out, nil
}

// RenderError is a tree that failed to render against a state: a loop
// over something that isn't a list, a value that has no JSON.
type RenderError struct {
	Node string // the node's type and what it reads
	Err  error
}

func (e *RenderError) Error() string { return "host: rendering " + e.Node + ": " + e.Err.Error() }
func (e *RenderError) Unwrap() error { return e.Err }

func (r *renderer) dyn(d *Dyn) (any, error) {
	if d.guard != nil && r.canGuard() {
		return r.guarded(d, func() (any, error) { return r.node(d) })
	}
	return r.node(d)
}

func (r *renderer) node(d *Dyn) (any, error) {
	switch d.T {
	case TValue:
		if d.Esc == EscHTML || d.raw {
			return r.htmlValue(d)
		}
		v, err := r.strictValue(d.P)
		if err == nil {
			var s string
			if s, err = text(v); err == nil {
				return escape(d.hc, s)
			}
		}
		return nil, &RenderError{d.label("value " + strings.Join(d.P, ".")), err}
	case TCat:
		if d.Merge != "" {
			s, err := r.catMerge(d)
			if err != nil {
				return nil, &RenderError{"class list", err}
			}
			return escape(d.hc, s)
		}
		if d.Classes {
			s, err := r.catClasses(d)
			if err != nil {
				return nil, &RenderError{"class list", err}
			}
			return escape(d.hc, s)
		}
		var b strings.Builder
		for _, o := range d.Parts {
			v, err := r.strictOperandValue(o)
			if err != nil {
				return nil, &RenderError{d.label("concat"), err}
			}
			s, err := text(v)
			if err != nil {
				return nil, &RenderError{d.label("concat"), err}
			}
			b.WriteString(s)
		}
		return escape(d.hc, b.String())
	case TIf:
		ok, err := r.cond(d.C)
		if err != nil {
			return nil, &RenderError{"if", err}
		}
		arm := d.Then
		if !ok {
			arm = d.Else
		}
		if arm == nil {
			return &ui.TreeList{}, nil
		}
		t, err := r.tree(arm)
		if err != nil {
			return nil, err
		}
		return &ui.TreeList{Items: []*ui.Tree{t}}, nil
	case TFor:
		return r.loop(d)
	case TSend:
		return r.send(d)
	case TBindValue:
		return r.bindValue(d) // bind.go
	case TCall:
		if d.live != nil {
			return r.live(d)
		}
		return r.call(d)
	case TKit:
		return r.kit(d)
	case TFwdEl:
		return r.fwdEl(d)
	case TSpread:
		return r.spread(d)
	case TChildren:
		return r.children()
	case TCSlot:
		return r.cslot(d)
	case TIcon:
		return r.icon(d)
	case TAct:
		return r.act(d)
	case TAwait:
		return r.await(d)
	case TPart:
		return r.part(d)
	case TExpr, TAttr, TStyle, TLet:
		return r.exprNode(d)
	case TUpload:
		return r.upload(d), nil
	case TStream:
		return r.streamAttrs(d)
	case TRows:
		return r.streamRows(d)
	case TIsland:
		return r.island(d)
	case TSlot:
		if r.page == nil {
			return "", nil
		}
		return r.page, nil
	case TJS:
		return r.js(d)
	case TBind:
		return r.bind(d)
	case TBindAttr:
		return r.battr(d)
	case TShow:
		return r.show(d)
	case TBindClass:
		return r.bclass(d)
	case TScope:
		return r.scope(d)
	case TTemporary:
		return r.temporary(d)
	case TLazy:
		return r.lazy(d)
	case TSubmit:
		if r.id == "" {
			return "", nil
		}
		on := d.On
		if on == "" {
			on = "submit"
		}
		return ` data-vk-on-` + on + `="` + ui.EscapeText(r.id+":"+d.Event) + `"`, nil
	}
	return nil, fmt.Errorf("host: unknown node type %q", d.T)
}

func escape(hc htmlCtx, s string) (string, error) {
	if hc.kind == stAttrValue {
		return ui.EscapeAttr(hc.tag, hc.attr, s)
	}
	return ui.EscapeText(s), nil
}

// MaxLoopCount is the most iterations a loop over a count renders: a count
// beyond it fails the render, naming the loop.
const MaxLoopCount = 1000000

// countItems are the numbers a loop over a count ranges over: 0 up to
// the count, as a Go range over an integer.
func (r *renderer) countItems(d *Dyn) ([]any, error) {
	v, err := r.operandValue(*d.Count)
	if err != nil {
		return nil, &RenderError{r.countLabel(d), err}
	}
	return r.countOf(d, v)
}

func (r *renderer) countLabel(d *Dyn) string {
	label := "for over a count"
	if d.At != "" {
		label += " (" + d.At + ")"
	}
	return label
}

// countOf is the numbers 0 up to the whole number v.
func (r *renderer) countOf(d *Dyn, v any) ([]any, error) {
	label := r.countLabel(d)
	n, ok := normalNumber(v).(float64)
	if !ok || n != math.Trunc(n) {
		return nil, &RenderError{label, fmt.Errorf("the count is %s, not a whole number", jsonType(v))}
	}
	if n > MaxLoopCount {
		return nil, &RenderError{label, fmt.Errorf("the count is %v, beyond the %d iterations a loop renders", n, MaxLoopCount)}
	}
	items := make([]any, max(int(n), 0))
	for i := range items {
		items[i] = float64(i)
	}
	return items, nil
}

func (r *renderer) loop(d *Dyn) (any, error) {
	var over any
	var items []any
	if d.Count != nil {
		var err error
		if items, err = r.countItems(d); err != nil {
			return nil, err
		}
	} else {
		over = r.path(d.Over)
	}
	switch v := over.(type) {
	case nil:
	case float64, int, int64:
		// a loop whose item is unused over a number: Go's range over an
		// integer, where the compiler couldn't tell a count from a list
		if d.As != "_" || d.Count != nil {
			return nil, &RenderError{"for over " + strings.Join(d.Over, "."), fmt.Errorf("%s is %s, not a list", strings.Join(d.Over, "."), jsonType(v))}
		}
		var err error
		if items, err = r.countOf(d, v); err != nil {
			return nil, err
		}
	case []any:
		items = v
	default:
		rv := reflect.ValueOf(v)
		if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
			return nil, &RenderError{"for over " + strings.Join(d.Over, "."), fmt.Errorf("%s is %s, not a list", strings.Join(d.Over, "."), jsonType(v))}
		}
		items = make([]any, rv.Len())
		for i := range items {
			items[i] = rv.Index(i).Interface()
		}
	}
	var keys []string
	if d.Key != nil && len(items) > 0 {
		keys = make([]string, len(items))
		for i, it := range items {
			k, ok := keyText(lookup(it, d.Key))
			if !ok {
				keys = nil // an item without a key: the list pairs by position
				break
			}
			keys[i] = k
		}
	}
	base := len(r.vars)
	r.vars = append(r.vars, loopVar{name: d.As})
	if d.Index != "" {
		r.vars = append(r.vars, loopVar{name: d.Index})
	}
	defer func() { r.vars = r.vars[:base] }()
	ctx := r.ctx
	defer func() { r.ctx = ctx }()
	return r.loopFrames(d, items, keys, func(i int) (*ui.Tree, error) {
		it := items[i]
		r.vars[base].item = it
		if d.Index != "" {
			r.vars[base+1].item = float64(i)
		}
		r.ctx = ctx
		if d.Key != nil {
			if k := goKey(lookup(it, d.Key)); k != nil {
				r.ctx = ui.KeyedContext(r.context(), k)
			}
		}
		if keys != nil && d.keyed != nil {
			return r.keyedTree(d.Tree, d.keyed, lookup(it, d.Key))
		}
		return r.tree(d.Tree)
	})
}

// goKey is an item's key as a Go page's loop holds it, for the ids of the
// handlers inside the item: a string, an int for a whole number; nil for
// no key.
func goKey(v any) any {
	switch v := normalNumber(v).(type) {
	case nil:
		return nil
	case string:
		return v
	case float64:
		if v == math.Trunc(v) && math.Abs(v) < 1<<53 {
			return int(v)
		}
		return v
	case bool:
		return v
	}
	j, err := marshal(v)
	if err != nil {
		return nil
	}
	return string(j)
}

// keyText is a key as the engine's lists hold keys, its type and value
// (ui.KeyText): int=7, string=a; false for no key (null).
func keyText(v any) (string, bool) {
	switch v := normalNumber(v).(type) {
	case nil:
		return "", false
	case string:
		return ui.KeyText(v), true
	case float64:
		if v == math.Trunc(v) && math.Abs(v) < 1<<53 {
			return ui.KeyText(int(v)), true
		}
		return "float64=" + strconv.FormatFloat(v, 'g', -1, 64), true
	case bool:
		return "bool=" + strconv.FormatBool(v), true
	}
	j, err := marshal(v)
	if err != nil {
		return "", false
	}
	return "json=" + string(j), true
}

func (r *renderer) send(d *Dyn) (any, error) {
	if r.id == "" {
		return "", nil
	}
	on := d.On
	if on == "" {
		on = "click"
	}
	if r.actOn != "" {
		on = r.actOn
	}
	target := r.id + ":" + d.Event
	if len(d.Args) == 0 {
		return ` data-vk-on-` + on + `="` + ui.EscapeText(target) + `"`, nil
	}
	args := make([]any, len(d.Args))
	for i, o := range d.Args {
		v, err := r.operandValue(o)
		if err != nil {
			return nil, &RenderError{"send " + d.Event, err}
		}
		args[i] = v
	}
	if id, ok := compactTarget(target, args, d.Args); ok {
		return ` data-vk-on-` + on + `="` + ui.EscapeText(id) + `"`, nil
	}
	// a Push step with its arguments, as ui.JS.Push(h, a, b) renders
	// one: the runtime sends them as the event's Args
	h, _ := marshal(target)
	a, err := marshal(args)
	if err != nil {
		return nil, &RenderError{"send " + d.Event, err}
	}
	j := `[["push",{"h":` + string(h) + `,"args":` + string(a) + `}]]`
	return ` data-vk-js-` + on + `="` + ui.EscapeText(j) + `"`, nil
}

// compactTarget is the target of an event with arguments the markup writes
// whole, "c1:Bump:5": the arguments' JSON after the event's name, as a Go
// component's handler names a row's by its key ("c1:5:0"), where the
// browser would hold the Push step around them. Not for an argument the
// browser reads as the event fires, nor one whose JSON is long.
func compactTarget(target string, args []any, ops []Operand) (string, bool) {
	for _, o := range ops {
		if o.El != nil {
			return "", false
		}
	}
	var b strings.Builder
	b.WriteString(target)
	for i, a := range args {
		j, err := marshal(a)
		if err != nil {
			return "", false
		}
		if i == 0 {
			b.WriteByte(':')
		} else {
			b.WriteByte(',')
		}
		b.Write(j)
	}
	if b.Len() > 256 {
		return "", false
	}
	return b.String(), true
}

func (r *renderer) operand(o Operand) any {
	if o.X != nil {
		v, _ := r.value(o.X)
		return v
	}
	if o.El != nil {
		return o.El.marker() // bind.go: the browser reads it as the event fires
	}
	if o.IsLit {
		return o.Lit
	}
	return r.path(o.P)
}

// path is the value p names: in the innermost loop item whose as name
// it starts with, else in the state; nil when nothing is there.
func (r *renderer) path(p Path) any {
	for i := len(r.vars) - 1; i >= 0; i-- {
		if r.vars[i].name == p[0] {
			return lookup(r.vars[i].item, p[1:])
		}
	}
	if p[0] == CtxName && len(p) > 1 && p[1] == SharedName {
		if v := r.cvars[SharedName]; v != nil && r.ctx != nil {
			return lookup(r.contextVar(v), p[2:])
		}
		return nil
	}
	if v := r.cvars[p[0]]; v != nil && r.ctx != nil {
		if _, inState := r.state[p[0]]; !inState || r.page != nil {
			return lookup(r.contextVar(v), p[1:])
		}
	}
	return lookup(r.state, p)
}

// label is the node's render-error name: what, plus the template
// position the node carries ("file:line", the IR's "at"), when it does.
func (d *Dyn) label(what string) string {
	if d.At == "" {
		return what
	}
	return what + " (" + d.At + ")"
}

// strictValue is the value p names for a rendered value: resolution as
// path's, but below its root a segment that reads a member of a string,
// number or boolean, a member an object doesn't have, or a named member
// of a list is an error — a rendered spot never goes silently empty on a
// mistyped member. Null still reads (and renders) as nothing: null is the
// host's explicit "no value", absence is a mistake. Conditions, loop
// sources, keys and event arguments keep path's null semantics.
func (r *renderer) strictValue(p Path) (any, error) {
	if p[0] == CtxName {
		// the engine's built-in: ctx.user's record fields are the host's
		// users loader's, free-form, so an absent one reads as nothing
		return r.path(p), nil
	}
	for i := len(r.vars) - 1; i >= 0; i-- {
		if r.vars[i].name == p[0] {
			return strictLookup(r.vars[i].item, p[1:], p[0])
		}
	}
	if v := r.cvars[p[0]]; v != nil && r.ctx != nil {
		if _, inState := r.state[p[0]]; !inState || r.page != nil {
			return strictLookup(r.contextVar(v), p[1:], p[0])
		}
	}
	if v, ok := r.state[p[0]]; ok {
		return strictLookup(v, p[1:], p[0])
	}
	return lookup(r.state, p), nil
}

// strictOperandValue is operandValue with strictValue's member reads:
// a concat's parts.
func (r *renderer) strictOperandValue(o Operand) (any, error) {
	if o.X == nil && o.El == nil && !o.IsLit && len(o.P) > 0 {
		return r.strictValue(o.P)
	}
	return r.operandValue(o)
}

// strictLookup is lookup from the named root, erring on member reads of
// what has no such member (strictValue above).
func strictLookup(v any, p Path, root string) (any, error) {
	for n, seg := range p {
		walked := func() string {
			if n == 0 {
				return root
			}
			return root + "." + strings.Join(p[:n], ".")
		}
		switch x := normalNumber(v).(type) {
		case nil:
			return nil, nil
		case map[string]any:
			e, ok := x[seg]
			if !ok {
				return nil, fmt.Errorf("%s is an object with no member %q%s", walked(), seg, didYouMean(seg, keys(x)))
			}
			v = e
		case string, float64, bool:
			return nil, fmt.Errorf("%s is %s (%s), which has no member %q", walked(), jsonType(x), preview(x), seg)
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil {
				return nil, fmt.Errorf("%s is a list, which has no member %q", walked(), seg)
			}
			if i < 0 || i >= len(x) {
				v = nil
			} else {
				v = x[i]
			}
		default:
			v = lookup(v, Path{seg})
		}
	}
	return v, nil
}

// preview is a value as a render error shows it: its text, quoted for a
// string, cut short when long.
func preview(v any) string {
	s, err := text(v)
	if err != nil {
		return "?"
	}
	if len(s) > 40 {
		s = s[:40] + "…"
	}
	if _, ok := normalNumber(v).(string); ok {
		return strconv.Quote(s)
	}
	return s
}

// lookup is the value at p in v: an object's member, a list's element by
// its decimal index; nil when there is none.
func lookup(v any, p Path) any {
	for _, seg := range p {
		switch x := v.(type) {
		case map[string]any:
			v = x[seg]
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(x) {
				return nil
			}
			v = x[i]
		case nil:
			return nil
		default:
			rv := reflect.ValueOf(v)
			switch rv.Kind() {
			case reflect.Map:
				if rv.Type().Key().Kind() != reflect.String {
					return nil
				}
				e := rv.MapIndex(reflect.ValueOf(seg).Convert(rv.Type().Key()))
				if !e.IsValid() {
					return nil
				}
				v = e.Interface()
			case reflect.Slice, reflect.Array:
				i, err := strconv.Atoi(seg)
				if err != nil || i < 0 || i >= rv.Len() {
					return nil
				}
				v = rv.Index(i).Interface()
			default:
				return nil
			}
		}
	}
	return v
}

func (r *renderer) cond(c *Cond) (bool, error) {
	if c.X != nil {
		v, err := r.value(c.X)
		return truthy(v), err
	}
	if c.Op == "" {
		return truthy(r.path(c.P)), nil
	}
	eq, err := jsonEqual(r.operand(c.L), r.operand(c.R))
	if err != nil {
		return false, err
	}
	return eq == (c.Op == "eq"), nil
}

// truthy is JSON truthiness: false, null, 0, "", [] and {} are false,
// anything else true.
func truthy(v any) bool {
	switch x := normalNumber(v).(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map, reflect.String:
		return rv.Len() > 0
	case reflect.Pointer, reflect.Interface:
		return !rv.IsNil() && truthy(rv.Elem().Interface())
	}
	return true
}

// normalNumber is v with any Go number or json.Number as a float64.
func normalNumber(v any) any {
	switch x := v.(type) {
	case float64, nil, string, bool:
		return v
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return v
		}
		return f
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int8:
		return float64(x)
	case int16:
		return float64(x)
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	case uint:
		return float64(x)
	case uint8:
		return float64(x)
	case uint16:
		return float64(x)
	case uint32:
		return float64(x)
	case uint64:
		return float64(x)
	}
	return v
}

// jsonEqual reports whether a and b are the same JSON value: numbers by
// value, lists and objects member by member.
func jsonEqual(a, b any) (bool, error) {
	ca, err := Canon(a)
	if err != nil {
		return false, err
	}
	cb, err := Canon(b)
	if err != nil {
		return false, err
	}
	return reflect.DeepEqual(ca, cb), nil
}

// text is a value as a template shows it: a string as is, a number in its
// shortest JSON form, true or false, nothing for null, and a list or
// object as its JSON.
func text(v any) (string, error) {
	switch x := normalNumber(v).(type) {
	case nil:
		return "", nil
	case string:
		return x, nil
	case bool:
		return strconv.FormatBool(x), nil
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return strconv.FormatInt(int64(x), 10), nil
		}
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	}
	j, err := marshal(v)
	return string(j), err
}

func jsonType(v any) string {
	switch normalNumber(v).(type) {
	case nil:
		return "null"
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case float64:
		return "a number"
	case map[string]any:
		return "an object"
	}
	return fmt.Sprintf("a %T", v)
}

// marshal is v's JSON, compact, without HTML escaping (the markup
// escapes it).
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// Canon is v as encoding/json decodes JSON into an any: objects
// map[string]any, lists []any, numbers float64. A value already canonical
// is copied structurally (maps and lists are new), so the result shares
// nothing mutable with v. An error when v has no JSON.
func Canon(v any) (any, error) {
	switch x := normalNumber(v).(type) {
	case nil, string, bool:
		return x, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, fmt.Errorf("%v has no JSON", x)
		}
		return x, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			c, err := Canon(e)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			out[k] = c
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			c, err := Canon(e)
			if err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
			out[i] = c
		}
		return out, nil
	case *slotVal:
		return x, nil
	case json.RawMessage:
		var out any
		if err := json.Unmarshal(x, &out); err != nil {
			return nil, err
		}
		return out, nil
	}
	j, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(j, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// node is a host component's render: its IR tree executed against its
// state, a ui.TreeNode the tree builder takes as is.
type node struct {
	t       *Tree
	def     *Component
	state   map[string]any
	id      string
	layouts []*Layout                  // the route's layouts, outermost first (layout.go)
	streams map[string]*ui.Stream[any] // the instance's streams (streams.go)
	uploads map[string]uploadCtl
	cvars   map[string]*ContextVar
	events  func(ctx context.Context, name string, args []any) error
	page    any // what ["$page", …] reads (page.go); nil: nothing
	of      *HostComponent
	content *ui.Tree // an embedded component's children, rendered by its parent
	slots   map[string]any

	comp  string               // the component's name
	forms map[string]*formErrs // its forms' errors, by submit event (formerrors.go)
	fb    *feedback            // what its mount brought for its forms (formerrors.go)
}

func (n *node) RenderTree(ctx context.Context) (*ui.Tree, error) {
	if n.of != nil {
		defer n.of.compact() // what the render read goes back to the slice an idle page keeps
	}
	st := n.state
	if n.of != nil && n.of.def != nil && n.of.def.HasForms() {
		st = n.of.withForms(ctx, st) // its forms as they stand (form.go)
	}
	if n.page != nil {
		base := st
		st = make(map[string]any, len(base)+1)
		for k, v := range base {
			st[k] = v
		}
		st[PageRoot] = n.page
	}
	if len(n.slots) > 0 {
		base := st
		st = make(map[string]any, len(base)+len(n.slots))
		maps.Copy(st, base)
		maps.Copy(st, n.slots)
	}
	var got map[string]any // the render's variables, read once; none for a tree that reads none
	if n.def == nil || !n.def.plain || len(n.layouts) > 0 {
		got = map[string]any{}
	}
	var fail error
	r := &renderer{id: n.id, state: st, ctx: ctx, streams: n.streams, uploads: n.uploads, cvars: n.cvars, got: got, fail: &fail, events: n.events}
	if n.of != nil {
		r.bridge = n.of.bridge
	}
	if n.def != nil {
		r.sigs = n.def.signals
	}
	if n.content != nil {
		r.slot = &slot{done: n.content}
	}
	if n.of != nil {
		r.of, r.def, r.host, r.links = n.of, n.of.def, n.of, n.of.rr().links
	}
	t, err := r.tree(n.t)
	if err == nil && (len(n.forms) > 0 || n.fb != nil) {
		showFormErrors(ctx, t, n.id, n.comp, n.forms, n.fb, n.def)
	}
	if err != nil || len(n.layouts) == 0 {
		return t, err
	}
	var b HostBridge
	if n.of != nil {
		b = n.of.bridge
	}
	return wrapLayouts(ctx, n.layouts, t, st, n.id, got, &fail, b)
}

func (n *node) RootTag() int {
	if len(n.layouts) > 0 {
		return n.layouts[0].IR.rootTag
	}
	return n.t.rootTag
}

func (n *node) Render(ctx context.Context, w io.Writer) error {
	t, err := n.RenderTree(ctx)
	if err != nil {
		return err
	}
	var b strings.Builder
	t.HTMLIn(ctx, &b)
	_, err = io.WriteString(w, b.String())
	return err
}
