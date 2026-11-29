package ui

import (
	"encoding/json"
	"fmt"
	"reflect"
)

// Optimistic data (vuka's docs/rfc/client-components.md §4): a Push may
// declare its effect on a client component's props, which the browser
// shows at once and the server's answer replaces.
//
// The runtime keeps a client component's confirmed props — what the server
// last rendered — and a queue of pending effects, and renders the props the
// effects make of the confirmed ones, again whenever either changes. An
// effect is taken off the queue when its push settles: over the live
// socket, by the reply, whose patch has already brought the server's
// props; over HTTP, by folding it into the confirmed props when the push
// succeeds, since that reply brings none. A push that fails drops its
// effects and the component renders the confirmed props. Nothing is
// rolled back: the server's props always win.
//
// An effect is data, never code: one of a small closed set of operations
// on a path into the props, encoded as JSON the browser and the server
// apply alike (ApplyEffects):
//
//	["set", path, value]      the value at path is value
//	["add", path, n]          the number at path grows by n
//	["toggle", path]          the bool at path flips
//	["append", path, item]    the list at path gains item at its end
//	["prepend", path, item]   … at its start
//	["remove", path]          the item or field path ends at goes
//
// A path is a list of steps: a string, an object's key (a prop's or a
// field's JSON name); a number, a list's index; {"k": key, "v": value},
// the first item of a list whose key is value, the key a field's JSON name
// or a list of them (a path into the item, as a program's lk names a
// keyed list's). An effect whose path reaches nothing changes nothing.
//
// In a client component's markup the compiler writes effects from the
// assignments of an on… attribute's statements (client-components.md
// §4.2): r.Done = true; Complete(ctx, r.ID) is the effect
// Prop("Rows", Item("id", …), "done").Set(true) on the push of Complete,
// its key read in the browser when the event fires.

// Effect is an optimistic change to a client component's props: a
// PropPath's Set, Add, Toggle, Append, Prepend or Remove.
type Effect struct {
	op   string
	path PropPath
	val  any
	has  bool
}

// PropPath is a place in a client component's props: Prop's steps.
type PropPath struct{ steps []any }

// ItemStep is a path step naming a list's item by one of its fields: Item,
// ItemAt.
type ItemStep struct {
	path []string
	val  any
}

// Prop is a path into a client component's props: a prop by its JSON name,
// then its fields by theirs, a list's items by index (an int) or by a
// field's value (Item).
//
//	ui.Prop("Count")                          the Count prop
//	ui.Prop("Rows", ui.Item("ID", r.ID), "Done")   the Done field of the row whose ID is r.ID
//	ui.Prop("Rows", 0)                        the first row
func Prop(name string, steps ...any) PropPath {
	p := PropPath{steps: make([]any, 0, len(steps)+1)}
	p.steps = append(p.steps, name)
	for _, s := range steps {
		switch v := s.(type) {
		case string, ItemStep:
			p.steps = append(p.steps, v)
		default:
			if rv := reflect.ValueOf(s); rv.CanInt() {
				p.steps = append(p.steps, int(rv.Int()))
				continue
			}
			panic(fmt.Sprintf("ui: Prop takes field names (string), indexes (int) and ui.Item steps, not %T", s))
		}
	}
	return p
}

// Item is the path step to the first item of a list whose field (its JSON
// name) has the value v.
func Item(field string, v any) ItemStep { return ItemStep{[]string{field}, v} }

// ItemAt is the path step to the first item of a list whose field at path
// (JSON names, outermost first) has the value v: a list keyed by a nested
// field, key={t.Meta.ID}, is ItemAt([]string{"meta", "id"}, v).
func ItemAt(path []string, v any) ItemStep {
	if len(path) == 0 {
		panic("ui: ItemAt takes the path of a field")
	}
	return ItemStep{append([]string(nil), path...), v}
}

func (s ItemStep) MarshalJSON() ([]byte, error) {
	var k any = s.path
	if len(s.path) == 1 {
		k = s.path[0]
	}
	return marshal(map[string]any{"k": k, "v": effectArg(s.val)})
}

// effectArg is a value an effect carries as it encodes: an element read
// is {"$read": …}, made when the event fires.
func effectArg(v any) any {
	if r, ok := v.(Conditional); ok {
		return map[string]Condition{"$read": r.cond()}
	}
	return v
}

// Drop marks an item for removal in a client component's on… statements:
// Drop(r), r a keyed range's value over a prop, is the next push's
// effect taking the item away (client-components.md §4.2). Called, it
// does nothing.
func Drop[T any](T) {}

// Set is the effect making the value at p v.
func (p PropPath) Set(v any) Effect { return Effect{op: "set", path: p, val: v, has: true} }

// Add is the effect adding n to the number at p (a missing one is 0).
func (p PropPath) Add(n float64) Effect { return Effect{op: "add", path: p, val: n, has: true} }

// addOf is Add with n a value read when the event fires: what the
// compiler writes for x += n, n reading a prop (uigen.Add).
func (p PropPath) addOf(n any) Effect { return Effect{op: "add", path: p, val: n, has: true} }

// Toggle is the effect flipping the bool at p (a missing one is false).
func (p PropPath) Toggle() Effect { return Effect{op: "toggle", path: p} }

// Append is the effect adding item at the end of the list at p.
func (p PropPath) Append(item any) Effect { return Effect{op: "append", path: p, val: item, has: true} }

// Prepend is the effect adding item at the start of the list at p.
func (p PropPath) Prepend(item any) Effect {
	return Effect{op: "prepend", path: p, val: item, has: true}
}

// Remove is the effect taking away the list item or the field p ends at.
func (p PropPath) Remove() Effect { return Effect{op: "remove", path: p} }

