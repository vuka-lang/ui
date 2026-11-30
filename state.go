package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// State is a value the browser keeps: a menu's open flag, the tab picked,
// a filter's text. A write changes it at once, with no round trip, and the
// parts of the page that read it follow.
//
// A .vuka.html file declares one as a field of its struct, or at package
// level for one value the whole page shares:
//
//	type Menu struct {
//		open ui.State[bool]
//	}
//	<button aria-expanded={open} onClick={open = !open}>Menu</button>
//	<ul hidden={!open}>…</ul>
//
// Markup reads a state as a plain variable, in expressions the browser
// evaluates again when it changes; an on… attribute writes one by
// assignment (open = !open, tab = "env", n++), which the compiler writes as
// a chain of JS commands. A method of a live component writes one the same
// way (p.tab = "env"), and the compiler pushes the command to the page. The
// server renders a state with its initial value, so the page is right
// before any script runs.
//
// Get is the value the server renders with; Set is the command setting it,
// for chains built in Go (ui.JS.Set(s, v) is the same). A state passed as a
// prop is the same state; Get passes its value.
type State[T any] struct {
	c    *stateCell
	path []string // a struct state's field, by Go field names
	v    T        // the value it renders with
}

// stateCell is a state's identity: where it is declared, its initial value,
// and the key the browser knows it by, given on its first render.
type stateCell struct {
	site    string
	page    bool
	init    any
	typ     reflect.Type
	derived *Binding // an expression's, or a Derived's
	memo    bool     // a Derived: the browser keeps its value by key
	notify  *Notified
	keep    string // @ui.Keep's key: localStorage holds the value
	shared  bool   // @ui.Shared: writes reach the page's other tabs
	name    string // a field's: Type.field, for the dev toolbar
	mu      sync.Mutex
	key     string

	// One state (components-seamless.md §12): the server's replica of a
	// synced state. A synced state is one Go code reads — the compiler
	// classifies it — so its browser writes ride each event (Event.States)
	// and its server writes ride the next render, versioned.
	synced bool
	hasCur bool   // a write landed: cur is the value, not init
	cur    any    // the server replica's value
	ver    uint64 // its version (track.Next), 0 until a write
	lastN  uint64 // the last browser write number applied (echo suppression)
	srv    bool   // the last write was the server's own: it supersedes
	sdirty bool   // changed since the instance's last render settled
}

// newState is a state declared at site, a name unique in the program. Each
// value newState returns is
// a state of its own; the browser knows it by site, the component instance
// rendering it and how many of site's states that instance rendered before.
func newState[T any](site string, initial T) State[T] {
	return State[T]{c: &stateCell{site: site, init: initial, typ: reflect.TypeFor[T]()}, v: initial}
}

// pageState is a state the whole page shares, declared at site: one value
// every component reads.
func pageState[T any](site string, initial T) State[T] {
	return State[T]{c: &stateCell{site: site, page: true, init: initial, typ: reflect.TypeFor[T](), key: "g:" + site}, v: initial}
}

// derived is a state that never changes: an operand for an expression
// starting with a value ("Hello, " + name).
func derived[T any](value T) State[T] { return newDerived(value, `{"$":0}`, value) }

// newDerived is a derived state: value is what it renders with, expr and
// deps its expression, as BindExpr takes them.
func newDerived[T any](value T, expr string, deps ...any) State[T] {
	return State[T]{c: &stateCell{init: value, typ: reflect.TypeFor[T](), derived: &Binding{value, expr, deps}}, v: value}
}

// Derived is a value the browser computes from states and keeps: a
// cart's total from its count and price. The browser computes it again
// when a state it reads changes, and what reads it follows, as with a
// state; it is never written.
//
// A .vuka.html file declares one as a field, with the expression it is
// derived from:
//
//	type Cart struct {
//		count ui.State[int]
//		price ui.State[int]
//		total ui.Derived[int] @ui.From(count * price)
//		over  ui.Derived[bool] @ui.From(total > 100)
//	}
//	<p class:over={over}>{total}</p>
//
// The expression is one markup could bind (states, literals and the
// operators the browser runs) and may read other Derived fields. The
// server renders it with the states' initial values.
//
// Get is the value the server renders with.
//
// Derived deprecates with the one-state merge (components-seamless.md §12):
// a template expression over states is derived already, and a Go method over
// synced states is the server form. New code writes the expression where it
// is read; Derived keeps working.
type Derived[T any] struct{ s State[T] }

