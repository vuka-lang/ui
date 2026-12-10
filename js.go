package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/a-h/templ"
)

// Commands is a chain of JS commands: changes the browser makes at once when
// an event fires, such as showing a menu, toggling a class or moving focus,
// with no round trip. A Push step also calls a handler on the server.
//
// A chain is the value of an on… attribute. Start from JS and add steps;
// each method returns a new chain and leaves the old one as it was, so a
// shared start is safe to build on. On(target) gives a chain whose commands
// all act on one target.
//
// A chain renders the same with or without a live session; without one,
// its Push steps do nothing.
//
// Example:
//
//	<button onClick={ui.JS.RemoveClass(ui.Ref("menu"), "hidden").Push(c.MenuOpened)}>Open</button>
//	<ul ref="menu" class="hidden">…</ul>
type Commands struct{ ops []jsOp }

// JS is the empty chain: every chain of commands starts here.
//
// Example:
//
//	<button onClick={ui.JS.Toggle(ui.Ref("menu"))}>Menu</button>
var JS Commands

// JSChain is either kind of chain, Commands or CommandsOn: what an on…
// attribute, Then and When take.
type JSChain interface{ jsChain() Commands }

// Action is what an event does, in any form an on… attribute takes: a
// chain of JS commands, the statements onClick={open = !open} lowers to, a
// method of the page, or a closure. A component declares a prop of this
// type and forwards it to its element with onClick={OnClick}.
type Action interface{}

// ActionOf is what an event does with a T: a method of the page or a
// closure taking one, besides a context.Context and what the app injects.
// A component declares a prop of this type, OnSelect ui.ActionOf[Order], and
// calls it in an on… attribute with the value, onClick={OnSelect(o)}, which
// vuka's compiler makes the push of the handler the prop holds; the tag is
// given the handler, onSelect={Select}, checked to take an Order.
type ActionOf[T any] interface{}

func (c Commands) jsChain() Commands { return c }

type jsOp struct {
	name string
	args []jsArg
	when int // on the end closing a When: 1, or 2 once it has its Else
}

type jsArg struct {
	key string
	val any
}

// push is a Push step's handler, arguments and options, resolved when the
// chain renders; an Options step is one (options set).
type push struct {
	fn      any
	options bool     // an Options step: the handler must be one vuka registered
	args    callArgs // the arguments, values and element reads
	value   any
	has     bool
	read    bool
	cache   time.Duration
	into    *Target
	bare    bool   // component Into(Bare); not a Push insertion mode
	mode    string // "append", "prepend", or "" to replace the target's content
	before  *Commands
	onOK    *Commands
	onErr   *Commands
	after   *Commands
	closed  *Commands // a Call's: once the instance it opened closes
	timeout time.Duration
	keep    bool
	row     string    // in a stream row: the event of the owner this push calls by name (RowName)
	call    *callStep // a Call step's component: an open, not a push
}

// callArgs is a Call step's arguments, element reads among them.
type callArgs []any

func (a callArgs) MarshalJSON() ([]byte, error) {
	out := make([]any, len(a))
	for i, v := range a {
		out[i] = v
		if r, ok := v.(Conditional); ok {
			out[i] = map[string]Condition{"$read": r.cond()}
		}
	}
	return marshal(out)
}

func (c Commands) add(name string, args ...jsArg) Commands {
	return Commands{append(slices.Clip(c.ops), jsOp{name: name, args: args})}
}

// rawOp is the name of an op holding commands already encoded, the JSON
// array in its one argument: an Action prop of a component Call opened,
// as the page that rendered the Call encoded it.
const rawOp = "\x00raw"

// rawCommands is a chain of the commands ops, a JSON array, encoded.
func rawCommands(ops json.RawMessage) Commands {
	return Commands{[]jsOp{{name: rawOp, args: []jsArg{{"ops", ops}}}}}
}

func to(t Target) jsArg { return jsArg{"to", t} }

// Target is the element or elements a command acts on:
//
//	ui.This                  the element the attribute is on (the default)
//	ui.Ref("menu")           the element with ref="menu" in the same component
//	ui.Ref("user", "pass")   the elements with either ref, in page order
//	ui.GetAttr("name", "q")  the component's elements whose name attribute is "q"
//	ui.Closest(".card")      the nearest of This and its ancestors matching a selector
//	ui.Inner(".item")        the elements inside This matching a selector
//	ui.Sel("#cart")          every element of the page matching a selector
//
// A plain string is a selector too: ui.JS.Hide("#cart") hides #cart. A
// target of several parts matches every element any part matches, in page
// order, each once.
//
// Example:
//
//	<button onClick={ui.JS.Hide(ui.Closest("li"))}>Dismiss</button>
//
//vuka:open
type Target string

// Targets other than selectors are strings no selector can be: a NUL, then
// their kind.
const (
	refTarget     = "\x00ref:"
	selsTarget    = "\x00sels:"
	attrTarget    = "\x00attr:"
	closestTarget = "\x00closest:"
	innerTarget   = "\x00inner:"
)

// This is the element the on… attribute is on, and a command's target when
// it names none. In a chain the server pushes with PushJS, it is the
// component's root element.
//
// Example:
//
//	<button onClick={ui.JS.ToggleClass(ui.This, "active")}>Bold</button>
const This Target = ""

// Ref is the element marked ref="name" in the same component instance, or
// with several names, every element marked with one of them, in page order.
// Each instance has its own refs, so ten Dropdowns each open their own
// menu; the compiler checks that the component's JSX has each ref. Focus,
// ScrollTo and Copy act on the first element a target finds.
//
// Example:
//
//	<button onClick={ui.JS.Toggle(ui.Ref("menu"))}>Menu</button>
//	<ul ref="menu" style="display: none">…</ul>
//	<button onClick={ui.JS.SetAttr(ui.Ref("username", "password"), "readonly", "")}>Lock</button>
//	<input ref="username" /><input ref="password" type="password" />
func Ref(names ...string) Target {
	if len(names) == 0 {
		panic("ui: Ref needs a name")
	}
	for _, n := range names {
		if strings.ContainsRune(n, 0) {
			panic(fmt.Sprintf("ui: Ref %q: a name holds no NUL", n))
		}
	}
	return Target(refTarget + strings.Join(names, "\x00"))
}

// Closest is the nearest element matching a CSS selector, looking at This
// first and then up its ancestors.
//
// Example:
//
//	<li class="todo">{todo.Title} <button onClick={ui.JS.Hide(ui.Closest("li"))}>Dismiss</button></li>
func Closest(sel string) Target { return Target(closestTarget + sel) }

// Inner is every element inside This matching a CSS selector.
//
// Example:
//
//	<li onClick={ui.JS.Show(ui.Inner(".actions"))}>{post.Title} <span class="actions" style="display: none">Edit</span></li>
func Inner(sel string) Target { return Target(innerTarget + sel) }

// Sel is every element of the page matching a CSS selector, or any of
// several, in page order; a plain string is the same target. Inside a
// component prefer Ref or GetAttr, which can't reach into another
// component.
//
// Example:
//
//	<button onClick={ui.JS.Show(ui.Sel("#cart"))}>Cart</button>
//	<button onClick={ui.JS.Hide(ui.Sel("#cart", "#wishlist"))}>Close</button>
func Sel(css ...string) Target {
	switch {
	case len(css) == 0:
		panic("ui: Sel needs a selector")
	case len(css) == 1:
		return Target(css[0])
	}
	for _, c := range css {
		if strings.ContainsRune(c, 0) {
			panic(fmt.Sprintf("ui: Sel %q: a selector holds no NUL", c))
		}
	}
	return Target(selsTarget + strings.Join(css, "\x00"))
}

// attrSpec is a GetAttr target: the attribute, the values it may have
// (strings, or matchers as {"prefix": s}…), and whether it looks at the
// whole page.
type attrSpec struct {
	Name string `json:"name"`
	Is   []any  `json:"is,omitempty"`
	Page bool   `json:"page,omitempty"`
}

// Matchers are strings no attribute value is: a NUL, then their kind.
const matcherMark = "\x00match:"

func matcher(kind, s string) string {
	if s == "" {
		panic("ui: " + kind + "(\"\") matches no value; GetAttr(name) with no values matches the attribute's presence")
	}
	return matcherMark + kind + ":" + s
}

// GetAttr is the elements of the component instance that have the
// attribute name: any value with no values given, else one of values.
// A plain value is an exact match; Prefix, Suffix, Contains and Word match
// part of one. Page() widens it to the whole page. GetAttr picks elements;
// a target's Attr reads one.
//
// When the component's JSX writes the attribute literally, the compiler
// checks each literal value against those it has. Panics when name is
// empty or not an attribute name.
//
// Example:
//
//	<button onClick={ui.JS.SetAttr(ui.GetAttr("name", "username", "password"), "readonly", "")}>Lock</button>
//	<input name="username" /><input name="password" type="password" />
//	<button onClick={ui.JS.Hide(ui.GetAttr("data-step"))}>Skip</button>
func GetAttr(name string, values ...string) Target {
	if name == "" || strings.ContainsAny(name, " \t\n\f\r\"'>/=\x00") {
		panic(fmt.Sprintf("ui: GetAttr %q: not an attribute name", name))
	}
	spec := attrSpec{Name: name}
	for _, v := range values {
		var is any = v
		if rest, ok := strings.CutPrefix(v, matcherMark); ok {
			kind, s, _ := strings.Cut(rest, ":")
			is = map[string]string{kind: s}
		} else if strings.ContainsRune(v, 0) {
			panic(fmt.Sprintf("ui: GetAttr %q: a value holds no NUL", v))
		}
		spec.Is = append(spec.Is, is)
	}
	return spec.target()
}

func (s attrSpec) target() Target {
	j, err := marshal(s)
	if err != nil {
		panic(err)
	}
	return Target(attrTarget + string(j))
}

// Prefix is a GetAttr value matching any value that starts with s.
//
// Example:
//
//	<button onClick={ui.JS.Hide(ui.GetAttr("id", ui.Prefix("step-")))}>Hide steps</button>
func Prefix(s string) string { return matcher("prefix", s) }

// Suffix is a GetAttr value matching any value that ends with s.
//
// Example:
//
//	<button onClick={ui.JS.Show(ui.GetAttr("href", ui.Suffix(".pdf")))}>Show PDFs</button>
func Suffix(s string) string { return matcher("suffix", s) }

// Contains is a GetAttr value matching any value that holds s.
//
// Example:
//
//	<button onClick={ui.JS.AddClass(ui.GetAttr("title", ui.Contains("draft")), "italic")}>Mark drafts</button>
func Contains(s string) string { return matcher("contains", s) }

// Word is a GetAttr value matching any space-separated list of words that
// has s among them, as class lists are.
//
// Example:
//
//	<button onClick={ui.JS.Hide(ui.GetAttr("data-tags", ui.Word("old")))}>Hide old</button>
func Word(s string) string { return matcher("word", s) }

// Page widens a GetAttr target from the component instance to the whole
// page. Panics on any other target.
//
// Example:
//
//	<button onClick={ui.JS.Hide(ui.GetAttr("role", "alert").Page())}>Dismiss all</button>
func (t Target) Page() Target {
	j, ok := strings.CutPrefix(string(t), attrTarget)
	if !ok {
		panic("ui: Page widens a GetAttr target, not " + t.String())
	}
	var s attrSpec
	if err := json.Unmarshal([]byte(j), &s); err != nil {
		panic(err)
	}
	s.Page = true
	return s.target()
}

// String is the target as its JSON shows it.
func (t Target) String() string {
	j, err := t.MarshalJSON()
	if err != nil {
		return string(t)
	}
	return string(j)
}

