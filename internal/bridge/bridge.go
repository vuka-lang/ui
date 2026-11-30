// Package bridge is how package uigen reaches what package ui keeps
// unexported: ui sets these when it is initialised. Values are ui's types,
// passed as any so this package needn't import ui.
package bridge

import (
	"encoding/json"
	"reflect"
)

var (
	// Declare is the state of zero's type declared at site with init,
	// the page's when page.
	Declare func(zero any, site string, page bool, init any) any
	// Derived is a state of zero's type that never changes, of value v.
	Derived func(zero any, v any) any
	// At is the field at path of struct state s, as a state of out's type.
	At func(s, out any, path string) any
	// Op is the derived state op (Not, And, …, Len) of s, with o its
	// operand when it takes one.
	Op func(op string, s, o any) any
	// Write is chain c, then the write op (Toggle, Inc, Dec) of s.
	Write func(op string, c, s any) any
	// States gives each zero ui.State field of the struct p points to a
	// state of its own.
	States func(p any)
	// From is a Derived of x's type, at site, computed from state x.
	From func(site string, x any) any
	// Read is Derived d as the state its expressions read.
	Read func(d any) any
	// With applies o, a ui.StateOption, to state s.
	With func(s, o any)
	// Derive registers fn, which sets the Derived fields of a *t.
	Derive func(t reflect.Type, fn func(p any))
	// Synced marks state s synced (one state, §12) and returns it.
	Synced func(s any) any
	// SrvSet is a server write of synced state s: the replica takes v.
	SrvSet func(s, v any)
	// Ver is state s's write version, a guard dep.
	Ver func(s any) uint64
	// SyncFields records t's synced ui.State fields, by name.
	SyncFields func(t reflect.Type, names []string)
	// ClientProgram registers a client component's program, src as the
	// compiler wrote it, tmpls the sources of its frames' templates.
	ClientProgram func(src string, tmpls []string) any
	// ClientFrame is a client program's frame slot around n, a Node or a
	// []Node.
	ClientFrame func(slot int, n any) any
	// ClientView registers how program p's component is made from a
	// mount's inputs.
	ClientView func(p any, fn func(*ClientInputs) any)
	// ClientMount is the mount attribute of program p's component, its
	// props' values then its states.
	ClientMount func(p any, vals []any) any
	// ClientChild is client component n nested in another's markup, its
	// props the outer program's slot slot.
	ClientChild func(slot int, n any) any
	// Effects is chain c with effects fx (ui.Effects) declared for its
	// next push, src the attribute's place.
	Effects func(c any, src string, fx []any) any
	// AddOf is ui.PropPath p's add of n, a value read when the event fires.
	AddOf func(p any, n any) any
	// ClientScope is a new client component instance's scope, the place of
	// the instances its frames make.
	ClientScope func() any
	// ClientIn is client component n inside a frame of another, its props
	// the outer's slot slot, keys the rows' around it.
	ClientIn func(scope any, slot int, n any, keys []any) any
	// ClientProto is the prototype of the client component a frame's slot
	// makes.
	ClientProto func(slot int, n any) any
	// ClientSpot is v as slot slot of a client program: a state of zero's
	// type.
	ClientSpot func(zero any, slot int, v any) any
)

// ClientInputs are a client component's mount values: its props as JSON
// (an object by the props' JSON names) and each state's value.
type ClientInputs struct {
	Props  json.RawMessage
	States map[string]json.RawMessage
}
