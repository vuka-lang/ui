// Package uigen is what the vuka compiler's output calls for client state
// and tracked server state: the operations a .vuka.html file's reads and
// writes of states lower to. It is not an API to write by hand — a person
// writes the .vuka.html form, and vukavet reports a hand-written use — but
// it is public so generated code, ejected code included, builds with plain
// go build. Its names follow the compiler, not the compatibility promise's
// documented API.
package uigen

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"reflect"
	"runtime"
	"strconv"
	"sync"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/internal/bridge"
	"github.com/vuka-lang/ui/v2/internal/track"
)

// Assign is an unexported field of a .vuka.html file's struct: server state
// a live session tracks. The compiler writes reads as Get and writes as Set
// or Update. It is the one-state engine's server-only form
// (components-seamless.md §12): plain fields compile to it unchanged, and a
// hand-written Assign is a vet warning — declare a plain field, or a
// ui.State the code reads.
type Assign[T any] = track.Assign[T]

// UseState is a state declared where it is called: a component instance's
// own, one per call site and instance.
func UseState[T any](initial T) ui.State[T] { return declare(callSite(), false, initial) }

// UsePageState is a state the whole page shares, declared where it is
// called: a package-level state.
func UsePageState[T any](initial T) ui.State[T] { return declare(callSite(), true, initial) }

// State is a state declared at site, a name unique in the program: a
// component instance's own, one per site and instance.
func State[T any](site string, initial T) ui.State[T] { return declare(site, false, initial) }

// PageState is a state the whole page shares, declared at site.
func PageState[T any](site string, initial T) ui.State[T] { return declare(site, true, initial) }

func declare[T any](site string, page bool, initial T) ui.State[T] {
	var zero ui.State[T]
	return bridge.Declare(zero, site, page, initial).(ui.State[T])
}

// States gives each zero ui.State field of the struct p points to a state
// of its own: a static component's, before its View renders (a live one's
// get theirs before it mounts).
func States(p any) { bridge.States(p) }

// Derived is a state that never changes: the first operand of an
// expression starting with a value, "Hello, " + name.
func Derived[T any](v T) ui.State[T] {
	var zero ui.State[T]
	return bridge.Derived(zero, v).(ui.State[T])
}

// From is a Derived field's state, computed from x: what the compiler
// writes for @ui.From(x), one call site per field.
func From[T any](x ui.State[T]) ui.Derived[T] {
	return bridge.From(callSite(), x).(ui.Derived[T])
}

// With applies a field attribute of state s — @ui.Notify(OnTab), @ui.Keep,
// @ui.Shared —: what the compiler writes in a struct's Derive.
func With[T any](s ui.State[T], o ui.StateOption) { bridge.With(s, o) }

// Read is d as the state an expression reading it reads.
func Read[T any](d ui.Derived[T]) ui.State[T] { return bridge.Read(d).(ui.State[T]) }

// Synced marks s synced (one state, components-seamless.md §12): Go code
// reads it, so its browser writes ride each event and its server writes ride
// the next render. The compiler classifies states; a state it can't follow
// is synced.
func Synced[T any](s ui.State[T]) ui.State[T] { return bridge.Synced(s).(ui.State[T]) }

// SyncFields records that T's named ui.State fields are synced: what the
// compiler writes once per component type whose methods read states. The
// fields are marked when an instance mounts.
func SyncFields[T any](names ...string) { bridge.SyncFields(reflect.TypeFor[T](), names) }

// SrvSet is a server write of synced state s: the compiler writes a live
// method's s = v as SrvSet(s, v). The replica takes v, versioned, and the
// next render carries it for the browser to adopt.
func SrvSet[T any](s ui.State[T], v T) { bridge.SrvSet(s, v) }

// Ver is s's write version, 0 until a write: a guard dep for a part of a
// render that reads a synced state.
func Ver[T any](s ui.State[T]) uint64 { return bridge.Ver(s) }

// Derive registers fn, which sets the Derived fields of a *T from its
// states once they have theirs, and the states' notifications: the
// compiler writes one per struct declaring them, its Derived fields in the
// order they read each other.
func Derive[T any](fn func(p *T)) {
	bridge.Derive(reflect.TypeFor[T](), func(p any) { fn(p.(*T)) })
}

// At is the field at path (Go field names, dotted) of a struct state: f.Q.
func At[T, S any](s ui.State[S], path string) ui.State[T] {
	var out ui.State[T]
	return bridge.At(s, out, path).(ui.State[T])
}

