package live

import (
	"math"
	"reflect"
	"testing"
)

type keyNode struct {
	Name string
	Next *keyNode
}

func keyOf(v any) (uint64, bool) {
	h, budget := newKeyHash(), keyBudget
	ok := h.value(reflect.ValueOf(v), 0, &budget)
	return uint64(h), ok
}

// A prop's hash is its value's: alike for equal values however they are
// held (a map's entries in any order, -0 and 0), apart for any difference
// a nested value holds, and no hash at all for a cyclic value.
func TestBroadcastKeyValue(t *testing.T) {
	m1 := map[string]int{}
	m2 := map[string]int{}
	for i, k := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		m1[k] = i
	}
	for i, k := range []string{"h", "g", "f", "e", "d", "c", "b", "a"} {
		m2[k] = 7 - i
	}
	alike := [][2]any{
		{m1, m2},
		{math.Copysign(0, -1), 0.0},
		{&keyNode{Name: "a", Next: &keyNode{Name: "b"}}, &keyNode{Name: "a", Next: &keyNode{Name: "b"}}},
		{[]any{1, "x"}, []any{1, "x"}},
		{func() {}, func() {}},
	}
	for _, c := range alike {
		a, oka := keyOf(c[0])
		b, okb := keyOf(c[1])
		if !oka || !okb || a != b {
			t.Errorf("%#v, %#v: hashes %x (%v), %x (%v), want alike", c[0], c[1], a, oka, b, okb)
		}
	}
	apart := [][2]any{
		{&keyNode{Name: "a", Next: &keyNode{Name: "b"}}, &keyNode{Name: "a", Next: &keyNode{Name: "c"}}},
		{[]string{"ab", "c"}, []string{"a", "bc"}},
		{[]any{1}, []any{int64(1)}},
		{[]int(nil), []int{}},
		{map[string]int{"a": 1, "b": 2}, map[string]int{"a": 2, "b": 1}},
	}
	for _, c := range apart {
		a, _ := keyOf(c[0])
		b, _ := keyOf(c[1])
		if a == b {
			t.Errorf("%#v, %#v: hash %x, want apart", c[0], c[1], a)
		}
	}
	cyc := &keyNode{Name: "a"}
	cyc.Next = cyc
	if _, ok := keyOf(cyc); ok {
		t.Error("a cyclic value hashed")
	}
}
