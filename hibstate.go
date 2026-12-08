package ui

import "reflect"

// A page put to sleep (package live) writes down the states its components
// declare as fields: the cell of each is made again as a mount makes it, and
// takes back what a mount's cell doesn't have: its key, and the server's replica
// of a synced state.

// StateSnap is what a state's cell holds beyond what a mount gives it.
type StateSnap struct {
	Key    string
	Synced bool
	HasCur bool
	Srv    bool
	Ver    uint64
	LastN  uint64
	Cur    any // the replica's value, when HasCur
}

var (
	stateOpsType   = reflect.TypeFor[stateOps]()
	derivedOpsType = reflect.TypeFor[derivedOps]()
)

// IsStateType reports whether t is a ui.State[T].
func IsStateType(t reflect.Type) bool { return t.Kind() == reflect.Struct && t.Implements(stateOpsType) }

// IsDerivedType reports whether t is a ui.Derived[T], made again by a mount.
func IsDerivedType(t reflect.Type) bool { return t.Kind() == reflect.Struct && t.Implements(derivedOpsType) }

// CellType is the type of a state's replica value: the T of a State[T].
func CellType(s reflect.Value) reflect.Type {
	if c := stateCellOf(s); c != nil {
		return c.typ
	}
	return nil
}

func stateCellOf(s reflect.Value) *stateCell {
	if !s.CanInterface() {
		return nil
	}
	return s.Interface().(stateOps).stateOf().c
}

// SnapState is the snapshot of the state s (a State[T] value, a field of a
// component). ok is false for a state a mount doesn't make as it was: one
// that is derived, shared with the page, kept in the browser's storage,
// notified, or a memo. A zero state (no mount yet) snaps as empty.
func SnapState(s reflect.Value) (snap StateSnap, ok bool) {
	c := stateCellOf(s)
	if c == nil {
		return StateSnap{}, true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.derived != nil || c.page || c.memo || c.keep != "" || c.shared || c.notify != nil {
		return StateSnap{}, false
	}
	return StateSnap{Key: c.key, Synced: c.synced, HasCur: c.hasCur, Srv: c.srv, Ver: c.ver, LastN: c.lastN, Cur: c.cur}, true
}

// ReinitStates gives c's zero states and deriveds their cells, as a mount does.
func ReinitStates(c Stateful) { initStates(reflect.ValueOf(c)) }

// ApplyStateSnap puts snap into the cell of s, a state ReinitStates made.
func ApplyStateSnap(s reflect.Value, snap StateSnap) {
	c := stateCellOf(s)
	if c == nil {
		return
	}
	c.mu.Lock()
	c.key, c.synced, c.hasCur, c.srv, c.ver, c.lastN, c.cur = snap.Key, snap.Synced, snap.HasCur, snap.Srv, snap.Ver, snap.LastN, snap.Cur
	c.mu.Unlock()
}