// Get is the value as the server renders it.
func (d Derived[T]) Get() T { return d.s.v }

func (d Derived[T]) stateOf() stateView { return d.s.stateOf() }

// From marks a Derived field with the expression it is derived from; the
// compiler reads it, and it records nothing at run time.
//
//	total ui.Derived[int] @ui.From(count * price)
func From(expr any) FromExpr { return FromExpr{} }

// FromExpr is what From returns: a field attribute the compiler reads.
type FromExpr struct{}

// Notify marks a ui.State field of a live component whose writes in the
// browser call handler, a method of the component, with the new value: the
// compiler reads it.
//
//	tab ui.State[string] @ui.Notify(OnTab)
//	q   ui.State[string] @ui.Notify(Search).Debounce(300 * time.Millisecond)
//
// A write the server makes (p.tab = "env" in a method) calls nothing: the
// server knows it.
func Notify(handler any) Notified { return Notified{fn: handler} }

// Keep keeps a state in the browser's localStorage under key: the value
// stored wins over the one rendered when the page loads, and every write is
// stored. A private window, or storage the browser refuses, leaves it an
// ordinary state.
//
//	theme ui.State[string] @ui.Keep("theme")
//
// The value is the visitor's and JSON: never trust it on the server.
func Keep(key string) Kept { return Kept{key} }

// Kept is what Keep returns.
type Kept struct{ key string }

func (k Kept) applyState(c *stateCell) { c.keep = k.key }

// Shared sends a state's writes to the page's other tabs, which apply them
// as their own (their watches run): with Keep, a choice made in one tab
// shows in every tab.
//
//	sidebar ui.State[bool] @ui.Keep("sidebar") @ui.Shared
type Shared struct{}

func (Shared) applyState(c *stateCell) { c.shared = true }

// StateOption is a field attribute of a ui.State the compiler applies once
// the state is given: Notify, Keep, Shared.
type StateOption interface{ applyState(c *stateCell) }

// Notified is what Notify returns: the handler, and how its calls are
// paced.
type Notified struct {
	fn       any
	debounce time.Duration
	throttle time.Duration
}

func (n Notified) applyState(c *stateCell) { c.notify = &n }

// Debounce calls the handler once the writes stop for d.
func (n Notified) Debounce(d time.Duration) Notified { n.debounce = d; return n }

// Throttle calls the handler at most once every d, with the last value.
func (n Notified) Throttle(d time.Duration) Notified { n.throttle = d; return n }

// chain is the commands a write runs: the push of the handler, its one
// argument a placeholder the browser replaces with the value.
func (n Notified) chain(t reflect.Type) Commands {
	c := JS
	switch {
	case n.debounce > 0:
		c = c.Debounce(n.debounce)
	case n.throttle > 0:
		c = c.Throttle(n.throttle)
	}
	return c.Push(n.fn, reflect.Zero(t).Interface())
}

// memoOf is x as a Derived: a state of its own, at site, whose value the
// browser keeps by key and computes from x's expression.
func memoOf[T any](site string, x State[T]) Derived[T] {
	return Derived[T]{State[T]{c: &stateCell{site: site, init: x.v, typ: reflect.TypeFor[T](), derived: &Binding{x.v, `{"$":0}`, []any{x}}, memo: true}, v: x.v}}
}

// stateField is the field name of a struct state, sample its value as
// rendered (f.Get().Q), which also gives its type.
func stateField[S, T any](s State[S], name string, sample T) State[T] {
	if s.c != nil && s.c.derived != nil {
		panic("ui: a field of a derived state isn't a state")
	}
	return State[T]{c: s.c, path: append(s.path[:len(s.path):len(s.path)], name), v: sample}
}

// Get is the state's value as the server renders it. For a synced state —
// one Go code reads — it is the server replica: the browser's writes as of
// the last event, and the server's own writes; for any other state, the
// initial value it renders with.
// Passed as a prop, it gives the child the value rather than the state.
func (s State[T]) Get() T {
	if v, ok := s.liveValue(); ok {
		return v
	}
	return s.v
}