func (t Target) MarshalJSON() ([]byte, error) {
	s := string(t)
	if j, ok := strings.CutPrefix(s, attrTarget); ok {
		return []byte(`{"attr":` + j + `}`), nil
	}
	for _, k := range [...]struct{ prefix, key string }{{refTarget, "ref"}, {selsTarget, "sel"}, {closestTarget, "closest"}, {innerTarget, "inner"}} {
		v, ok := strings.CutPrefix(s, k.prefix)
		if !ok {
			continue
		}
		if parts := strings.Split(v, "\x00"); len(parts) > 1 || k.prefix == selsTarget {
			return marshal(map[string][]string{k.key: parts})
		}
		return marshal(map[string]string{k.key: v})
	}
	return marshal(map[string]string{"sel": s})
}

// Condition is a test for If, ElseIf and When, made from a target:
// t.Checked(), t.Value(), t.Value().Eq(v), t.Attr(name), t.Is(css) or
// t.Exists(), or conditions joined with And, Or, Not, All and Any. It is
// read in the browser when it is reached, not when the chain is built.
//
// A read of a target that finds several elements holds when every one of
// them passes it, or with Some when at least one does; a target that finds
// none fails every read but Exists.
//
// Example:
//
//	<input type="checkbox" ref="all" onChange={ui.JS.If(ui.Ref("all").Checked()).Show(ui.Ref("bulk")).Else().Hide(ui.Ref("bulk")).End()} />
type Condition struct {
	to   Target
	key  string
	val  any
	some bool
	op   string // "and", "or" or "not" for a joined condition
	of   []Condition
}

// ValueCondition is t.Value(): it holds when the target's value isn't
// empty, and Eq compares it. As an argument of Call it is the value itself.
type ValueCondition struct{ c Condition }

// Checked holds when the target is a checked checkbox or radio button. As
// an argument of Call it is true or false.
//
// Example:
//
//	<input type="checkbox" ref="all" onChange={ui.JS.If(ui.Ref("all").Checked()).Show(ui.Ref("bulk")).Else().Hide(ui.Ref("bulk")).End()} />
func (t Target) Checked() Condition { return Condition{to: t, key: "checked", val: true} }

// Value holds when the target's value isn't empty; .Eq(v) compares it. As
// an argument of Call it is the value itself, read when the step runs.
//
// Example:
//
//	<input ref="title" onInput={ui.JS.If(ui.Ref("title").Value()).RemoveAttr(ui.Ref("save"), "disabled").Else().SetAttr(ui.Ref("save"), "disabled", "").End()} />
func (t Target) Value() ValueCondition {
	return ValueCondition{Condition{to: t, key: "value", val: true}}
}

func (c ValueCondition) MarshalJSON() ([]byte, error) { return c.c.MarshalJSON() }

// Eq holds when the target's value is exactly v.
//
// Example:
//
//	<select ref="kind" onChange={ui.JS.If(ui.Ref("kind").Value().Eq("other")).Show(ui.Ref("other")).Else().Hide(ui.Ref("other")).End()}>…</select>
func (c ValueCondition) Eq(v string) Condition {
	return Condition{to: c.c.to, key: "value_eq", val: v, some: c.c.some}
}

// Attr holds when the target has the attribute name, whatever its value. As
// an argument of Call it is the attribute's value, or null.
//
// Example:
//
//	<button onClick={ui.JS.If(ui.Ref("menu").Attr("hidden")).Show(ui.Ref("menu")).Else().Hide(ui.Ref("menu")).End()}>Menu</button>
func (t Target) Attr(name string) Condition { return Condition{to: t, key: "attr", val: name} }

// Is holds when the target matches a CSS selector.
//
// Example:
//
//	<button onClick={ui.JS.If(ui.This.Is(".active")).Push(c.Unfollow).Else().Push(c.Follow).End()}>Follow</button>
func (t Target) Is(css string) Condition { return Condition{to: t, key: "is", val: css} }

// Exists holds when the target finds an element at all.
//
// Example:
//
//	<button onClick={ui.JS.If(ui.Sel("#cart").Exists()).Show("#cart").Else().Navigate("/cart").End()}>Cart</button>
func (t Target) Exists() Condition { return Condition{to: t, key: "exists", val: true} }

// Conditional is what If, ElseIf and When test and what Call reads from an
// element: a Condition or a ValueCondition.
type Conditional interface{ cond() Condition }

func (c Condition) cond() Condition      { return c }
func (c ValueCondition) cond() Condition { return c.c }

// Some makes a read hold when at least one of the elements its target
// finds passes it, rather than every one. Panics on a joined condition.
//
// Example:
//
//	<button onClick={ui.JS.If(ui.Inner("input").Value().Some()).Show(ui.Ref("clear")).End()}>Check</button>
func (c Condition) Some() Condition {
	if c.op != "" {
		panic("ui: Some applies to a read of a target, not to a joined condition")
	}
	c.some = true
	return c
}

// Some holds when at least one of the elements the target finds has a
// value, rather than every one; .Eq still compares.
//
// Example:
//
//	<form onInput={ui.JS.If(ui.GetAttr("name", "q", "tag").Value().Some()).Show(ui.Ref("clear")).Else().Hide(ui.Ref("clear")).End()}>…</form>
func (c ValueCondition) Some() ValueCondition {
	c.c.some = true
	return c
}

// join is a condition of op over conds, flattening those of the same op,
// so a.And(b).And(c) is one list.
func join(op string, conds ...Conditional) Condition {
	j := Condition{op: op}
	for _, c := range conds {
		k := c.cond()
		if k.op == op {
			j.of = append(j.of, k.of...)
		} else {
			j.of = append(j.of, k)
		}
	}
	return j
}

// And holds when c and every one of more hold. Joining nests as written:
// a.And(b).Or(d) holds when a and b hold, or d does.
//
// Example:
//
//	<input ref="email" onInput={ui.JS.If(ui.Ref("email").Value().And(ui.Ref("terms").Checked())).RemoveAttr(ui.Ref("send"), "disabled").End()} />
func (c Condition) And(more ...Conditional) Condition {
	return join("and", append([]Conditional{c}, more...)...)
}

// Or holds when c or one of more holds.
//
// Example:
//
//	<select ref="plan" onChange={ui.JS.If(ui.Ref("plan").Value().Eq("team").Or(ui.Ref("plan").Value().Eq("business"))).Show(ui.Ref("seats")).End()}>…</select>
func (c Condition) Or(more ...Conditional) Condition {
	return join("or", append([]Conditional{c}, more...)...)
}

// Not holds when c doesn't.
//
// Example:
//
//	<button onClick={ui.JS.If(ui.Ref("menu").Attr("hidden").Not()).Hide(ui.Ref("menu")).End()}>Close</button>
func (c Condition) Not() Condition { return Condition{op: "not", of: []Condition{c}} }

// And holds when the target has a value and every one of more holds.
//
// Example:
//
//	<input ref="email" onInput={ui.JS.When(ui.Ref("email").Value().And(ui.Ref("terms").Checked()), ui.JS.RemoveAttr(ui.Ref("send"), "disabled"))} />
func (c ValueCondition) And(more ...Conditional) Condition { return c.c.And(more...) }

// Or holds when the target has a value or one of more holds.
//
// Example:
//
//	<input ref="phone" onInput={ui.JS.When(ui.Ref("phone").Value().Or(ui.Ref("email").Value()), ui.JS.Hide(ui.Ref("contact-error")))} />
func (c ValueCondition) Or(more ...Conditional) Condition { return c.c.Or(more...) }

// Not holds when the target's value is empty.
//
// Example:
//
//	<input ref="title" onInput={ui.JS.When(ui.Ref("title").Value().Not(), ui.JS.SetAttr(ui.Ref("save"), "disabled", ""))} />
func (c ValueCondition) Not() Condition { return c.c.Not() }

// All holds when every one of conds holds; with none, it holds.
//
// Example:
//
//	<input ref="name" onInput={ui.JS.When(ui.All(ui.Ref("name").Value(), ui.Ref("email").Value()), ui.JS.RemoveAttr(ui.Ref("send"), "disabled"))} />
func All(conds ...Conditional) Condition { return join("and", conds...) }

// Any holds when one of conds holds; with none, it doesn't.
//
// Example:
//
//	<input ref="phone" onInput={ui.JS.When(ui.Any(ui.Ref("phone").Value(), ui.Ref("email").Value()), ui.JS.Hide(ui.Ref("contact-error")))} />
func Any(conds ...Conditional) Condition { return join("or", conds...) }