func (e Effect) MarshalJSON() ([]byte, error) {
	if e.op == "" {
		return nil, fmt.Errorf("ui: an Effect is a ui.Prop(…)'s Set, Add, Toggle, Append, Prepend or Remove")
	}
	out := []any{e.op, e.path.steps}
	if e.has {
		out = append(out, effectArg(e.val))
	}
	return marshal(out)
}

// effects is c with fx declared for its next push alone: the step the
// compiler writes for an on… attribute's assignments (uigen.Effects), the
// chain's state writes left as they are (no Optimistic). src, the
// attribute's file and line, rides it in development, where the runtime
// compares what the effects predicted with what the server answered.
func (c Commands) effects(src string, fx []Effect) Commands {
	args := []jsArg{{"fx", fx}, {"states", false}}
	if src != "" && devStates() {
		args = append(args, jsArg{"src", src})
	}
	return c.add("optimistic", args...)
}

// Optimistic is Commands.Optimistic, its effects on the client component
// at or around the target.
func (o CommandsOn) Optimistic(effects ...Effect) CommandsOn {
	if len(effects) == 0 {
		return o.with(o.c.Optimistic())
	}
	return o.with(o.c.add("optimistic", jsArg{"fx", effects}, to(o.to)))
}

// ApplyEffects is props with effects applied in order, as the browser
// applies an optimistic push's: props as JSON writes them (a struct, a
// map), the result as JSON reads it back (map[string]any, []any, float64,
// string, bool, nil). A server replays a push's declared effects with it,
// to check what the browser showed or to apply the same change itself.
func ApplyEffects(props any, effects ...Effect) (any, error) {
	b, err := json.Marshal(props)
	if err != nil {
		return nil, err
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	for _, e := range effects {
		eb, err := e.MarshalJSON()
		if err != nil {
			return nil, err
		}
		var enc []any
		if err := json.Unmarshal(eb, &enc); err != nil {
			return nil, err
		}
		v = applyEffect(v, enc)
	}
	return v, nil
}

// applyEffect is v with one encoded effect applied: a copy of each object
// and list on the path, the rest shared.
func applyEffect(v any, eff []any) any {
	op, _ := eff[0].(string)
	path, _ := eff[1].([]any)
	var arg any
	if len(eff) > 2 {
		arg = eff[2]
	}
	if len(path) == 0 {
		return v
	}
	var at func(cur any, i int) (any, bool)
	at = func(cur any, i int) (any, bool) {
		step := path[i]
		last := i == len(path)-1
		switch c := cur.(type) {
		case map[string]any:
			k, ok := step.(string)
			if !ok {
				return cur, false
			}
			out := make(map[string]any, len(c)+1)
			for kk, vv := range c {
				out[kk] = vv
			}
			if last {
				if op == "remove" {
					if _, has := out[k]; !has {
						return cur, false
					}
					delete(out, k)
					return out, true
				}
				nv, ok := leaf(op, out[k], arg)
				if !ok {
					return cur, false
				}
				out[k] = nv
				return out, true
			}
			nv, ok := at(c[k], i+1)
			if !ok {
				return cur, false
			}
			out[k] = nv
			return out, true
		case []any:
			j := index(c, step)
			if j < 0 {
				return cur, false
			}
			out := append([]any(nil), c...)
			if last {
				if op == "remove" {
					return append(out[:j:j], out[j+1:]...), true
				}
				nv, ok := leaf(op, out[j], arg)
				if !ok {
					return cur, false
				}
				out[j] = nv
				return out, true
			}
			nv, ok := at(c[j], i+1)
			if !ok {
				return cur, false
			}
			out[j] = nv
			return out, true
		}
		return cur, false
	}
	if out, ok := at(v, 0); ok {
		return out
	}
	return v
}

// leaf is the value op makes of cur, or false when it can't.
func leaf(op string, cur, arg any) (any, bool) {
	switch op {
	case "set":
		return arg, true
	case "add":
		n, _ := cur.(float64)
		if cur != nil {
			if _, ok := cur.(float64); !ok {
				return nil, false
			}
		}
		d, _ := arg.(float64)
		return n + d, true
	case "toggle":
		b, ok := cur.(bool)
		if !ok && cur != nil {
			return nil, false
		}
		return !b, true
	case "append", "prepend":
		l, ok := cur.([]any)
		if !ok && cur != nil {
			return nil, false
		}
		out := make([]any, 0, len(l)+1)
		if op == "prepend" {
			out = append(out, arg)
		}
		out = append(out, l...)
		if op == "append" {
			out = append(out, arg)
		}
		return out, true
	}
	return nil, false
}

// index is the item of list a step names: an index, or {"k", "v"}, the
// first item whose field k is v; -1 when none.
func index(list []any, step any) int {
	switch s := step.(type) {
	case float64:
		if j := int(s); float64(j) == s && j >= 0 && j < len(list) {
			return j
		}
	case map[string]any:
		var path []string
		switch k := s["k"].(type) {
		case string:
			path = []string{k}
		case []any:
			for _, x := range k {
				f, ok := x.(string)
				if !ok {
					return -1
				}
				path = append(path, f)
			}
		}
		if len(path) == 0 {
			return -1
		}
		want, _ := json.Marshal(s["v"])
		for j, it := range list {
			if _, ok := it.(map[string]any); !ok {
				continue
			}
			if got, _ := json.Marshal(fieldAt(it, path)); string(got) == string(want) {
				return j
			}
		}
	}
	return -1
}

// fieldAt is the value at path in v, a JSON object; nil when it reaches
// nothing.
func fieldAt(v any, path []string) any {
	for _, k := range path {
		o, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = o[k]
	}
	return v
}