// Not is !s.
func Not[T any](s ui.State[T]) ui.State[bool] { return op[bool]("Not", s, nil) }

// And is s && o.
func And[T any](s ui.State[T], o any) ui.State[bool] { return op[bool]("And", s, o) }

// Or is s || o.
func Or[T any](s ui.State[T], o any) ui.State[bool] { return op[bool]("Or", s, o) }

// Eq is s == o.
func Eq[T any](s ui.State[T], o any) ui.State[bool] { return op[bool]("Eq", s, o) }

// Ne is s != o.
func Ne[T any](s ui.State[T], o any) ui.State[bool] { return op[bool]("Ne", s, o) }

// Lt is s < o.
func Lt[T any](s ui.State[T], o any) ui.State[bool] { return op[bool]("Lt", s, o) }

// Le is s <= o.
func Le[T any](s ui.State[T], o any) ui.State[bool] { return op[bool]("Le", s, o) }

// Gt is s > o.
func Gt[T any](s ui.State[T], o any) ui.State[bool] { return op[bool]("Gt", s, o) }

// Ge is s >= o.
func Ge[T any](s ui.State[T], o any) ui.State[bool] { return op[bool]("Ge", s, o) }

// Plus is s + o: numbers added, strings joined.
func Plus[T any](s ui.State[T], o any) ui.State[T] { return op[T]("Plus", s, o) }

// Minus is s - o.
func Minus[T any](s ui.State[T], o any) ui.State[T] { return op[T]("Minus", s, o) }

// Mul is s * o.
func Mul[T any](s ui.State[T], o any) ui.State[T] { return op[T]("Mul", s, o) }

// Neg is -s.
func Neg[T any](s ui.State[T]) ui.State[T] { return op[T]("Neg", s, nil) }

// Len is len(s).
func Len[T any](s ui.State[T]) ui.State[int] { return op[int]("Len", s, nil) }

func op[R, T any](name string, s ui.State[T], o any) ui.State[R] {
	return bridge.Op(name, s, o).(ui.State[R])
}

// Toggle is c, then the command flipping s: an on… attribute's open = !open.
func Toggle(c ui.Commands, s ui.State[bool]) ui.Commands { return write("Toggle", c, s) }

// Inc is c, then the command adding one to s: n++.
func Inc[T number](c ui.Commands, s ui.State[T]) ui.Commands { return write("Inc", c, s) }

// Dec is c, then the command subtracting one from s: n--.
func Dec[T number](c ui.Commands, s ui.State[T]) ui.Commands { return write("Dec", c, s) }

type number interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr | ~float32 | ~float64
}

func write(name string, c ui.Commands, s any) ui.Commands {
	return bridge.Write(name, c, s).(ui.Commands)
}

var callSites sync.Map // pc → site

// callSite is a name for the place UseState's caller calls it from.
func callSite() string {
	var pc [1]uintptr
	runtime.Callers(3, pc[:])
	if s, ok := callSites.Load(pc[0]); ok {
		return s.(string)
	}
	f, _ := runtime.CallersFrames(pc[:]).Next()
	h := fnv.New64a()
	fmt.Fprintf(h, "%s:%d:%d", f.Function, f.Line, f.PC-f.Entry)
	s, _ := callSites.LoadOrStore(pc[0], "s"+strconv.FormatUint(h.Sum64()&0xffffffffff, 36))
	return s.(string)
}

// ClientProgram is a client component's program (@ui.Client), registered
// for the browser to load by its hash: what the compiler writes once per
// component, src the program's text and tmpls the sources of its frames'
// markup.
func ClientProgram(src string, tmpls ...string) Program {
	return Program{bridge.ClientProgram(src, tmpls)}
}

// Program is a registered client program.
type Program struct{ p any }

// ClientMount is the mount attribute (data-vk-c) of program p's component,
// on its root: the values of the props the program reads, then of its
// states, in the program's order, then the values its frames take from
// the server; first its Scope when its frames hold client components, last
// their ClientProtos.
func ClientMount(p Program, vals ...any) ui.Node {
	if len(vals) > 0 {
		if s, ok := vals[0].(Scope); ok {
			vals = append([]any{s.s}, vals[1:]...)
		}
	}
	return bridge.ClientMount(p.p, vals).(ui.Node)
}