func (c Condition) MarshalJSON() ([]byte, error) {
	switch c.op {
	case "and", "or":
		of := c.of
		if of == nil {
			of = []Condition{}
		}
		return marshal(map[string][]Condition{c.op: of})
	case "not":
		return marshal(map[string]Condition{"not": c.of[0]})
	}
	var b bytes.Buffer
	b.WriteByte('{')
	if c.to != This {
		if err := writeKV(&b, "to", c.to); err != nil {
			return nil, err
		}
		b.WriteByte(',')
	}
	if err := writeKV(&b, c.key, c.val); err != nil {
		return nil, err
	}
	if c.some {
		b.WriteString(`,"some":true`)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// ShowOption changes how Show, Hide, Toggle and Transition work: Display,
// Transition, Time.
type ShowOption jsArg

// Display is the display Show sets, such as "flex" or "grid". Without it,
// Show removes the element's display style, and sets block if the element
// would still be hidden.
//
// Example:
//
//	<button onClick={ui.JS.Show(ui.Ref("dialog"), ui.Display("flex"))}>Edit</button>
func Display(v string) ShowOption { return ShowOption{"display", v} }

// Transition animates Show, Hide or Toggle with CSS classes: during and from
// are added, from is swapped for to on the next frame, and all of them are
// removed once Time (200ms) has passed. Each is a space-separated list of
// classes.
//
// Example:
//
//	<button onClick={ui.JS.Show(ui.Ref("menu"), ui.Transition("transition duration-200", "opacity-0", "opacity-100"))}>Menu</button>
func Transition(during, from, to string) ShowOption {
	return ShowOption{"transition", [3]string{during, from, to}}
}

// Time is how long a transition runs before its classes are removed; 200ms
// unless set.
//
// Example:
//
//	<button onClick={ui.JS.Hide(ui.Ref("toast"), ui.Transition("transition-opacity", "opacity-100", "opacity-0"), ui.Time(300*time.Millisecond))}>Dismiss</button>
func Time(d time.Duration) ShowOption { return ShowOption{"time", d.Milliseconds()} }

// DispatchOption changes the event Dispatch fires: Detail, NoBubble.
type DispatchOption jsArg

// Detail is the dispatched event's detail (event.detail in a listener),
// sent as JSON.
//
// Example:
//
//	<button onClick={ui.JS.Dispatch(ui.This, "pet-picked", ui.Detail(pet.ID))}>Pick</button>
func Detail(v any) DispatchOption { return DispatchOption{"detail", v} }

// NoBubble keeps the dispatched event on its target: it doesn't bubble up
// to the target's ancestors.
//
// Example:
//
//	<button onClick={ui.JS.Dispatch(ui.Ref("chart"), "refresh", ui.NoBubble())}>Refresh</button>
func NoBubble() DispatchOption { return DispatchOption{"bubbles", false} }

// PushOption changes a Push: Value, Read, Cache, Timeout, KeepOnError.
// RowName makes a Push in a stream row call the owner's event name, which a
// host answers by name, in place of the handler's method.
func RowName(name string) PushOption { return func(p *push) { p.row = name } }

// A Push tells its options from its arguments by their type, so they may
// go anywhere among them.
type PushOption func(*push)

// Value sends v to the handler in place of the element's value: its first
// argument. The handler's parameter parses it as it would the element's
// value: a string as is, anything else as its JSON.
//
// Example, for func (c *Pets) Pick(id int):
//
//	<button onClick={ui.JS.Push(c.Pick, ui.Value(pet.ID))}>Pick</button>
func Value(v any) PushOption { return func(p *push) { p.value, p.has = v, true } }

// Read makes a Push a read: an HTTP GET to the page's URL, on a fresh copy
// of the page, rather than a POST (a page that isn't live) or an event on
// the page's socket (a live one). A read takes nothing but its arguments
// and changes nothing, so it can run beside the page's events and, with
// Cache, come from the browser's cache.
//
// Example:
//
//	<select name="country" onChange={ui.JS.Push(c.RegionsOf, ui.This.Value(), ui.Read()).Into("#region")}>…</select>
func Read() PushOption { return func(p *push) { p.read = true } }

// Cache lets the browser keep a read's reply for d and answer the same
// call, the same arguments, from it. It makes the Push a read (Read);
// without it a reply is never kept.
//
// Example:
//
//	<select name="country" onChange={ui.JS.Push(c.RegionsOf, ui.This.Value(), ui.Cache(time.Hour)).Into("#region")}>…</select>
func Cache(d time.Duration) PushOption { return func(p *push) { p.read, p.cache = true, d } }

// IntoOption changes how Into puts a result's markup in its target:
// Append, Prepend for pushed markup; Bare for a component Call.
type IntoOption func(*push)

// Append adds a Node result after the target's content instead of
// replacing it.
//
// Example:
//
//	<button onClick={ui.JS.Push(c.Older, ui.Value(pet.ID), ui.Read()).Into("#posts", ui.Append())}>Load more</button>
func Append() IntoOption { return func(p *push) { p.mode = "append" } }

// Prepend adds a Node result before the target's content instead of
// replacing it.
//
// Example:
//
//	<button onClick={ui.JS.Push(c.Newer, ui.Value(pet.ID), ui.Read()).Into("#posts", ui.Prepend())}>Newer</button>
func Prepend() IntoOption { return func(p *push) { p.mode = "prepend" } }

// LoadError is a read of the message of the push that failed, for the
// steps of its OnError: SetText and SetValue take it.
//
// Example:
//
//	<button onClick={ui.JS.Push(c.Details, ui.Value(pet.ID), ui.Read()).Into("#details").OnError(ui.JS.SetText("#err", ui.LoadError))}>View</button>
var LoadError = ValueCondition{Condition{key: "error", val: true}}

// Result is a read of what the push a Success runs for returned: a scalar's
// text, or a struct's fields. A method given to Success taking one value
// gets it without saying so — its typed result:
//
//	func (c *Docs) Create() (int, error)
//	func (c *Docs) Created(id int)
//
//	<form onSubmit={ui.JS.Push(c.Create).Success(c.Created)}>…</form>
var Result = ValueCondition{Condition{key: "result", val: true}}

type resultHookKey struct{}

// pushResult is what the push x's handler returns.
func pushResult(x *push) resultKind {
	if pm := pushOf(x.fn); pm != nil {
		return pm.result
	}
	if pm, err := handlerShape(x.fn); err == nil {
		return pm.result
	}
	return resNone
}

// Timeout is how long a Push waits for the server's reply before it counts
// as failed and its OnError runs; 10s unless set. A reply that comes later
// is still applied.
//
// Example:
//
//	<button onClick={ui.JS.AddClass(ui.This, "liked").Push(c.Like, ui.Timeout(3*time.Second))}>Like</button>
func Timeout(d time.Duration) PushOption { return func(p *push) { p.timeout = d } }

// KeepOnError keeps a Push's predictions when it fails, instead of taking
// them back; OnError still runs. For a change the user should see either
// way, such as a "not sent" mark.
//
// Example:
//
//	<button onClick={ui.JS.SetText(ui.Ref("status"), "Sending…").Push(c.Send, ui.KeepOnError()).OnError(ui.JS.SetText(ui.Ref("status"), "Not sent"))}>Send</button>
func KeepOnError() PushOption { return func(p *push) { p.keep = true } }

func showArgs(t Target, opts []ShowOption) []jsArg {
	args := []jsArg{to(t)}
	for _, o := range opts {
		args = append(args, jsArg(o))
	}
	return args
}

// AddClass adds CSS classes to target.
//
// Example:
//
//	<button onClick={ui.JS.AddClass(ui.Ref("menu"), "open", "shadow")}>Menu</button>
func (c Commands) AddClass(target Target, names ...string) Commands {
	return c.add("add_class", to(target), jsArg{"names", names})
}

// RemoveClass removes CSS classes from target.
//
// Example:
//
//	<button onClick={ui.JS.RemoveClass(ui.Ref("menu"), "hidden")}>Menu</button>
func (c Commands) RemoveClass(target Target, names ...string) Commands {
	return c.add("remove_class", to(target), jsArg{"names", names})
}

// ToggleClass adds each class target doesn't have, and removes each it has.
//
// Example:
//
//	<button onClick={ui.JS.ToggleClass(ui.Ref("menu"), "hidden")}>Menu</button>
func (c Commands) ToggleClass(target Target, names ...string) Commands {
	return c.add("toggle_class", to(target), jsArg{"names", names})
}

// SetAttr sets target's attribute name to value. A URL attribute's value
// (href, src, action, formaction, xlink:href, poster, data, …) is sanitized
// as an href written in markup is: a javascript: URL, say, becomes
// about:invalid#TemplFailedSanitizationURL. Name may not be an event
// handler attribute (on…) or srcdoc: SetAttr panics on one, and the
// runtime refuses one in commands from elsewhere.
//
// Example:
//
//	<button onClick={ui.JS.SetAttr(ui.This, "aria-pressed", "true")}>Bold</button>
func (c Commands) SetAttr(target Target, name, value string) Commands {
	jsAttrName("SetAttr", name)
	return c.add("set_attr", to(target), jsArg{"name", name}, jsArg{"value", jsAttrValue(name, value)})
}

// RemoveAttr removes target's attribute name, which, as SetAttr's, may not
// be an event handler attribute or srcdoc.
//
// Example:
//
//	<button onClick={ui.JS.RemoveAttr(ui.Ref("save"), "disabled")}>Edit</button>
func (c Commands) RemoveAttr(target Target, name string) Commands {
	jsAttrName("RemoveAttr", name)
	return c.add("remove_attr", to(target), jsArg{"name", name})
}

// ToggleAttr flips target's attribute name between two values: it sets v1,
// or v2 when the attribute already is v1. Name and values are checked and
// sanitized as SetAttr's.
//
// Example:
//
//	<button onClick={ui.JS.ToggleAttr(ui.This, "aria-expanded", "true", "false").Toggle(ui.Ref("menu"))}>Menu</button>
func (c Commands) ToggleAttr(target Target, name, v1, v2 string) Commands {
	jsAttrName("ToggleAttr", name)
	return c.add("toggle_attr", to(target), jsArg{"name", name}, jsArg{"values", [2]string{jsAttrValue(name, v1), jsAttrValue(name, v2)}})
}

// Show makes target visible: it removes its hidden attribute and sets its
// display (see Display). Options: Display, Transition, Time.
//
// Example:
//
//	<button onClick={ui.JS.Show(ui.Ref("dialog"))}>Edit</button>
func (c Commands) Show(target Target, opts ...ShowOption) Commands {
	return c.add("show", showArgs(target, opts)...)
}

// Hide hides target (display: none). Options: Transition, Time.
//
// Example:
//
//	<button onClick={ui.JS.Hide(ui.Ref("dialog"))}>Close</button>
func (c Commands) Hide(target Target, opts ...ShowOption) Commands {
	return c.add("hide", showArgs(target, opts)...)
}

// Remove removes target from the page. Ahead of a Push, or in its Before,
// it is a prediction as the chain's other changes are: the runtime keeps
// the removed elements and their places until the push settles, drops
// them when it succeeds, and puts them back when it fails (an error, a
// guard refusing it, no reply in time, a lost connection) before its
// Error runs, unless KeepOnError. Anywhere else, returned by a handler or
// pushed with PushJS among them, it is a plain removal. Either way a
// render of a live page that shows the element as before leaves it
// removed: an element the server renders differently, or renders after the
// push it predicted for has succeeded, is the server's again. The runtime
// knows a rendered element again by its key, else its id, else its markup.
//
// Example:
//
//	<button onClick={ui.JS.Push(c.Remove).Before(ui.JS.Remove(ui.Closest("tr"))).Error(ui.JS.Reload())}>Delete</button>
func (c Commands) Remove(target Target) Commands { return c.add("remove", to(target)) }

// Toggle shows target when it is hidden, and hides it otherwise. Options:
// Display, Transition, Time.
//
// Example:
//
//	<button onClick={ui.JS.Toggle(ui.Ref("menu"))}>Menu</button>
func (c Commands) Toggle(target Target, opts ...ShowOption) Commands {
	return c.add("toggle", showArgs(target, opts)...)
}

// Transition runs a class transition on target without showing or hiding
// it: during and from are added, from is swapped for to on the next frame,
// and all are removed after Time (200ms).
//
// Example:
//
//	<button onClick={ui.JS.Transition(ui.Ref("cart"), "transition duration-300", "scale-110", "scale-100")}>Add to cart</button>
func (c Commands) Transition(target Target, during, from, to string, opts ...ShowOption) Commands {
	return c.add("transition", showArgs(target, append([]ShowOption{Transition(during, from, to)}, opts...))...)
}

// Focus moves the keyboard focus to target.
//
// Example:
//
//	<button onClick={ui.JS.Show(ui.Ref("search")).Focus(ui.Ref("search"))}>Search</button>
func (c Commands) Focus(target Target) Commands { return c.add("focus", to(target)) }

// FocusFirst focuses the first focusable element inside target, such as a
// dialog's first field.
//
// Example:
//
//	<button onClick={ui.JS.Show(ui.Ref("dialog")).FocusFirst(ui.Ref("dialog"))}>Edit</button>
func (c Commands) FocusFirst(target Target) Commands { return c.add("focus_first", to(target)) }

// PushFocus remembers an element for PopFocus to focus again: target, or
// with none the element that has the focus now. Use it before opening a
// dialog, so closing it gives the focus back.
//
// Example:
//
//	<button onClick={ui.JS.PushFocus().Show(ui.Ref("dialog")).FocusFirst(ui.Ref("dialog"))}>Edit</button>
func (c Commands) PushFocus(target ...Target) Commands {
	if len(target) == 0 {
		return c.add("push_focus")
	}
	return c.add("push_focus", to(target[0]))
}

// PopFocus focuses the element the last PushFocus remembered, and forgets
// it.
//
// Example:
//
//	<button onClick={ui.JS.Hide(ui.Ref("dialog")).PopFocus()}>Cancel</button>
func (c Commands) PopFocus() Commands { return c.add("pop_focus") }

// Dispatch fires a CustomEvent named event on target, for the page's
// scripts to listen to. It bubbles unless NoBubble; Detail sets its detail.
//
// Example:
//
//	<button onClick={ui.JS.Dispatch(ui.This, "pet-picked", ui.Detail(pet.ID))}>Pick</button>
func (c Commands) Dispatch(target Target, event string, opts ...DispatchOption) Commands {
	args := []jsArg{to(target), {"event", event}, {"bubbles", true}}
	for _, o := range opts {
		if o.key == "bubbles" {
			args[2] = jsArg(o)
		} else {
			args = append(args, jsArg(o))
		}
	}
	return c.add("dispatch", args...)
}

// Exec runs the commands held in target's attribute attr: another
// element's chain, rendered as data-vk-js-<event>, or a JSON list of
// commands. Inside them, This is target.
//
// Example: Escape runs the Cancel button's click.
//
//	<div ref="dialog" onKeyDown={ui.JS.Key("Escape").Exec(ui.Ref("cancel"), "data-vk-js-click")}>
//		<button ref="cancel" onClick={ui.JS.Hide(ui.Ref("dialog")).PopFocus()}>Cancel</button>
//	</div>
func (c Commands) Exec(target Target, attr string) Commands {
	return c.add("exec", to(target), jsArg{"attr", attr})
}

// Push calls handler on the server: a method of the page or of a
// component on it, or on a live page any handler (a closure, a func prop).
// Where it runs follows from the page:
//
//   - on a live page, on its instance over the page's socket, as
//     onClick={handler} would: it reads and changes the fields, and the
//     page renders again;
//   - on a page that isn't live, or with Read on any page, on a fresh copy
//     of the page over HTTP to the page's own URL (a POST carrying the
//     CSRF token, a GET with Read): its path and query fields bound, its
//     dependencies injected, the page's guards and the app's middleware
//     run but not its Load. Only methods vuka's compiler registered for a
//     step (RegisterPush) can be called so.
//
// args fill the handler's parameters in order — those that aren't a
// context.Context (first) or pointers and interfaces (injected): Go values
// from the render, or element reads made when the event fires
// (ui.This.Value(), ui.Sel("#qty").Value(), ui.This.Checked()). A read's
// text converts to the parameter's type; one that won't fails the push.
// With no argument for a handler taking one value, it gets the element's
// value; one struct parameter given no argument gets the enclosing form's
// fields, by their form names. Options (Read, Cache, Value, Timeout,
// KeepOnError) may go anywhere among args.
//
// What the handler returns besides an error goes Into a target — the
// element itself unless Into names another: []Option (grouped by each
// option's Group) replace a select's options; a Node its content (Append, Prepend add
// instead); a string, number, bool or time.Time a field's value, or
// another element's text; a struct fills the controls of its fields' names
// inside the target; Commands run. On a live page, what a push put in a
// place stays until the server renders that place differently.
//
// The steps before it, since the chain's start or the previous Push, are
// its predictions: they show at once and are taken back if the push fails.
// Before, Success, Error, After and Timeout after it apply to it; steps
// after it run at once, not after its reply. A later push into
// a target wins over an earlier one still on its way.
//
// Example:
//
//	<input name="q" onInput={ui.JS.Debounce(150*time.Millisecond).Push(c.Search)} />
//	<select name="country" onChange={ui.JS.Push(c.RegionsOf, ui.This.Value(), ui.Read()).Into("#region")}>…</select>
//	<button onClick={ui.JS.Push(c.Details, ui.Value(pet.ID), ui.Read()).Into("#details")}>View</button>
func (c Commands) Push(handler any, args ...any) Commands {
	p := &push{fn: handler}
	for _, a := range args {
		switch o := a.(type) {
		case PushOption:
			o(p)
		case IntoOption:
			panic("ui: JS Push takes ui.Append and ui.Prepend in Into, not among its arguments")
		default:
			p.args = append(p.args, a)
		}
	}
	return c.add("push", jsArg{"h", p})
}

// Into puts the result of the last Push before it into target instead of
// the element the event is on; opts (Append, Prepend) add a Node result to
// target's content instead of replacing it. Panics with no Push before it.
//
// Example:
//
//	<button onClick={ui.JS.Push(c.Older, ui.Value(pet.ID), ui.Read()).Into("#posts", ui.Append())}>Load more</button>
func (c Commands) Into(target Target, opts ...IntoOption) Commands {
	return c.withPush("Into", func(p *push) {
		t := target
		p.into = &t
		for _, o := range opts {
			o(p)
		}
	})
}

// Before runs a in the browser before the last Push before it is sent;
// when a stops — a declined Confirm, an If whose branch doesn't reach its
// end — the push isn't sent and none of its hooks run. What a changes is
// the push's prediction, as the steps written before the Push are. Panics
// with no Push before it.
//
// A hook is a ui.Action: a chain of commands, or a method of the page or
// a closure, pushed as Push(a) would push it. Given twice, a hook runs
// both, in the order given.
//
// Example:
//
//	<button onClick={ui.JS.Push(c.Remove).Before(ui.JS.Confirm("Delete this order?"))}>Delete</button>
func (c Commands) Before(a Action) Commands {
	ch := actionChain("Before", a)
	return c.withPush("Before", func(p *push) { p.before = joinHook(p.before, ch) })
}

// Success runs a when the last Push before it succeeds: the reply carries
// no error, and has been applied. Its predictions stay, unless the server
// renders something else. OnSuccess is the same. Panics with no Push
// before it.
//
// Example:
//
//	<button onClick={ui.JS.Push(c.Save).Success(ui.JS.Show(ui.Ref("saved")))}>Save</button>
func (c Commands) Success(a Action) Commands {
	ch := actionChain("Success", a)
	return c.withPush("Success", func(p *push) { p.onOK = joinHook(p.onOK, ch) })
}

// OnSuccess is Success.
func (c Commands) OnSuccess(a Action) Commands {
	ch := actionChain("OnSuccess", a)
	return c.withPush("OnSuccess", func(p *push) { p.onOK = joinHook(p.onOK, ch) })
}

// Error runs a when the last Push before it fails: its handler returns an
// error, the server refuses the event, or no reply comes in time (see
// Timeout); ui.LoadError reads the message in it. That Push's predictions
// are taken back first, unless KeepOnError, except where the server has
// rendered a new value since. OnError is the same. Panics with no Push
// before it.
//
// Example: a like shown at once, taken back if it fails.
//
//	<button onClick={ui.JS.AddClass(ui.This, "liked").Push(c.Like).Error(ui.JS.Show(ui.Ref("like-error")))}>Like</button>
//	<p ref="like-error" style="display: none">Couldn't like</p>
func (c Commands) Error(a Action) Commands {
	ch := actionChain("Error", a)
	return c.withPush("Error", func(p *push) { p.onErr = joinHook(p.onErr, ch) })
}

// OnError is Error.
func (c Commands) OnError(a Action) Commands {
	ch := actionChain("OnError", a)
	return c.withPush("OnError", func(p *push) { p.onErr = joinHook(p.onErr, ch) })
}

// After runs a once the last Push before it has settled, after its
// Success or Error: a finally. It runs when a hook before it fails too,
// and not when Before stopped the push. Panics with no Push before it.
//
// Example:
//
//	<button onClick={ui.JS.PushFocus().Push(c.Archive).After(ui.JS.PopFocus())}>Archive</button>
func (c Commands) After(a Action) Commands {
	ch := actionChain("After", a)
	return c.withPush("After", func(p *push) { p.after = joinHook(p.after, ch) })
}

// actionChain is what a hook runs for a: its commands, or a push of a
// method or closure.
func actionChain(step string, a Action) Commands {
	if eh, ok := a.(EventHandler); ok {
		a = eh.Fn
	}
	if ch, ok := a.(JSChain); ok {
		return ch.jsChain()
	}
	if v := reflect.ValueOf(a); v.Kind() == reflect.Func && !v.IsNil() {
		return JS.Push(a)
	}
	panic(fmt.Sprintf("ui: JS %s takes a ui.Action — a chain of commands, a method or a closure — not %T", step, a))
}

// joinHook is a hook with ch's steps after its own.
func joinHook(h *Commands, ch Commands) *Commands {
	if h != nil {
		ch = h.Then(ch)
	}
	return &ch
}

// Timeout is how long the last Push before it waits for its reply before
// it fails; 10s unless set. The same as Push's ui.Timeout option. Panics
// with no Push before it.
//
// Example:
//
//	<button onClick={ui.JS.AddClass(ui.This, "liked").Push(c.Like).Timeout(3*time.Second)}>Like</button>
func (c Commands) Timeout(d time.Duration) Commands {
	return c.withPush("Timeout", func(p *push) { p.timeout = d })
}

// withPush is the chain with its last Push (or Options) changed by f, a
// copy of it.
func (c Commands) withPush(step string, f func(*push)) Commands {
	for i := len(c.ops) - 1; i >= 0; i-- {
		if c.ops[i].name != "push" && c.ops[i].name != "open" {
			continue
		}
		if c.ops[i].name == "open" && (step == "Into" || step == "KeepOnError") {
			panic("ui: JS " + step + " after a Call: it applies to a Push; a Call opens its component in the overlay host")
		}
		args := slices.Clone(c.ops[i].args)
		for j, a := range args {
			if x, ok := a.val.(*push); ok {
				p := *x
				f(&p)
				args[j] = jsArg{a.key, &p}
			}
		}
		ops := slices.Clone(c.ops)
		ops[i] = jsOp{name: c.ops[i].name, args: args}
		return Commands{ops}
	}
	panic("ui: JS " + step + " without a Push or Call before it")
}

// Options loads the options of target, a select, from handler: a method
// of the page or of a component on it, called with args — values, or
// element reads such as ui.This.Value(), made when the step runs. It is
// Push(handler, args…, Read()).Into(target): a read over HTTP to the
// page's own URL, so it needs no connection and leaves a live page's
// state alone.
//
//	func (p *Checkout) CitiesOf(ctx context.Context, country string, geo *Geo) ([]ui.Option, error)
//
// The method returns []Option — an option's Group puts it in an
// <optgroup> — and maybe an error. The reply replaces target's options — a leading option whose
// value is "" (a placeholder) stays — and keeps the value if it is still
// offered, else clears it; then target fires change, so a select loading
// another's options from its own chains on. A failure (the method's error,
// a reply that doesn't come in time) runs OnError after it, else is logged
// and leaves the options as they were.
//
// Example:
//
//	<select name="country" onChange={ui.JS.Options(ui.Sel("#city"), c.CitiesOf, ui.This.Value())}>…</select>
//	<select name="country" onChange={ui.JS.Options(ui.Ref("city"), c.CitiesOf, ui.This.Value()).OnError(ui.JS.Show(ui.Ref("cities-error")))}>…</select>
func (c Commands) Options(target Target, handler any, args ...any) Commands {
	p := &push{fn: handler, options: true, read: true, into: &target}
	for _, a := range args {
		if o, ok := a.(PushOption); ok {
			o(p)
			continue
		}
		p.args = append(p.args, a)
	}
	return c.add("push", jsArg{"h", p})
}

// Call runs a JavaScript function of the page, or opens a component.
//
// Given a name, it calls a function: one registered with
// vuka.register(name, fn), else a dotted path on window ("Chart.refresh").
// The function gets a context (ctx.el, ctx.event, ctx.root), then args:
// JSON values, or element reads such as ui.Ref("q").Value(), made when the
// step runs. The chain waits for a returned promise. Returning false stops
// the chain; a throw stops it too, and fails the Push it predicts for. Call
// panics unless name is an identifier or a dotted path of them.
//
// Given a component — a value of a type vuka's compiler registered because
// a Call names it (RegisterCall) — it opens the component in the page's
// overlay host: the step carries the component's name and props, signed
// for the page's session, and the server mounts and renders it there. Its
// presentation is its root element's (a <ui.Dialog>), else a dialog frame.
// Its props are JSON values, element reads (in a prop of type any) made
// when the step runs, and ui.Action props, which run where the page that
// opened it runs them; a ui.Node prop can't be sent. args are CallOptions.
// Before, Success, Error and After after it apply to it as to a Push:
// Success runs once the component is on screen, Error when its Mount
// fails or the call is refused; Closed once it closes. The component's
// Mount must still check that the visitor may see what it shows.
//
// Example:
//
//	<button onClick={ui.JS.Call("confetti", 120)}>Celebrate</button>
//	<input ref="q" onInput={ui.JS.Debounce(200*time.Millisecond).Call("Search.preview", ui.Ref("q").Value())} />
//	<button onClick={ui.JS.Call(PetEditor{ID: pet.ID, OnSave: ui.JS.Show(ui.Ref("saved"))})}>Edit</button>
func (c Commands) Call(target any, args ...any) Commands {
	return c.callOn(This, target, args)
}

func (c Commands) callOn(t Target, target any, args []any) Commands {
	name, ok := target.(string)
	if !ok {
		if t != This {
			panic("ui: JS On(…).Call takes a function's name: a component opens in the overlay host, not on a target")
		}
		return c.add("open", jsArg{"h", newCallStep(target, args)})
	}
	if !fnName.MatchString(name) {
		panic(fmt.Sprintf("ui: JS Call %q: not a function name or a dotted path of them", name))
	}
	for _, a := range args {
		if _, ok := a.(CallOption); ok {
			panic(fmt.Sprintf("ui: JS Call %q: a CallOption goes with a component, not a function's name", name))
		}
	}
	op := []jsArg{{"fn", name}, to(t)}
	if len(args) > 0 {
		op = append(op, jsArg{"args", callArgs(slices.Clone(args))})
	}
	return c.add("call", op...)
}

// Closed runs a once the component the last Call before it opened has
// closed: by ui.Close or JS.Close, the dialog's own close, Escape, or the
// page leaving. It runs in the page, where the Call ran. Panics unless the
// last Push or Call before it is a component's Call.
//
// Example:
//
//	<button onClick={ui.JS.Call(PetEditor{ID: pet.ID}).Success(ui.JS.Hide(ui.Ref("saved"))).Closed(ui.JS.Focus(ui.This))}>Edit</button>
func (c Commands) Closed(a Action) Commands {
	ch := actionChain("Closed", a)
	return c.withPush("Closed", func(p *push) {
		if p.call == nil {
			panic("ui: JS Closed after a Push: it applies to a component's Call")
		}
		p.closed = joinHook(p.closed, ch)
	})
}

// Close closes the component opened with Call that the element the event
// is on belongs to, the nearest around it (or, outside one, the <dialog>
// around it). Closing a component destroys its instance. ui.Close closes
// it from the server.
//
// Example:
//
//	<button onClick={ui.JS.Close()}>Cancel</button>
func (c Commands) Close() Commands { return c.add("close") }

var fnName = regexp.MustCompile(`^[A-Za-z_$][\w$]*(\.[A-Za-z_$][\w$]*)*$`)

// Debounce waits until the events have stopped for d, then runs the steps
// after it. Only the steps after it wait; the steps before it run on every
// event.
//
// Example: search once the user pauses typing.
//
//	<input name="q" onInput={ui.JS.Debounce(150*time.Millisecond).Push(c.Search)} />
func (c Commands) Debounce(d time.Duration) Commands {
	return c.add("debounce", jsArg{"ms", d.Milliseconds()})
}

// Throttle runs the steps after it at most once every d; for input events
// the last one still runs when the time is up. The steps before it run on
// every event.
//
// Example:
//
//	<input type="range" name="volume" onInput={ui.JS.Throttle(100*time.Millisecond).Push(c.SetVolume)} />
func (c Commands) Throttle(d time.Duration) Commands {
	return c.add("throttle", jsArg{"ms", d.Milliseconds()})
}

// Key stops the chain unless the event is a press of one of keys, named as
// KeyboardEvent.key names them: "Enter", "Escape", "a". A key may name the
// modifiers held with it, joined by +: "ctrl+Enter", "shift+alt+Tab"
// (ctrl, shift, alt, meta); others held don't count. Put it first: the
// steps before it run on every key.
//
// Example:
//
//	<div ref="dialog" onKeyDown={ui.JS.Key("Escape").Hide(ui.Ref("dialog"))}>…</div>
//	<textarea onKeyDown={ui.JS.Key("ctrl+Enter").Push(c.Send)}></textarea>
func (c Commands) Key(keys ...string) Commands { return c.add("key", jsArg{"keys", keys}) }

// Prevent keeps the browser from doing what the event would: following a
// link, submitting a form, typing a key (Event.preventDefault).
//
// Example:
//
//	<a href="/orders" onClick={ui.JS.Prevent().Show(ui.Ref("menu"))}>Orders</a>
func (c Commands) Prevent() Commands { return c.add("prevent") }

// Stop keeps the event from reaching the elements around this one once
// its own listeners have run (Event.stopPropagation): an on… attribute of
// an ancestor doesn't handle it.
//
// Example:
//
//	<li onClick={ui.JS.Push(c.Pick, ui.Value(pet.ID))}><button onClick={ui.JS.Stop().Push(func() { c.Delete(pet.ID) })}>Delete</button></li>
func (c Commands) Stop() Commands { return c.add("stop") }

// Once runs the steps after it the first time the event fires on the
// element only; later events run the steps before it alone.
//
// Example:
//
//	<button onClick={ui.JS.Once().Push(c.Follow)}>Follow</button>
func (c Commands) Once() Commands { return c.add("once") }

// Optimistic makes the chain's state writes after it predictions of its
// pushes: each push that fails puts back the states the chain wrote
// before it, in the reverse order of the writes, before its error shows.
// Without it a failed push leaves the states as written. An on…
// attribute's .optimistic modifier is the step first:
// onClick.optimistic={liked = !liked; Like()}.
//
// Given effects, it also declares the next push's effects on the props of
// the client component around the element (see Effect): shown at once,
// over the props the server last rendered, until the push settles; a push
// that fails drops them, and the server's props always win:
// ui.JS.Optimistic(ui.Prop("Count").Add(1)).Push(p.Like).
//
// Example:
//
//	<button onClick={ui.JS.Optimistic().Set(liked, true).Push(c.Like)}>♥</button>
func (c Commands) Optimistic(effects ...Effect) Commands {
	if len(effects) == 0 {
		return c.add("optimistic")
	}
	return c.add("optimistic", jsArg{"fx", effects})
}

// Then is the chain with chain's steps after its own.
//
// Example:
//
//	<button onClick={ui.JS.Prevent().Then(ui.JS.Show(ui.Ref("dialog")).FocusFirst(ui.Ref("dialog")))}>Edit</button>
func (c Commands) Then(chain JSChain) Commands {
	return Commands{append(slices.Clip(c.ops), chain.jsChain().ops...)}
}

// Confirm asks msg, and stops the chain unless the user accepts: in a
// ConfirmBox where the runtime has an overlay host (the page renders a Call
// or a Confirm), else, and with NativeConfirm, in the browser's own
// confirm dialog. A styled one waits for the answer, so the browser's is
// kept for a submit, a link and an element whose event the server takes as
// well.
//
// Example:
//
//	<button onClick={ui.JS.Confirm("Delete " + pet.Name + "?").Push(func() { c.Delete(pet.ID) })}>Delete</button>
func (c Commands) Confirm(msg string, opts ...ConfirmOption) Commands {
	args := []jsArg{{"msg", msg}}
	for _, o := range opts {
		if o.native {
			args = append(args, jsArg{"native", true})
		}
	}
	return c.add("confirm", args...)
}

// A ConfirmOption is how Confirm asks.
type ConfirmOption struct{ native bool }

// NativeConfirm makes Confirm ask in the browser's own confirm dialog,
// not a ConfirmBox.
func NativeConfirm() ConfirmOption { return ConfirmOption{native: true} }

// If runs the steps after it, up to its ElseIf, Else or End, only when cond
// holds; cond is read when the If is reached. Ifs nest. Without End, the
// branch runs to the end of the chain.
//
// Example:
//
//	<input type="checkbox" ref="all" onChange={ui.JS.If(ui.Ref("all").Checked()).Show(ui.Ref("bulk")).Else().Hide(ui.Ref("bulk")).End()} />
func (c Commands) If(cond Conditional) Commands {
	return c.add("if", jsArg{"cond", cond.cond()})
}

// ElseIf is another branch of the open If: its steps run when no branch
// before it ran and cond holds. Panics with no open If, or after its Else.
//
// Example:
//
//	<select ref="plan" onChange={ui.JS.If(ui.Ref("plan").Value().Eq("team")).Show(ui.Ref("seats")).ElseIf(ui.Ref("plan").Value().Eq("free")).Hide(ui.Ref("seats")).End()}>…</select>
func (c Commands) ElseIf(cond Conditional) Commands {
	c.branch("ElseIf")
	return c.add("else_if", jsArg{"cond", cond.cond()})
}

// Else is the open If's last branch: its steps run when no branch before it
// ran. Panics with no open If, or after another Else.
//
// Right after a When, Else(chain) is that When's other branch: chain runs
// when the condition doesn't hold, and no End is needed.
//
// Example:
//
//	<input type="checkbox" ref="all" onChange={ui.JS.If(ui.Ref("all").Checked()).Show(ui.Ref("bulk")).Else().Hide(ui.Ref("bulk")).End()} />
//	<input type="checkbox" ref="all" onChange={ui.JS.When(ui.Ref("all").Checked(), ui.JS.Show(ui.Ref("bulk"))).Else(ui.JS.Hide(ui.Ref("bulk")))} />
func (c Commands) Else(chain ...JSChain) Commands {
	switch len(chain) {
	case 0:
		c.branch("Else")
		return c.add("else")
	case 1:
	default:
		panic("ui: JS Else takes one chain at most")
	}
	n := len(c.ops)
	if n == 0 || c.ops[n-1].when != 1 {
		panic("ui: JS Else(chain) goes right after a When, once")
	}
	ops := append(slices.Clone(c.ops[:n-1]), jsOp{name: "else"})
	ops = append(ops, closed(chain[0].jsChain().ops)...)
	return Commands{append(ops, jsOp{name: "end", when: 2})}
}

// When runs chain only when cond holds, read when the step is reached; the
// steps after it run either way. Else(chain) right after it gives the
// other branch. It needs no End: an If whose branch is chain.
//
// Example:
//
//	<input ref="title" onInput={ui.JS.When(ui.Ref("title").Value(), ui.JS.RemoveAttr(ui.Ref("save"), "disabled")).Else(ui.JS.SetAttr(ui.Ref("save"), "disabled", ""))} />
func (c Commands) When(cond Conditional, chain JSChain) Commands {
	ops := append(slices.Clone(c.ops), jsOp{name: "if", args: []jsArg{{"cond", cond.cond()}}})
	ops = append(ops, closed(chain.jsChain().ops)...)
	return Commands{append(ops, jsOp{name: "end", when: 1})}
}

// closed is ops with an End for each If they leave open, so a chain put in
// a branch can't take over the branch's End.
func closed(ops []jsOp) []jsOp {
	open := 0
	for _, o := range ops {
		switch o.name {
		case "if":
			open++
		case "end":
			open--
		}
	}
	out := slices.Clone(ops)
	if n := len(out); n > 0 && out[n-1].when != 0 {
		out[n-1].when = 0 // a When ending the inner chain takes no Else from outside it
	}
	for ; open > 0; open-- {
		out = append(out, jsOp{name: "end"})
	}
	return out
}

// End closes the open If: the steps after it run whichever branch ran.
// Panics with no open If.
//
// Example: the Push runs whether the box was checked or not.
//
//	<input type="checkbox" ref="done" onChange={ui.JS.If(ui.Ref("done").Checked()).AddClass(ui.Closest("li"), "line-through").Else().RemoveClass(ui.Closest("li"), "line-through").End().Push(c.ToggleDone)} />
func (c Commands) End() Commands {
	c.branch("End")
	return c.add("end")
}

// branch panics unless an If is open for step: one with no End, and no Else
// unless step is End.
func (c Commands) branch(step string) {
	var open []bool // per open If: whether it had its Else
	for _, o := range c.ops {
		switch o.name {
		case "if":
			open = append(open, false)
		case "else":
			open[len(open)-1] = true
		case "end":
			open = open[:len(open)-1]
		}
	}
	switch {
	case len(open) == 0:
		panic("ui: JS " + step + " without an If before it")
	case open[len(open)-1] && step != "End":
		panic("ui: JS " + step + " after an Else; an If has one Else, last")
	}
}

// BusyArg is what Busy takes: the targets to mark busy, and ui.Timeout.
type BusyArg interface{ busyArg() }

func (Target) busyArg()     {}
func (PushOption) busyArg() {}

// Busy marks target busy — This when none is given — while what the event
// started is under way: a form posting, a Push waiting for its reply.
//
// It sets aria-busy="true" on the target; makes the inputs, textareas and
// selects inside it readonly (never disabled, so their values are still
// submitted); gives its buttons and links aria-disabled="true" and
// tabindex="-1"; and ignores further clicks and submits on it, so a form
// can't be sent twice. Style it with Tailwind's aria-busy: variants, or
// group-aria-busy: inside an element with class="group".
//
// It is undone, each attribute put back as it was, by the reply to a Push
// of the same chain (success or failure, before OnSuccess or OnError run),
// by ui.Timeout(d), or when the browser shows the page again from its
// back/forward cache. A plain form post that loads the next page needs
// none of them.
//
// Example:
//
//	<form method="post" class="group" onSubmit={ui.JS.Busy()}><input name="username" /><button class="group-aria-busy:opacity-50">Sign in</button></form>
//	<button onClick={ui.JS.Busy(ui.Ref("form"), ui.Timeout(5*time.Second)).Push(c.Save)}>Save</button>
func (c Commands) Busy(args ...BusyArg) Commands {
	var ts []Target
	var ms int64
	for _, a := range args {
		switch a := a.(type) {
		case Target:
			ts = append(ts, a)
		case PushOption:
			var p push
			a(&p)
			if p.has || p.keep || p.timeout <= 0 {
				panic("ui: JS Busy takes targets and ui.Timeout, no other option")
			}
			ms = p.timeout.Milliseconds()
		}
	}
	if len(ts) == 0 {
		ts = []Target{This}
	}
	for _, t := range ts {
		op := []jsArg{to(t)}
		if ms > 0 {
			op = append(op, jsArg{"timeout", ms})
		}
		c = c.add("busy", op...)
	}
	return c
}

// Copy copies target's value (an input, textarea or select), or else its
// text, to the clipboard.
//
// Example:
//
//	<input ref="token" value={key.Token} readonly />
//	<button onClick={ui.JS.Copy(ui.Ref("token")).AddClass(ui.This, "copied")}>Copy</button>
func (c Commands) Copy(target Target) Commands { return c.add("copy", to(target)) }

// CopyText copies text to the clipboard.
//
// Example:
//
//	<button onClick={ui.JS.CopyText(post.URL)}>Copy link</button>
func (c Commands) CopyText(text string) Commands { return c.add("copy_text", jsArg{"text", text}) }

// ScrollTo scrolls the page until target is in view.
//
// Example:
//
//	<button onClick={ui.JS.ScrollTo(ui.Ref("comments"))}>Comments</button>
func (c Commands) ScrollTo(target Target) Commands { return c.add("scroll_to", to(target)) }

// SetValue sets a form field's value and fires input and change on it, so
// its own on… attributes run. The value is a string, a bool (a checkbox's
// checked state; "true" checks one too), or a read of another element,
// made when the step runs: ui.Sel("#bill-city").Value(), ui.This.Checked().
// A select takes the option of that value, a radio or checkbox is checked
// when the value is true (or its own value).
//
// Example:
//
//	<button onClick={ui.JS.SetValue(ui.Ref("q"), "").Focus(ui.Ref("q"))}>Clear</button>
//	<input type="checkbox" onChange={ui.JS.If(ui.This.Checked()).SetValue(ui.Sel("#ship-city"), ui.Sel("#bill-city").Value()).End()} />
func (c Commands) SetValue(target Target, v any) Commands {
	return c.add("set_value", to(target), jsArg{"value", setValueArg(v)})
}

// setValueArg is a SetValue's value as the step carries it: a string, a
// bool, or an element read ({"$read": …}). Panics on anything else.
func setValueArg(v any) any {
	switch x := v.(type) {
	case string, bool:
		return x
	case Conditional:
		return map[string]Condition{"$read": x.cond()}
	}
	if t := reflect.TypeOf(v); t != nil && (t.Kind() == reflect.String || t.Kind() == reflect.Bool) {
		return v
	}
	panic(fmt.Sprintf("ui: JS SetValue takes a string, a bool or a read (ui.Sel(\"#x\").Value()), not %T", v))
}

// SetText replaces target's content with text: a string, or a read made
// when the step runs (ui.Sel("#q").Value(), ui.LoadError in an OnError).
// Before a Push it predicts what the server will render, such as a new
// count.
//
// Example:
//
//	<button onClick={ui.JS.SetText(ui.Ref("likes"), strconv.Itoa(c.likes+1)).Push(c.Like)}>♥ <span ref="likes">{c.likes}</span></button>
//	<button onClick={ui.JS.Push(c.Save).OnError(ui.JS.SetText("#err", ui.LoadError))}>Save</button>
func (c Commands) SetText(target Target, text any) Commands {
	return c.add("set_text", to(target), jsArg{"text", textArg(text)})
}

// textArg is a SetText's text as the step carries it: a string or an
// element read. Panics on anything else.
func textArg(v any) any {
	switch x := v.(type) {
	case string:
		return x
	case Conditional:
		return map[string]Condition{"$read": x.cond()}
	}
	if t := reflect.TypeOf(v); t != nil && t.Kind() == reflect.String {
		return v
	}
	panic(fmt.Sprintf("ui: JS SetText takes a string or a read (ui.LoadError, ui.Sel(\"#x\").Value()), not %T", v))
}

// Patch moves a live page to href on the same route, with other path
// parameters or query, and the address bar changes: a component whose
// Update takes the new URL stays mounted and gets the new props. On a page with no connection, or for
// another origin, it loads href. Href is a path, or an http or https URL
// (LoadableURL): any other, such as a javascript: URL, becomes
// about:invalid#TemplFailedSanitizationURL, which the runtime refuses to
// load. The server decides what stays mounted (see live.Session.Navigate):
// a component without such an Update mounts again.
//
// Example:
//
//	<button onClick={ui.JS.Patch("/pets?page=2")}>Next</button>
func (c Commands) Patch(href string) Commands { return c.add("patch", jsArg{"href", navURL(href)}) }

// PatchReplace is Patch taking the current history entry's place instead of
// adding one: what a write of the page's URL state (an @ui.URL field, web's
// Query) does, so that back leaves the page rather than stepping through
// its tabs.
func (c Commands) PatchReplace(href string) Commands {
	return c.add("patch", jsArg{"href", navURL(href)}, jsArg{"replace", true})
}

// Reload renders the current page again, at its current URL (path and
// query; the #hash stays): on a live page a patch of that URL over its
// connection, which renders the page even when none of its state changed;
// on a page that isn't live, a fetch of the URL whose body takes the
// page's place, as a patch link's does. The history entry is replaced, and
// scroll and focus stay. The route runs as for a patch: a live page whose
// Update takes the URL stays mounted and its Update runs; any other mounts
// again. In a push's Success it runs once the reply is applied; a handler
// can return it.
//
// With a region, "#id", it renders only the part of the page the element
// with that id is in, and the rest of the page keeps its state and what
// the visitor did to it: on a live page the instance that renders the
// element renders again, with the components inside it, mounted as they
// are, its state as it is, and the page is patched with what changed; on
// a page that isn't live the page renders once over HTTP and the element
// alone takes the new markup. No element with the id is an error in
// development (vk:error) and does nothing outside it. A region other than
// one "#id" panics.
//
// Example:
//
//	<button onClick={ui.JS.Push(c.Remove).Success(ui.JS.Reload())}>Delete</button>
//	<button onClick={ui.JS.Push(c.Remove).Success(ui.JS.Reload("#orders"))}>Delete</button>
func (c Commands) Reload(region ...string) Commands {
	switch len(region) {
	case 0:
		return c.add("reload")
	case 1:
		if id, ok := strings.CutPrefix(region[0], "#"); ok && id != "" && !strings.ContainsAny(id, " \t\n\f\r") {
			return c.add("reload", jsArg{"sel", region[0]})
		}
	}
	panic(fmt.Sprintf("ui: JS Reload takes one region, an element's id as \"#orders\", not %q", region))
}

// Navigate moves a live page to another page, href, over its connection:
// the new page's components mount, and the address bar changes. On a page
// with no connection, for another origin, or when href's route isn't a
// page, it loads href. Href is sanitized as Patch's.
//
// Example:
//
//	<button onClick={ui.JS.Navigate("/pets/" + strconv.Itoa(pet.ID))}>Open</button>
func (c Commands) Navigate(href string) Commands {
	return c.add("navigate", jsArg{"href", navURL(href)})
}

// NavigateReplace is Navigate taking the current history entry's place
// instead of adding one, so that back skips the page it leaves: a
// handler's move after a step the visitor shouldn't return to (a form
// that created a record, a sign-in), as PatchReplace is Patch's.
//
// Example:
//
//	p.PushJS(ui.JS.NavigateReplace("/orders/" + strconv.Itoa(id)))
func (c Commands) NavigateReplace(href string) Commands {
	return c.add("navigate", jsArg{"href", navURL(href)}, jsArg{"replace", true})
}

// On returns a chain whose next commands all act on target, so they don't
// name it. On again switches the target; Commands() goes back to commands
// naming their own.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("menu")).RemoveClass("hidden").AddClass("opacity-100").Push(c.MenuOpened)}>Open</button>
func (c Commands) On(target Target) CommandsOn { return CommandsOn{c, target} }

// CommandsOn is a chain whose commands act on one target, set by On, which
// they don't name. It is a chain like Commands, and as immutable.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("menu")).RemoveClass("hidden").Focus()}>Menu</button>
type CommandsOn struct {
	c  Commands
	to Target
}

func (o CommandsOn) jsChain() Commands { return o.c }

func (o CommandsOn) with(c Commands) CommandsOn { return CommandsOn{c, o.to} }

// On switches the target of the commands added from here on.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("dialog")).Hide().On(ui.Ref("saved")).Show()}>Done</button>
func (o CommandsOn) On(target Target) CommandsOn { return CommandsOn{o.c, target} }

// Commands goes back to a plain chain, whose commands name their own
// target.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("search")).Show().Commands().AddClass(ui.This, "active")}>Search</button>
func (o CommandsOn) Commands() Commands { return o.c }

// AddClass adds CSS classes to the target.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("menu")).AddClass("open", "shadow")}>Menu</button>
func (o CommandsOn) AddClass(names ...string) CommandsOn {
	return o.with(o.c.AddClass(o.to, names...))
}

// RemoveClass removes CSS classes from the target.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("menu")).RemoveClass("hidden")}>Menu</button>
func (o CommandsOn) RemoveClass(names ...string) CommandsOn {
	return o.with(o.c.RemoveClass(o.to, names...))
}

// ToggleClass adds each class the target doesn't have, and removes each it
// has.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("menu")).ToggleClass("hidden")}>Menu</button>
func (o CommandsOn) ToggleClass(names ...string) CommandsOn {
	return o.with(o.c.ToggleClass(o.to, names...))
}

// SetAttr sets the target's attribute name to value.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.This).SetAttr("aria-pressed", "true")}>Bold</button>
func (o CommandsOn) SetAttr(name, value string) CommandsOn {
	return o.with(o.c.SetAttr(o.to, name, value))
}

// RemoveAttr removes the target's attribute name.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("save")).RemoveAttr("disabled")}>Edit</button>
func (o CommandsOn) RemoveAttr(name string) CommandsOn { return o.with(o.c.RemoveAttr(o.to, name)) }

// ToggleAttr flips the target's attribute name between two values: it sets
// v1, or v2 when the attribute already is v1.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.This).ToggleAttr("aria-expanded", "true", "false")}>Menu</button>
func (o CommandsOn) ToggleAttr(name, v1, v2 string) CommandsOn {
	return o.with(o.c.ToggleAttr(o.to, name, v1, v2))
}

// Show makes the target visible: it removes its hidden attribute and sets
// its display (see Display). Options: Display, Transition, Time.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("dialog")).Show(ui.Display("flex")).FocusFirst()}>Edit</button>
func (o CommandsOn) Show(opts ...ShowOption) CommandsOn { return o.with(o.c.Show(o.to, opts...)) }

// Hide hides the target (display: none). Options: Transition, Time.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("dialog")).Hide()}>Close</button>
func (o CommandsOn) Hide(opts ...ShowOption) CommandsOn { return o.with(o.c.Hide(o.to, opts...)) }

// Remove removes the target from the page (see Commands.Remove).
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Closest("li")).Remove().Push(c.Remove)}>Dismiss</button>
func (o CommandsOn) Remove() CommandsOn { return o.with(o.c.Remove(o.to)) }