// liveValue is the server replica's value at s's path, when a write landed.
func (s State[T]) liveValue() (T, bool) {
	var zero T
	if s.c == nil {
		return zero, false
	}
	s.c.mu.Lock()
	cur, ok := s.c.cur, s.c.hasCur
	s.c.mu.Unlock()
	if !ok {
		return zero, false
	}
	v := reflect.ValueOf(cur)
	for _, name := range s.path {
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return zero, false
			}
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct {
			return zero, false
		}
		v = v.FieldByName(name)
		if !v.IsValid() {
			return zero, false
		}
	}
	t, ok := v.Interface().(T)
	return t, ok
}

// Set is the command setting the state to v.
//
// Example:
//
//	c.PushJS(tab.Set("env"))
func (s State[T]) Set(v T) Commands { return JS.Set(s, v) }

// toggle is c, then the command flipping a State[bool]. The compiler
// refuses it on any other; built at run time it panics.
func (s State[T]) toggle(c Commands) Commands {
	return c.add("state_toggle", jsArg{"$state", s.view("Toggle", "bool")})
}

// incBy is c, then the command adding by to a number state (Inc, Dec).
func (s State[T]) incBy(c Commands, name string, by int) Commands {
	return c.add("state_inc", jsArg{"$state", s.view(name, "number")}, jsArg{"by", by})
}

// AnyState is a State of any type: what Commands.Set takes.
type AnyState interface{ stateOf() stateView }

// stateView is a state with its type erased: a command's or a binding's
// reference to it.
type stateView struct {
	c    *stateCell
	path []string
	v    any
	t    reflect.Type
}

func (s State[T]) stateOf() stateView {
	return stateView{s.c, s.path, s.Get(), reflect.TypeFor[T]()}
}

// view is s for a write named op; kind ("bool", "number" or "") is what
// the state must be.
func (s State[T]) view(op, kind string) stateView {
	v := s.stateOf()
	v.writable(op)
	k := v.t.Kind()
	switch {
	case kind == "bool" && k != reflect.Bool, kind == "number" && !numeric(k):
		panic(fmt.Sprintf("ui: %s needs a ui.State of a %s, not ui.State[%s]", op, kind, v.t))
	}
	return v
}

func (v stateView) writable(op string) {
	switch {
	case v.c == nil:
		panic("ui: " + op + " on a zero ui.State: a component gets its fields' states when it mounts")
	case v.c.derived != nil:
		panic("ui: " + op + " on a derived state; set the states it reads")
	}
}

func numeric(k reflect.Kind) bool { return k >= reflect.Int && k <= reflect.Float64 }

// Set is the command setting state s to v, which must be of its type (a
// number converts to a number state's type).
//
// Example:
//
//	<button onClick={tab.Set("env").Set(open, false)}>Environment</button>
func (c Commands) Set(s AnyState, v any) Commands {
	sv := s.stateOf()
	sv.writable("Set")
	rv := reflect.ValueOf(v)
	switch {
	case !rv.IsValid():
		switch sv.t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
		default:
			panic(fmt.Sprintf("ui: Set: nil isn't a %s", sv.t))
		}
	case rv.Type().AssignableTo(sv.t):
	case numeric(rv.Kind()) && numeric(sv.t.Kind()):
		v = rv.Convert(sv.t).Interface()
	default:
		panic(fmt.Sprintf("ui: Set: a ui.State[%s] takes no %T", sv.t, v))
	}
	return c.add("state_set", jsArg{"$state", sv}, jsArg{"v", v})
}

// Set is the command setting state s to v (see Commands.Set); the target
// plays no part.
func (o CommandsOn) Set(s AnyState, v any) CommandsOn { return o.with(o.c.Set(s, v)) }

// StateHost names the states rendered under a live host: package live's
// scope keys them by the instance rendering them. A host that isn't one
// keys them by site and a counter.
type StateHost interface {
	StateKey(ctx context.Context, site string) string
}

var staticStates atomic.Uint64