// ClientChild is client component n placed in another client component's
// markup: its props are slot slot of the outer's program, a "comp" slot,
// which the browser evaluates to write them as the outer's inputs change.
func ClientChild(slot int, n ui.Node) ui.Node { return bridge.ClientChild(slot, n).(ui.Node) }

// Scope is the place of a client component instance whose frames make
// client components: what their states are named under.
type Scope struct{ s any }

// ClientScope is a new scope, one per render of a client component whose
// frames hold client components: its mount and those components share it.
func ClientScope() Scope { return Scope{bridge.ClientScope()} }

// ClientIn is client component n inside a frame of another: its props are
// slot slot of the outer's program, keys the keys of the rows around it,
// outermost first, which name its states with s.
func ClientIn(s Scope, slot int, n ui.Node, keys ...any) ui.Node {
	return bridge.ClientIn(s.s, slot, n, keys).(ui.Node)
}

// ClientProto is the prototype the browser makes slot slot's instances
// from: the tag n with the props the browser computes left out. It is one
// of its outer's mount's values.
func ClientProto(slot int, n ui.Node) any { return bridge.ClientProto(slot, n) }

// ClientSpot is v as slot slot of its component's program: rendered as v,
// and evaluated by the browser as the slot's expression.
func ClientSpot[T any](slot int, v T) ui.State[T] {
	var zero ui.State[T]
	return bridge.ClientSpot(zero, slot, v).(ui.State[T])
}

// ClientFrame is a client component's frame slot around n: the markup of a
// branch (a Node) or a keyed range's items (a []Node), between the
// comments the browser finds it by.
func ClientFrame[N any](slot int, n N) ui.Node { return bridge.ClientFrame(slot, n).(ui.Node) }

// ClientHole is v, a value the client program computes again in a frame:
// the mark of a hole the program fills.
func ClientHole[T any](id int, v T) T { return v }

// ClientK is v, a value inside a client component's frame that the server
// renders into its mount.
func ClientK[T any](v T) T { return v }

// ClientInputs are a client component's mount values, as its view takes
// them.
type ClientInputs = bridge.ClientInputs

// View registers how p's component is made from its mount's values: the
// render the dev verifier compares the browser's with.
func (p Program) View(fn func(*ClientInputs) ui.Node) Program {
	bridge.ClientView(p.p, func(in *ClientInputs) any { return fn(in) })
	return p
}

// ClientProps sets dst's props from a mount's.
func ClientProps(in *ClientInputs, dst any) {
	if len(in.Props) > 0 {
		json.Unmarshal(in.Props, dst)
	}
}

// ClientState is a state of a mount's value of state name.
func ClientState[T any](in *ClientInputs, name string) ui.State[T] {
	var v T
	if b, ok := in.States[name]; ok {
		json.Unmarshal(b, &v)
	}
	return UseState(v)
}

// ClientSetState sets *s to a state of a mount's value of state name.
func ClientSetState[T any](in *ClientInputs, name string, s *ui.State[T]) {
	*s = ClientState[T](in, name)
}

// Fire is a value of a client component's program, x its expression,
// read in the browser when the event fires: a handler's argument or an
// effect's value or key that reads a keyed range's item, which the
// handler, rendered once into the mount, can't hold. It encodes as
// {"$x": x}, which the runtime evaluates in the scope of the item the
// event's element is in, under the pending layer (client-components.md
// §4.2).
func Fire(x string) Operand {
	if !json.Valid([]byte(x)) {
		panic("uigen: Fire takes a program's expression, JSON: " + x)
	}
	return Operand{json.RawMessage(x)}
}

// Operand is a value read when the event fires: Fire.
type Operand struct{ x json.RawMessage }

func (o Operand) MarshalJSON() ([]byte, error) {
	return append(append([]byte(`{"$x":`), o.x...), '}'), nil
}

// Effects is c with fx declared for its next push: what an on…
// attribute's assignments of a client component's props lower to, the
// chain's state writes left as they are; src is the attribute's file and
// line, sent in development for the runtime's check of the server's
// answer.
func Effects(c ui.Commands, src string, fx ...ui.Effect) ui.Commands {
	all := make([]any, len(fx))
	for i, f := range fx {
		all[i] = f
	}
	return bridge.Effects(c, src, all).(ui.Commands)
}

// Add is p's effect adding n, a value read when the event fires: x += n.
func Add(p ui.PropPath, n any) ui.Effect { return bridge.AddOf(p, n).(ui.Effect) }