// Toggle shows the target when it is hidden, and hides it otherwise.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("menu")).Toggle()}>Menu</button>
func (o CommandsOn) Toggle(opts ...ShowOption) CommandsOn { return o.with(o.c.Toggle(o.to, opts...)) }

// Transition runs a class transition on the target without showing or
// hiding it (see Commands.Transition).
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("cart")).Transition("transition duration-300", "scale-110", "scale-100")}>Add to cart</button>
func (o CommandsOn) Transition(during, from, to string, opts ...ShowOption) CommandsOn {
	return o.with(o.c.Transition(o.to, during, from, to, opts...))
}

// Focus moves the keyboard focus to the target.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("search")).Show().Focus()}>Search</button>
func (o CommandsOn) Focus() CommandsOn { return o.with(o.c.Focus(o.to)) }

// FocusFirst focuses the first focusable element inside the target.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("dialog")).Show().FocusFirst()}>Edit</button>
func (o CommandsOn) FocusFirst() CommandsOn { return o.with(o.c.FocusFirst(o.to)) }

// PushFocus remembers the target for PopFocus to focus again.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.This).PushFocus().On(ui.Ref("dialog")).Show().FocusFirst()}>Edit</button>
func (o CommandsOn) PushFocus() CommandsOn { return o.with(o.c.PushFocus(o.to)) }