// keyIn is the cell's key, given the first time it is rendered under ctx.
func (c *stateCell) keyIn(ctx context.Context) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key == "" {
		if in := clientInstanceOf(ctx); in != nil {
			if sh, ok := liveHost(ctx).(StateHost); ok {
				sh.StateKey(ctx, c.site) // its count of the site, as before
			}
			c.key = in.stateKey(c.site)
		} else if sh, ok := liveHost(ctx).(StateHost); ok {
			c.key = sh.StateKey(ctx, c.site)
		} else {
			c.key = c.site + ":" + strconv.FormatUint(staticStates.Add(1), 36)
		}
	}
	return c.key
}

// ref is the state as an expression's or a command's reference to it, at
// path (Go field names) under its own: its key, its whole initial value, and
// the path in the value's JSON. A derived state is its expression.
func (v stateView) ref(ctx context.Context, path []string) (any, error) {
	if v.c == nil {
		return nil, fmt.Errorf("ui: a zero ui.State[%s]: a component gets its fields' states when it mounts", v.t)
	}
	full := append(v.path[:len(v.path):len(v.path)], path...)
	if d := v.c.derived; d != nil {
		if len(full) > 0 {
			return nil, fmt.Errorf("ui: a field of a derived state isn't a state")
		}
		x, err := d.expr(ctx)
		if err != nil || !v.c.memo {
			return x, err
		}
		r := map[string]any{"s": v.c.keyIn(ctx), "i": v.c.init, "x": x}
		if v.c.name != "" && devStates() {
			r["n"] = v.c.name
		}
		return r, nil
	}
	key := v.c.keyIn(ctx)
	v.c.mu.Lock()
	r := map[string]any{"s": key, "i": v.c.init}
	if v.c.hasCur {
		r["i"] = v.c.cur
	}
	if v.c.synced {
		r["sy"] = 1
		if v.c.ver != 0 {
			r["ver"] = v.c.ver
			if v.c.srv {
				r["sw"] = 1
			} else {
				r["bn"] = v.c.lastN
			}
		}
	}
	v.c.mu.Unlock()
	if v.c.name != "" && devStates() {
		r["n"] = v.c.name
	}
	if v.c.keep != "" {
		r["k"] = v.c.keep
	}
	if v.c.shared {
		r["sh"] = v.c.site
		if v.c.keep != "" {
			r["sh"] = "k:" + v.c.keep
		}
	}
	if n := v.c.notify; n != nil && liveHost(ctx) != nil {
		if _, probing := liveHost(ctx).(*pageProbe); !probing {
			j, err := EncodeJS(ctx, n.chain(v.c.typ))
			if err != nil {
				return nil, fmt.Errorf("ui: @ui.Notify: %w", err)
			}
			r["w"] = json.RawMessage(j)
		}
	}
	if len(full) > 0 {
		p, err := jsonPath(v.c.typ, full)
		if err != nil {
			return nil, err
		}
		r["p"] = p
	}
	return r, nil
}

// devStates reports whether state references carry their fields' names,
// which the development toolbar's States panel shows: in development
// (VUKA_ENV=development, VUKA_DEV=1, under vuka run).
func devStates() bool {
	return os.Getenv("VUKA_ENV") == "development" || os.Getenv("VUKA_DEV") == "1" || os.Getenv("VUKA_DEV_DIR") != ""
}

// jsonPath is a path of Go field names as the keys of the value's JSON.
func jsonPath(t reflect.Type, path []string) ([]string, error) {
	out := make([]string, len(path))
	for i, name := range path {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		f, ok := t.FieldByName(name)
		if t.Kind() != reflect.Struct || !ok {
			return nil, fmt.Errorf("ui: %s has no field %s", t, name)
		}
		key := name
		if tag, _, _ := strings.Cut(f.Tag.Get("json"), ","); tag != "" && tag != "-" {
			key = tag
		}
		out[i], t = key, f.Type
	}
	return out, nil
}

// Binding is a JSX expression that reads states: an attribute's value
// (hidden={!open}), a child ({count}), a ui.Show's when. The compiler
// writes it as BindExpr; the page renders it with the value Init, and the
// browser evaluates it again whenever a state it reads changes.
type Binding struct {
	Init any    // its value, as rendered
	Expr string // its expression: JSON, with deps as {"$": i}
	Deps []any  // the states it reads, and the server's values it uses
}

