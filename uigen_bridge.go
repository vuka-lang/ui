package ui

import (
	"fmt"
	"hash/fnv"
	"reflect"
	"strconv"
	"sync"

	"github.com/vuka-lang/ui/v2/internal/bridge"
)

// stateOps is what package uigen calls on a State through the bridge: its
// unexported operations, for any T.
type stateOps interface {
	stateOf() stateView
	declare(site string, page bool, init any) any
	derivedOf(v any) any
	fieldOf(sv stateView, path string) any
	op(name string, o any) any
	write(name string, c Commands) Commands
	memo(site string) any
	srvSet(v any)
	version() uint64
	spot(slot int, v any) any
}

func (s State[T]) memo(site string) any { return memoOf(site, s) }

func (State[T]) declare(site string, page bool, init any) any {
	v, _ := init.(T)
	if page {
		return pageState(site, v)
	}
	return newState(site, v)
}

func (State[T]) derivedOf(v any) any {
	x, _ := v.(T)
	return derived(x)
}

func (s State[T]) op(name string, o any) any {
	switch name {
	case "Not":
		return s.not()
	case "And":
		return s.and(o)
	case "Or":
		return s.or(o)
	case "Eq":
		return s.eq(o)
	case "Ne":
		return s.ne(o)
	case "Lt":
		return s.lt(o)
	case "Le":
		return s.le(o)
	case "Gt":
		return s.gt(o)
	case "Ge":
		return s.ge(o)
	case "Plus":
		return s.plus(o)
	case "Minus":
		return s.minus(o)
	case "Mul":
		return s.mul(o)
	case "Neg":
		return s.neg()
	case "Len":
		return s.length()
	}
	panic("ui: no state operation " + name)
}

// srvSet is a server write of a synced state (components-seamless.md §12):
// the replica takes v, versioned, and the next render carries it. The
// compiler writes a live method's assignment of a synced state as
// uigen.SrvSet.
func (s State[T]) srvSet(v any) {
	sv := s.stateOf()
	sv.writable("SrvSet")
	if len(s.path) > 0 {
		panic("ui: SrvSet sets a whole state, not a field of one")
	}
	t, ok := v.(T)
	if !ok {
		rv := reflect.ValueOf(v)
		if rv.IsValid() && numeric(rv.Kind()) && numeric(sv.t.Kind()) {
			t, ok = rv.Convert(sv.t).Interface().(T)
		}
	}
	if !ok && v != nil {
		panic(fmt.Sprintf("ui: SrvSet: a ui.State[%s] takes no %T", sv.t, v))
	}
	s.c.srvSet(t)
}

// version is the replica's write version, a guard dep.
func (s State[T]) version() uint64 {
	if s.c == nil {
		return 0
	}
	return s.c.version()
}

func (s State[T]) write(name string, c Commands) Commands {
	switch name {
	case "Toggle":
		return s.toggle(c)
	case "Inc":
		return s.incBy(c, "Inc", 1)
	case "Dec":
		return s.incBy(c, "Dec", -1)
	}
	panic("ui: no state write " + name)
}

func init() {
	bridge.Declare = func(zero any, site string, page bool, init any) any {
		return zero.(stateOps).declare(site, page, init)
	}
	bridge.Derived = func(zero, v any) any { return zero.(stateOps).derivedOf(v) }
	bridge.At = func(s, out any, path string) any { return out.(stateOps).fieldOf(s.(stateOps).stateOf(), path) }
	bridge.Op = func(name string, s, o any) any { return s.(stateOps).op(name, o) }
	bridge.Write = func(name string, c, s any) any { return s.(stateOps).write(name, c.(Commands)) }
	bridge.States = func(p any) { initStates(reflect.ValueOf(p)) }
	bridge.From = func(site string, x any) any { return x.(stateOps).memo(site) }
	bridge.Read = func(d any) any { return d.(derivedOps).state() }
	bridge.With = func(s any, o any) { o.(StateOption).applyState(s.(stateOps).stateOf().c) }
	bridge.Derive = func(t reflect.Type, fn func(p any)) { derivers.Store(t, fn) }
	bridge.Synced = func(s any) any {
		if c := s.(stateOps).stateOf().c; c != nil {
			c.markSynced(true)
		}
		return s
	}
	bridge.SrvSet = func(s, v any) { s.(stateOps).srvSet(v) }
	bridge.Ver = func(s any) uint64 { return s.(stateOps).version() }
	bridge.SyncFields = registerSyncedFields
	bridge.ClientProgram = func(src string, tmpls []string) any { return registerProgram(src, tmpls) }
	bridge.ClientMount = func(p any, vals []any) any { return clientMount{p: p.(*clientProgram), vals: vals} }
	bridge.ClientChild = func(slot int, n any) any { return clientChild(slot, n.(Node)) }
	bridge.ClientSpot = func(zero any, slot int, v any) any { return zero.(stateOps).spot(slot, v) }
	bridge.Effects = func(c any, src string, fx []any) any {
		effs := make([]Effect, len(fx))
		for i, f := range fx {
			effs[i] = f.(Effect)
		}
		return c.(Commands).effects(src, effs)
	}
	bridge.AddOf = func(p, n any) any { return p.(PropPath).addOf(n) }
	bridge.ClientScope = func() any { return newClientScope() }
	bridge.ClientIn = func(scope any, slot int, n any, keys []any) any {
		return clientIn(scope.(*clientScope), slot, n.(Node), keys)
	}
	bridge.ClientProto = func(slot int, n any) any { return clientProto{slot: slot, n: n.(Node)} }
}