// PopFocus focuses the element the last PushFocus remembered, and forgets
// it; the target plays no part.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("dialog")).Hide().PopFocus()}>Cancel</button>
func (o CommandsOn) PopFocus() CommandsOn { return o.with(o.c.PopFocus()) }

// Dispatch fires a CustomEvent named event on the target. It bubbles unless
// NoBubble; Detail sets its detail.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("chart")).Dispatch("refresh", ui.NoBubble())}>Refresh</button>
func (o CommandsOn) Dispatch(event string, opts ...DispatchOption) CommandsOn {
	return o.with(o.c.Dispatch(o.to, event, opts...))
}

// Exec runs the commands held in the target's attribute attr, such as
// another element's chain rendered as data-vk-js-<event>.
//
// Example:
//
//	<div onKeyDown={ui.JS.Key("Escape").On(ui.Ref("cancel")).Exec("data-vk-js-click")}>…</div>
func (o CommandsOn) Exec(attr string) CommandsOn { return o.with(o.c.Exec(o.to, attr)) }

// Push calls handler on the server; the steps before it are its
// predictions (see Commands.Push). The target plays no part.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("menu")).RemoveClass("hidden").Push(c.MenuOpened)}>Open</button>
func (o CommandsOn) Push(handler any, args ...any) CommandsOn {
	return o.with(o.c.Push(handler, args...))
}

