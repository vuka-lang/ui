package host

import (
	"hash/maphash"
	"math"
	"os"
	"sync"
)

// A state value held by many pages is held once per process. The decoded
// state of a host component is a tree of Go values, and a page's nav, a
// lookup list or the props every page shares is the same value on each: the
// table stores a large field's value by its content, and an instance holds a
// pointer into it, as a session holds a pointer into the table of render
// trees (live/treestore.go). Values are immutable once held: a field's new
// value is another value, which the instance holds in the old one's place.
//
// A hit is verified against the value, never taken on its hash alone: a
// collision costs a second entry. Every entry counts its holders, an instance
// holding one for each field it has of it, and leaves the table when the last
// lets go: an instance lets go of a value it replaces and of all it holds at
// Unmount, and when its mount fails or its page goes to sleep.

// ShareState is whether instances hold their large state values once per
// process. VUKA_LIVE_SHARE=off turns it off, as it does for render trees.
var ShareState = os.Getenv("VUKA_LIVE_SHARE") != "off"

// shareMin is the number of nodes a field's value must have to be held in the
// table: a smaller one costs more to look up than it saves.
const shareMin = 24

const stateShards = 64

type stateEntry struct {
	v    any
	hash uint64
	refs int32 // under its shard's lock
}

type stateShard struct {
	mu sync.Mutex
	m  map[uint64][]*stateEntry
}

var (
	stateTable [stateShards]stateShard
	stateSeed  = maphash.MakeSeed()
)

// StateStoreStats is what the process-wide table of state values holds.
type StateStoreStats struct {
	Values int
	Refs   int64 // holders of all of them
}

// StateStats counts the values in the table and their holders.
func StateStats() StateStoreStats {
	var r StateStoreStats
	for i := range stateTable {
		sh := &stateTable[i]
		sh.mu.Lock()
		for _, es := range sh.m {
			r.Values += len(es)
			for _, e := range es {
				r.Refs += int64(e.refs)
			}
		}
		sh.mu.Unlock()
	}
	return r
}

// CheckStateStore reports what the table holds that no instance does: nothing
// once every instance is unmounted.
func CheckStateStore() error {
	if s := StateStats(); s.Values != 0 || s.Refs != 0 {
		return &stateLeak{s}
	}
	return nil
}

type stateLeak struct{ StateStoreStats }

func (e *stateLeak) Error() string {
	return "host: the state table holds values after every instance was let go"
}

// stateHolds are the entries an instance holds, by field: the first in the
// record itself, for the most pages have one.
type stateHolds struct {
	first heldEntry
	more  *[]heldEntry // a pointer: few pages hold more than one
}

type heldEntry struct {
	field string
	e     *stateEntry
}

func (hs *stateHolds) drop(field string) {
	if hs.first.e != nil && hs.first.field == field {
		release(hs.first.e)
		hs.first = heldEntry{}
		if hs.more != nil {
			if n := len(*hs.more); n > 0 {
				hs.first, *hs.more = (*hs.more)[n-1], (*hs.more)[:n-1]
			}
		}
		return
	}
	if hs.more == nil {
		return
	}
	for i, h := range *hs.more {
		if h.field == field {
			release(h.e)
			*hs.more = append((*hs.more)[:i], (*hs.more)[i+1:]...)
			return
		}
	}
}

func (hs *stateHolds) add(field string, e *stateEntry) {
	if hs.first.e == nil {
		hs.first = heldEntry{field, e}
		return
	}
	if hs.more == nil {
		hs.more = new([]heldEntry)
	}
	*hs.more = append(*hs.more, heldEntry{field, e})
}

func releaseHolds(hs *stateHolds) {
	if hs.first.e != nil {
		release(hs.first.e)
		hs.first = heldEntry{}
	}
	if hs.more != nil {
		for _, h := range *hs.more {
			release(h.e)
		}
	}
	hs.more = nil
}

// hold lets go of the value the instance held for field and holds v's entry
// in its place, returning the entry's value to use in place of v: nil when v
// is too small, or the table is off.
func (h *HostComponent) hold(field string, v any) any {
	if h.holds != nil {
		h.holds.drop(field)
	}
	if !ShareState {
		return nil
	}
	hash, n := hashValue(v)
	if n < shareMin {
		return nil
	}
	e := intern(hash, v)
	if h.holds == nil {
		h.holds = &stateHolds{}
	}
	h.holds.add(field, e)
	return e.v
}

// releaseState lets go of every value the instance holds.
func (h *HostComponent) releaseState() {
	if h.holds != nil {
		releaseHolds(h.holds)
	}
}

func intern(hash uint64, v any) *stateEntry {
	sh := &stateTable[hash%stateShards]
	sh.mu.Lock()
	defer sh.mu.Unlock()
	for _, e := range sh.m[hash] {
		if e.v == nil {
			continue
		}
		if equalValue(e.v, v) {
			e.refs++
			return e
		}
	}
	e := &stateEntry{v: v, hash: hash, refs: 1}
	if sh.m == nil {
		sh.m = map[uint64][]*stateEntry{}
	}
	sh.m[hash] = append(sh.m[hash], e)
	return e
}

func release(e *stateEntry) {
	sh := &stateTable[e.hash%stateShards]
	sh.mu.Lock()
	defer sh.mu.Unlock()
	e.refs--
	if e.refs > 0 {
		return
	}
	es := sh.m[e.hash]
	for i, c := range es {
		if c == e {
			es = append(es[:i:i], es[i+1:]...)
			break
		}
	}
	if len(es) == 0 {
		delete(sh.m, e.hash)
	} else {
		sh.m[e.hash] = es
	}
	e.v = nil
}

// hashValue is the content hash of a canonical JSON value, and the nodes it
// has. A map hashes by its members in no order.
func hashValue(v any) (uint64, int) {
	switch x := v.(type) {
	case nil:
		return 0x9e3779b97f4a7c15, 1
	case bool:
		if x {
			return 0xc2b2ae3d27d4eb4f, 1
		}
		return 0x165667b19e3779f9, 1
	case float64:
		return mix(0x27d4eb2f165667c5, math.Float64bits(x)), 1
	case string:
		return maphash.String(stateSeed, x), 1
	case []any:
		h, n := uint64(0x85ebca77c2b2ae63)^uint64(len(x)), 1
		for _, e := range x {
			eh, en := hashValue(e)
			h, n = mix(h, eh), n+en
		}
		return h, n
	case map[string]any:
		var sum uint64
		n := 1
		for k, e := range x {
			eh, en := hashValue(e)
			sum += mix(maphash.String(stateSeed, k), eh)
			n += en
		}
		return mix(0xff51afd7ed558ccd^uint64(len(x)), sum), n
	}
	return 0, -1 << 40 // not a canonical value: never held
}

func mix(h, x uint64) uint64 {
	h ^= x + 0x9e3779b97f4a7c15 + h<<6 + h>>2
	h *= 0xff51afd7ed558ccd
	return h ^ h>>33
}

// equalValue reports whether a and b are the same canonical JSON value.
func equalValue(a, b any) bool {
	if sameRef(a, b) {
		return true
	}
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !equalValue(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equalValue(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return false
}