// fieldStates is the indexes of a struct type's ui.State fields.
var fieldStates sync.Map // reflect.Type → []int

// initStates gives each zero ui.State field of the struct p points to a
// state of its own, its initial value its type's zero: a .vuka.html file
// declares a state as a field (open ui.State[bool]). Its site names the
// type and the field, so the browser tells the fields of one instance
// apart, and an instance's from another's (StateHost keys it).
func initStates(p reflect.Value) {
	if p.Kind() != reflect.Pointer || p.IsNil() || p.Elem().Kind() != reflect.Struct {
		return
	}
	v := p.Elem()
	t := v.Type()
	idx, ok := fieldStates.Load(t)
	if !ok {
		var out []int
		ops := reflect.TypeFor[stateOps]()
		for i := 0; i < t.NumField(); i++ {
			if f := t.Field(i); !f.Anonymous && f.Type.Implements(ops) {
				out = append(out, i)
			}
		}
		idx, _ = fieldStates.LoadOrStore(t, out)
	}
	synced, _ := syncedFields.Load(t)
	gave := false
	for _, i := range idx.([]int) {
		f := v.Field(i)
		s := reflect.NewAt(f.Type(), f.Addr().UnsafePointer()).Elem()
		if c := s.Interface().(stateOps).stateOf().c; c != nil {
			if synced != nil && synced.(map[string]bool)[t.Field(i).Name] {
				c.markSynced(true)
			}
			continue
		}
		h := fnv.New64a()
		fmt.Fprintf(h, "%s.%s.%s", t.PkgPath(), t.Name(), t.Field(i).Name)
		site := "f" + strconv.FormatUint(h.Sum64()&0xffffffffff, 36)
		s.Set(reflect.ValueOf(reflect.Zero(f.Type()).Interface().(stateOps).declare(site, false, nil)))
		c := s.Interface().(stateOps).stateOf().c
		c.name = t.Name() + "." + t.Field(i).Name
		if synced != nil && synced.(map[string]bool)[t.Field(i).Name] {
			c.synced = true
		}
		gave = true
	}
	if fn, ok := derivers.Load(t); ok && (gave || zeroDerived(v)) {
		fn.(func(any))(p.Interface())
		ops := reflect.TypeFor[derivedOps]()
		for i := 0; i < v.NumField(); i++ {
			if f := v.Field(i); f.Type().Implements(ops) {
				f = reflect.NewAt(f.Type(), f.Addr().UnsafePointer()).Elem()
				if c := f.Interface().(AnyState).stateOf().c; c != nil {
					c.name = t.Name() + "." + t.Field(i).Name
				}
			}
		}
	}
}

// derivers are the types whose Derived fields the compiler derives: each
// sets them from the states, once they have theirs.
var derivers sync.Map // reflect.Type → func(p any)

// zeroDerived reports whether a Derived field of v has no state yet.
func zeroDerived(v reflect.Value) bool {
	ops := reflect.TypeFor[derivedOps]()
	for i := 0; i < v.NumField(); i++ {
		if f := v.Field(i); f.Type().Implements(ops) && f.IsZero() {
			return true
		}
	}
	return false
}

// derivedOps is what package uigen reads of a Derived.
type derivedOps interface{ state() any }

func (d Derived[T]) state() any { return d.s }