// Into puts the result of the last Push before it into target (see
// Commands.Into).
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("list")).AddClass("opacity-50").Push(c.Details, ui.Value(pet.ID), ui.Read()).Into("#details")}>View</button>
func (o CommandsOn) Into(target Target, opts ...IntoOption) CommandsOn {
	return o.with(o.c.Into(target, opts...))
}

// Debounce waits until the events have stopped for d, then runs the steps
// after it; the steps before it run on every event.
//
// Example:
//
//	<input name="q" onInput={ui.JS.On(ui.Ref("spinner")).Show().Debounce(150*time.Millisecond).Push(c.Search)} />
func (o CommandsOn) Debounce(d time.Duration) CommandsOn { return o.with(o.c.Debounce(d)) }

// Throttle runs the steps after it at most once every d; the steps before
// it run on every event.
//
// Example:
//
//	<input type="range" ref="volume" onInput={ui.JS.On(ui.Ref("volume")).Throttle(100*time.Millisecond).AddClass("busy").Push(c.SetVolume)} />
func (o CommandsOn) Throttle(d time.Duration) CommandsOn { return o.with(o.c.Throttle(d)) }

// Key stops the chain unless the event is a press of one of keys
// ("Enter", "Escape", …). Put it first.
//
// Example:
//
//	<div onKeyDown={ui.JS.Key("Escape").On(ui.Ref("dialog")).Hide()}>…</div>
func (o CommandsOn) Key(keys ...string) CommandsOn { return o.with(o.c.Key(keys...)) }