// BindExpr is a binding of an expression of states, as the compiler writes
// hidden={!open}: BindExpr(!open.Get(), `["!",{"$":0}]`, open).
//
// The expression is JSON: a literal (a string, number, bool or null), a
// dep {"$": i} — a state, with "p" naming a field path, or a value of the
// server's — or an operation ["op", operands…]: "!", "neg", "&&", "||",
// "==", "!=", "<", "<=", ">", ">=", "+", "-", "len", or "class" over an
// object of class names and expressions.
func BindExpr(init any, expr string, deps ...any) Binding { return Binding{init, expr, deps} }

var parsedExprs sync.Map // expression text → its parsed JSON

// expr is the binding's expression for the browser: each dep resolved, a
// state as its reference (or a derived state's expression), anything else
// as a literal.
func (b Binding) expr(ctx context.Context) (any, error) {
	parsed, ok := parsedExprs.Load(b.Expr)
	if !ok {
		var x any
		if err := json.Unmarshal([]byte(b.Expr), &x); err != nil {
			return nil, fmt.Errorf("ui: bad binding %s: %v", b.Expr, err)
		}
		parsed, _ = parsedExprs.LoadOrStore(b.Expr, x)
	}
	return b.resolve(ctx, parsed)
}

func (b Binding) resolve(ctx context.Context, x any) (any, error) {
	switch x := x.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			r, err := b.resolve(ctx, e)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	case map[string]any:
		i, ok := x["$"].(float64)
		if !ok {
			out := make(map[string]any, len(x))
			for k, e := range x {
				r, err := b.resolve(ctx, e)
				if err != nil {
					return nil, err
				}
				out[k] = r
			}
			return out, nil
		}
		if int(i) < 0 || int(i) >= len(b.Deps) {
			return nil, fmt.Errorf("ui: binding %s has no dep %d", b.Expr, int(i))
		}
		var path []string
		if p, ok := x["p"].([]any); ok {
			for _, s := range p {
				path = append(path, fmt.Sprint(s))
			}
		}
		switch d := b.Deps[int(i)].(type) {
		case AnyState:
			return d.stateOf().ref(ctx, path)
		case Binding:
			return d.expr(ctx)
		default:
			return literal(d)
		}
	}
	return x, nil
}

// literal is a server's value in an expression: a string, number, bool or
// null as itself, anything else as {"v": value}.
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

// json is the binding's expression as the attribute holding it writes it.
func (b Binding) json(ctx context.Context) (string, error) {
	x, err := b.expr(ctx)
	if err != nil {
		return "", err
	}
	if p, ok := liveHost(ctx).(*pageProbe); ok {
		p.info.JS = true
	}
	j, err := marshal(x)
	return string(j), err
}

// Render writes the binding as a child: its value as text, in a <vk-t> the
// browser keeps up to date.
func (b Binding) Render(ctx context.Context, w io.Writer) error {
	return renderHTML(ctx, w, b.node())
}

func (b Binding) node() Node {
	return El("vk-t", []Attr{{Name: "data-vk-b", Value: bindJSON{b}}}, Text(b.Init))
}

// BindAttr is an attribute named name that reads state s: rendered with
// its value, and kept up to date by the browser, as a JSX attribute reading
// a state is. It is for attribute lists built in Go — a component's
// []ui.Attr — where the compiler doesn't lower reads:
//
//	<components.Button attrs={[]ui.Attr{
//		ui.BindAttr("aria-expanded", open),
//	}} />
//
// An aria-* attribute writes a bool as "true" or "false"; any other bool
// attribute is there while true.
func BindAttr(name string, s AnyState) Attr {
	return Attr{Name: name, Value: BindExpr(s.stateOf().v, `{"$":0}`, s)}
}

// bindJSON is a binding's expression as an attribute value, written once
// the render's context is known.
type bindJSON struct{ b Binding }

func (j bindJSON) Render(ctx context.Context, w io.Writer) error {
	s, err := j.b.json(ctx)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, s)
	return err
}