// Confirm asks msg in the browser's confirm dialog, and stops the chain
// unless the user accepts.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Closest("li")).Confirm("Delete this todo?").Hide().Push(c.DeleteTodo)}>Delete</button>
func (o CommandsOn) Confirm(msg string, opts ...ConfirmOption) CommandsOn {
	return o.with(o.c.Confirm(msg, opts...))
}

// If runs the steps after it, up to its ElseIf, Else or End, only when cond
// holds (see Commands.If).
//
// Example:
//
//	<input type="checkbox" ref="all" onChange={ui.JS.On(ui.Ref("bulk")).If(ui.Ref("all").Checked()).Show().Else().Hide().End()} />
func (o CommandsOn) If(cond Conditional) CommandsOn { return o.with(o.c.If(cond)) }

// ElseIf is another branch of the open If, taken when no branch before it
// was and cond holds.
//
// Example:
//
//	<select ref="plan" onChange={ui.JS.On(ui.Ref("seats")).If(ui.Ref("plan").Value().Eq("team")).Show().ElseIf(ui.Ref("plan").Value().Eq("free")).Hide().End()}>…</select>
func (o CommandsOn) ElseIf(cond Conditional) CommandsOn { return o.with(o.c.ElseIf(cond)) }

// Else is the open If's last branch, taken when no branch before it was;
// right after a When, Else(chain) is its other branch (see Commands.Else).
//
// Example:
//
//	<input type="checkbox" ref="all" onChange={ui.JS.On(ui.Ref("bulk")).If(ui.Ref("all").Checked()).Show().Else().Hide().End()} />
//	<input type="checkbox" ref="all" onChange={ui.JS.On(ui.Ref("bulk")).When(ui.Ref("all").Checked(), ui.JS.Show(ui.Ref("bulk"))).Else(ui.JS.Hide(ui.Ref("bulk")))} />
func (o CommandsOn) Else(chain ...JSChain) CommandsOn { return o.with(o.c.Else(chain...)) }

// When runs chain only when cond holds (see Commands.When). The chain names
// its own targets.
//
// Example:
//
//	<input ref="title" onInput={ui.JS.On(ui.Ref("save")).When(ui.Ref("title").Value().Not(), ui.JS.SetAttr(ui.Ref("save"), "disabled", "")).AddClass("checked")} />
func (o CommandsOn) When(cond Conditional, chain JSChain) CommandsOn {
	return o.with(o.c.When(cond, chain))
}

// Busy marks the target busy until a Push of the chain is answered, the
// timeout given with ui.Timeout passes, or the page comes back from the
// browser's back/forward cache (see Commands.Busy).
//
// Example:
//
//	<form method="post" ref="login" onSubmit={ui.JS.On(ui.Ref("login")).Busy(ui.Timeout(30*time.Second))}>…</form>
func (o CommandsOn) Busy(opts ...PushOption) CommandsOn {
	args := []BusyArg{o.to}
	for _, op := range opts {
		args = append(args, op)
	}
	return o.with(o.c.Busy(args...))
}

// End closes the open If: the steps after it run whichever branch ran.
//
// Example:
//
//	<input type="checkbox" ref="all" onChange={ui.JS.On(ui.Ref("bulk")).If(ui.Ref("all").Checked()).Show().Else().Hide().End().Push(c.SelectAll)} />
func (o CommandsOn) End() CommandsOn { return o.with(o.c.End()) }

// Copy copies the target's value (an input, textarea or select), or else
// its text, to the clipboard.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("token")).Copy()}>Copy</button>
func (o CommandsOn) Copy() CommandsOn { return o.with(o.c.Copy(o.to)) }

// CopyText copies text to the clipboard; the target plays no part.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.This).CopyText(post.URL).AddClass("copied")}>Copy link</button>
func (o CommandsOn) CopyText(text string) CommandsOn { return o.with(o.c.CopyText(text)) }

// ScrollTo scrolls the page until the target is in view.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("comments")).Show().ScrollTo()}>Comments</button>
func (o CommandsOn) ScrollTo() CommandsOn { return o.with(o.c.ScrollTo(o.to)) }

// SetValue sets the target field's value (a string, a bool or a read, as
// Commands.SetValue takes) and fires input and change on it.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("q")).SetValue("").Focus()}>Clear</button>
func (o CommandsOn) SetValue(v any) CommandsOn { return o.with(o.c.SetValue(o.to, v)) }

// Options loads the target select's options from handler, a method of the
// page or of a component on it (see Commands.Options).
//
// Example:
//
//	<select name="country" onChange={ui.JS.On(ui.Ref("city")).Options(c.CitiesOf, ui.This.Value())}>…</select>
func (o CommandsOn) Options(handler any, args ...any) CommandsOn {
	return o.with(o.c.Options(o.to, handler, args...))
}

// SetText replaces the target's content with text.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("status")).SetText("Saving…").Push(c.Save)}>Save</button>
func (o CommandsOn) SetText(text any) CommandsOn { return o.with(o.c.SetText(o.to, text)) }

// Before runs a before the last Push before it is sent; a stops it
// (see Commands.Before).
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Closest("tr")).Push(c.Remove).Before(ui.JS.Confirm("Delete?"))}>Delete</button>
func (o CommandsOn) Before(a Action) CommandsOn { return o.with(o.c.Before(a)) }

// Success runs a when the last Push before it succeeds (see
// Commands.Success).
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("saved")).Hide().Push(c.Save).Success(ui.JS.Show(ui.Ref("saved")))}>Save</button>
func (o CommandsOn) Success(a Action) CommandsOn { return o.with(o.c.Success(a)) }

// OnSuccess is Success.
func (o CommandsOn) OnSuccess(a Action) CommandsOn { return o.with(o.c.OnSuccess(a)) }

// Error runs a when the last Push before it fails, after its predictions
// are taken back (see Commands.Error).
//
// Example:
//
//	<button onClick={ui.JS.On(ui.This).AddClass("liked").Push(c.Like).Error(ui.JS.Show(ui.Ref("like-error")))}>Like</button>
func (o CommandsOn) Error(a Action) CommandsOn { return o.with(o.c.Error(a)) }

// OnError is Error.
func (o CommandsOn) OnError(a Action) CommandsOn { return o.with(o.c.OnError(a)) }

// After runs a once the last Push before it has settled (see
// Commands.After).
//
// Example:
//
//	<button onClick={ui.JS.On(ui.This).Push(c.Archive).After(ui.JS.PopFocus())}>Archive</button>
func (o CommandsOn) After(a Action) CommandsOn { return o.with(o.c.After(a)) }