// bindAttr writes an attribute bound to an expression: its value as
// rendered, then data-vk-b-<name> holding the expression. An aria-*
// attribute writes a bool as "true" or "false".
func (h *HTMLRenderer) bindAttr(tag string, e *Element, name string, b Binding) error {
	switch name {
	case "key", "ref":
		return fmt.Errorf("ui: %s can't read a ui.State", name)
	case "className":
		name = "class"
	case "htmlFor":
		name = "for"
	}
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "on") || lower == "srcdoc" {
		return fmt.Errorf("ui: %s can't read a ui.State", name)
	}
	v := b.Init
	if bv, ok := v.(bool); ok && strings.HasPrefix(lower, "aria-") {
		v = strconv.FormatBool(bv)
	}
	if err := h.attrNamed(tag, e, Attr{Name: name, Value: v}); err != nil {
		return err
	}
	j, err := b.json(h.ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	h.write(` data-vk-b-` + lower + `="`)
	h.writeEscaped(j)
	h.writeByte('"')
	return h.err
}

// Class is a class attribute of names switched on and off: each name (or
// space-separated names) is there when its value is true. Its values may
// read states: class={ui.Class{"bg-brand": tab == "env"}}.
type Class map[string]bool

// ShowProps are what Show takes: When, a bool, a State[bool] or an
// expression of states (the compiler writes a Binding), and the children it
// shows.
type ShowProps struct {
	When     any
	Children Node
}

// Show renders its children always, and shows them in the browser only
// while When holds, as Vue's v-show does. They are in a <vk-show> element
// (display: contents), hidden while When doesn't hold.
//
// Transitions are the children's CSS: while hidden they have data-closed;
// appearing, data-enter; disappearing, data-leave; and they are hidden once
// their transitions or animations end. With Tailwind:
//
//	<ui.Show when={open}>
//		<div class="transition duration-150 data-closed:opacity-0 data-leave:duration-100">…</div>
//	</ui.Show>
//
// A child with the popover attribute is shown with showPopover, in the top
// layer, and hidden with hidePopover, with the same phases.
func Show(p ShowProps) Node {
	open, attr, err := whenOf("Show", p.When)
	if err != nil {
		return Try(nil, err)
	}
	attrs := make([]Attr, 0, 2)
	if attr != nil {
		attrs = append(attrs, Attr{Name: "data-vk-show", Value: attr})
	}
	if open {
		attrs = append(attrs, Attr{Name: "style", Value: "display: contents"})
	} else {
		attrs = append(attrs, Attr{Name: "hidden", Value: true})
	}
	return El("vk-show", attrs, p.Children)
}

func whenOf(comp string, w any) (open bool, attr Node, err error) {
	switch w := w.(type) {
	case nil:
		return false, nil, nil
	case bool:
		return w, nil, nil
	case Binding:
		b, _ := w.Init.(bool)
		return b, bindJSON{w}, nil
	case AnyState:
		sv := w.stateOf()
		if sv.t.Kind() != reflect.Bool {
			return false, nil, fmt.Errorf("ui: %s's when is a ui.State[%s], not a bool", comp, sv.t)
		}
		b, _ := sv.v.(bool)
		return b, bindJSON{BindExpr(b, `{"$":0}`, w)}, nil
	}
	return false, nil, fmt.Errorf("ui: %s's when is %T; it takes a bool, a ui.State[bool] or an expression of states", comp, w)
}

// KeyStates keys the states among a stateful component's props in the
// render ctx is of, its parent's: a state the parent passes is the parent's,
// whether or not the parent's own markup reads it first. Package ui calls
// it before a live host renders a component's tag.
func KeyStates(ctx context.Context, props Stateful) {
	v := reflect.ValueOf(props)
	if !v.IsValid() || v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return
	}
	v = v.Elem()
	for _, i := range propStates(v.Type()) {
		if s, ok := v.Field(i).Interface().(AnyState); ok {
			if c := s.stateOf().c; c != nil {
				c.keyIn(ctx)
			}
		}
	}
}

var propStatesOf sync.Map // reflect.Type → []int

// propStates is the indexes of t's exported fields that are states.
func propStates(t reflect.Type) []int {
	if f, ok := propStatesOf.Load(t); ok {
		return f.([]int)
	}
	var out []int
	any := reflect.TypeFor[AnyState]()
	for i := 0; i < t.NumField(); i++ {
		if f := t.Field(i); f.IsExported() && f.Type.Implements(any) {
			out = append(out, i)
		}
	}
	propStatesOf.Store(t, out)
	return out
}