// Timeout is how long the last Push before it waits for its reply before
// it fails; 10s unless set.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.This).AddClass("liked").Push(c.Like).Timeout(3*time.Second)}>Like</button>
func (o CommandsOn) Timeout(d time.Duration) CommandsOn { return o.with(o.c.Timeout(d)) }

// Patch moves a live page to href on the same route (see Commands.Patch).
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("list")).AddClass("opacity-50").Patch("/pets?page=2")}>Next</button>
func (o CommandsOn) Patch(href string) CommandsOn { return o.with(o.c.Patch(href)) }

// Reload renders the current page again, or a region of it (see
// Commands.Reload).
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("list")).AddClass("opacity-50").Reload()}>Refresh</button>
func (o CommandsOn) Reload(region ...string) CommandsOn { return o.with(o.c.Reload(region...)) }

// Navigate moves a live page to another page, href (see Commands.Navigate).
//
// Example:
//
//	<button onClick={ui.JS.On(ui.This).AddClass("opacity-50").Navigate("/pets/new")}>New pet</button>
func (o CommandsOn) Navigate(href string) CommandsOn { return o.with(o.c.Navigate(href)) }

// NavigateReplace is Navigate taking the current history entry's place
// (see Commands.NavigateReplace).
func (o CommandsOn) NavigateReplace(href string) CommandsOn {
	return o.with(o.c.NavigateReplace(href))
}

// Call runs a JavaScript function of the page (see Commands.Call), with the
// target as its context's element, ctx.el. It takes a function's name: a
// component opens with Commands.Call.
//
// Example:
//
//	<button onClick={ui.JS.On(ui.Ref("chart")).Call("Chart.refresh")}>Refresh</button>
func (o CommandsOn) Call(target any, args ...any) CommandsOn {
	if _, ok := target.(string); !ok {
		return o.with(o.c.callOn(This, target, args))
	}
	return o.with(o.c.callOn(o.to, target, args))
}

// Closed runs a once the component the last Call before it opened has
// closed (see Commands.Closed).
func (o CommandsOn) Closed(a Action) CommandsOn { return o.with(o.c.Closed(a)) }

// Close closes the component opened with Call that the event's element
// belongs to (see Commands.Close).
func (o CommandsOn) Close() CommandsOn { return o.with(o.c.Close()) }

// EncodeJS is a chain's JSON, the value of its data-vk-js-<event> attribute:
// each Push's handler registered with ctx's live host, which gives its id;
// or, for a Read, or without a live host, the reference of the method
// vuka registered (RegisterPush), signed for ctx's page; or left without
// either when it is neither.
func EncodeJS(ctx context.Context, ch JSChain) ([]byte, error) {
	host := liveHost(ctx)
	var b bytes.Buffer
	b.WriteByte('[')
	first := true
	for _, o := range ch.jsChain().ops {
		if o.name == rawOp {
			inner := bytes.TrimSpace(o.args[0].val.(json.RawMessage))
			inner = bytes.TrimSpace(inner[1 : len(inner)-1])
			if len(inner) > 0 {
				if !first {
					b.WriteByte(',')
				}
				b.Write(inner)
				first = false
			}
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.WriteString(`["` + o.name + `",{`)
		sep := ""
		args := o.args
		if o.name == "confirm" && !slices.ContainsFunc(args, func(a jsArg) bool { return a.key == "native" }) {
			// a ConfirmBox's words, in the visitor's language
			args = append(slices.Clip(args), jsArg{"yes", tr(ctx, "confirm.yes")}, jsArg{"no", tr(ctx, "confirm.no")})
		}
		for _, a := range args {
			kvs := []jsArg{a}
			switch x := a.val.(type) {
			case Target:
				if x == This {
					continue
				}
			case stateView:
				r, err := x.ref(ctx, nil)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", o.name, err)
				}
				m := r.(map[string]any)
				kvs = []jsArg{{"s", m["s"]}, {"i", m["i"]}}
				if p, ok := m["p"]; ok {
					kvs = append(kvs, jsArg{"p", p})
				}
				for _, k := range []string{"w", "k", "sh"} {
					if v, ok := m[k]; ok {
						kvs = append(kvs, jsArg{k, v})
					}
				}
			case *push:
				var err error
				if x.call != nil {
					kvs, err = encodeCall(ctx, host, x.call)
				} else {
					kvs, err = encodePush(ctx, host, x)
				}
				if err != nil {
					return nil, err
				}
				if kvs == nil {
					continue
				}
				for _, h := range [...]struct {
					key string
					ch  *Commands
				}{{"before", x.before}, {"on_ok", x.onOK}, {"on_error", x.onErr}, {"after", x.after}, {"closed", x.closed}} {
					if h.ch != nil {
						hctx := context.WithValue(ctx, resultHookKey{}, false)
						if r := pushResult(x); h.key == "on_ok" && x.call == nil && (r == resScalar || r == resStruct) {
							hctx = context.WithValue(ctx, resultHookKey{}, true) // its methods taking one value get the result
						}
						j, err := EncodeJS(hctx, *h.ch)
						if err != nil {
							return nil, err
						}
						kvs = append(kvs, jsArg{h.key, json.RawMessage(j)})
					}
				}
				if x.timeout > 0 {
					kvs = append(kvs, jsArg{"timeout", x.timeout.Milliseconds()})
				}
				if x.keep {
					kvs = append(kvs, jsArg{"keep", true})
				}
			}
			for _, kv := range kvs {
				b.WriteString(sep)
				sep = ","
				if err := writeKV(&b, kv.key, kv.val); err != nil {
					return nil, err
				}
			}
		}
		b.WriteString("}]")
	}
	b.WriteByte(']')
	return b.Bytes(), nil
}

// encodePush is a Push step's handler and arguments as the step carries
// them: "h", the live handler's id, or "m", the reference of a method
// called over HTTP; "args", "form" (the enclosing form's fields fill a
// struct), "read", "result" (it returns one), "into", "mode", "csrf". Nil when the step can't be
// sent: no live host and no registered method.
func encodePush(ctx context.Context, host LiveHost, x *push) ([]jsArg, error) {
	what := "Push"
	if x.options {
		what = "Options"
	}
	pm := pushOf(x.fn)
	// a registered method goes over HTTP but on a live page (a live host,
	// not the probe deciding whether a page is live: a push it can send
	// over HTTP makes no page live), unless it is a read
	_, probing := host.(*pageProbe)
	http := pm != nil && (pm.server || host == nil || probing || x.read)
	shape := pm
	switch {
	case x.options && pm == nil:
		v := reflect.ValueOf(x.fn)
		if v.Kind() != reflect.Func || v.IsNil() {
			return nil, fmt.Errorf("ui: JS Options takes a method of the page or of a component (p.CitiesOf), not %T", x.fn)
		}
		return nil, fmt.Errorf("ui: JS Options: %s isn't a method vuka's compiler registered: pass a method of the page or of a component, p.CitiesOf, in its markup", funcName(v))
	case pm == nil:
		if err := CheckPush(x.fn); err != nil {
			return nil, fmt.Errorf("ui: JS Push %w", err)
		}
		if host == nil {
			return nil, nil
		}
		shape, _ = handlerShape(x.fn)
	}
	if x.options && pm.result != resOptions && pm.result != resGroups {
		return nil, fmt.Errorf("ui: JS Options: %s returns no options: a method loading options returns []ui.Option or []ui.OptionGroup", pm.name)
	}
	if x.into != nil && shape.result == resNone {
		return nil, fmt.Errorf("ui: JS %s: %s returns no result to put Into a target", what, shape.name)
	}
	args := x.args
	if x.has {
		args = append(callArgs{x.value}, args...)
	} else if typed, _ := ctx.Value(resultHookKey{}).(bool); typed && len(args) == 0 && len(shape.args) == 1 {
		args = callArgs{Result} // a Success's method taking the push's result
		x = &push{fn: x.fn, args: args, into: x.into, mode: x.mode, read: x.read, cache: x.cache, options: x.options}
	}
	var kvs []jsArg
	if http {
		kvs = append(kvs, jsArg{"m", pushRef(ctx, pm, x.read, x.cache)})
	} else if np, ok := host.(NamedStreamPusher); ok && x.row != "" && inStreamRow(ctx) != nil {
		id, err := np.StreamPushNamed(ctx, x.row)
		if err != nil {
			return nil, err
		}
		kvs = append(kvs, jsArg{"h", id})
	} else if sp, ok := host.(StreamPusher); ok && inStreamRow(ctx) != nil {
		// a row the server forgets: the push names its owner's method
		id, err := sp.StreamPush(ctx, x.fn)
		if err != nil {
			return nil, err
		}
		kvs = append(kvs, jsArg{"h", id})
	} else {
		kvs = append(kvs, jsArg{"h", host.Handler(ctx, x.fn)})
	}
	switch {
	case !http && len(x.args) == 0 && len(shape.args) <= 1:
		// an event as onClick={handler} sends: the element's value, or
		// Value's, bound to the handler's one value
		if x.has {
			kvs = append(kvs, jsArg{"value", x.value})
		}
		if shape.form >= 0 && len(shape.args) == 1 {
			kvs = append(kvs, jsArg{"form", true})
		}
	case len(args) == 0 && len(shape.args) == 1 && shape.form < 0:
		kvs = append(kvs, jsArg{"args", callArgs{This.Value()}})
	default:
		if err := shape.checkCount(len(args)); err != nil {
			return nil, fmt.Errorf("ui: JS %s: %w", what, err)
		}
		if len(args) > 0 {
			kvs = append(kvs, jsArg{"args", args})
		}
		if shape.fromForm(len(args)) {
			kvs = append(kvs, jsArg{"form", true})
		}
	}
	if http && x.read {
		kvs = append(kvs, jsArg{"read", true})
	}
	if pm != nil && pm.server && x.read {
		return nil, fmt.Errorf("ui: JS Push: %s is a server function, which changes things: it takes no ui.Read or ui.Cache", pm.name)
	}
	if pm != nil && pm.server {
		// a server function's inputs go as form data, each by its name
		var names []string
		for i, n := range pm.names {
			if i != pm.form || !pm.fromForm(len(args)) {
				names = append(names, n)
			}
		}
		if len(args) == 0 && len(pm.args) == 1 && pm.form < 0 {
			names = pm.names // the element's value, read for its one input
		}
		kvs = append(kvs, jsArg{"sv", names})
	}
	if shape.result != resNone {
		kvs = append(kvs, jsArg{"result", true})
	}
	if x.into != nil && *x.into != This {
		kvs = append(kvs, jsArg{"into", *x.into})
	}
	if x.mode != "" {
		kvs = append(kvs, jsArg{"mode", x.mode})
	}
	if http && !x.read {
		if h := formHostOf(ctx); h != nil {
			if tok := h.FormToken(ctx); tok != "" {
				kvs = append(kvs, jsArg{"csrf", tok})
			}
		}
	}
	return kvs, nil
}

func writeKV(b *bytes.Buffer, k string, v any) error {
	j, err := marshal(v)
	if err != nil {
		return fmt.Errorf("ui: JS %s: %w", k, err)
	}
	b.WriteString(`"` + k + `":`)
	b.Write(j)
	return nil
}

// marshal is v's JSON, compact, without HTML escaping.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// jsAttr writes a chain's data-vk-js-<event> attribute.
func (h *HTMLRenderer) jsAttr(name string, ch JSChain) error {
	j, err := EncodeJS(h.ctx, ch)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if p := h.probe(); p != nil {
		if p.info.JS = true; p.info.Live {
			return errPageLive
		}
	}
	h.write(` data-vk-js-` + EventName(name) + `="`)
	h.write(templ.EscapeString(string(j)))
	h.write(`"`)
	return nil
}
