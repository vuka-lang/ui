package ui

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// applySteps applies listSteps' steps to old, as the browser does.
func applySteps(t *testing.T, old []json.RawMessage, steps []byte) (out []json.RawMessage, moved int) {
	t.Helper()
	var sts []json.RawMessage
	if err := json.Unmarshal(steps, &sts); err != nil {
		t.Fatalf("steps %s: %v", steps, err)
	}
	i := 0
	taken := map[int]bool{}
	take := func(j int) {
		if taken[j] || j < 0 || j >= len(old) {
			t.Fatalf("steps %s take item %d twice or past the items", steps, j)
		}
		taken[j] = true
	}
	for _, st := range sts {
		var n int
		if json.Unmarshal(st, &n) == nil {
			if n < 0 {
				i -= n
				continue
			}
			if n == 0 {
				t.Fatalf("steps %s keep no items", steps)
			}
			for range n {
				take(i)
				out = append(out, old[i])
				i++
			}
			continue
		}
		var o map[string]json.RawMessage
		if err := json.Unmarshal(st, &o); err != nil {
			t.Fatalf("step %s: %v", st, err)
		}
		switch {
		case o["m"] != nil:
			var j int
			json.Unmarshal(o["m"], &j)
			take(j)
			moved++
			if o["u"] != nil {
				out = append(out, o["u"])
			} else {
				out = append(out, old[j])
			}
		case o["u"] != nil:
			take(i)
			out = append(out, o["u"])
			i++
		case o["n"] != nil:
			out = append(out, o["n"])
		default:
			t.Fatalf("step %s", st)
		}
	}
	return out, moved
}

func lisLen(xs []int) int {
	best := make([]int, len(xs))
	n := 0
	for i := range xs {
		best[i] = 1
		for j := range i {
			if xs[j] < xs[i] {
				best[i] = max(best[i], best[j]+1)
			}
		}
		n = max(n, best[i])
	}
	return n
}

func item(k string, v int) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"id":%q,"v":%d}`, k, v))
}

// The property: applying the steps to the old items gives the new ones,
// with each item kept or moved at most once, and the fewest moves — the
// kept items less a longest run of them already in order.
func TestListStepsProperty(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for n := range 2000 {
		size := r.IntN(14)
		keys := make([]string, size)
		vals := make([]json.RawMessage, size)
		for i := range keys {
			keys[i] = fmt.Sprint("k", i)
			vals[i] = item(keys[i], 0)
		}
		next := slices.Clone(keys)
		r.Shuffle(len(next), func(i, j int) { next[i], next[j] = next[j], next[i] })
		next = slices.DeleteFunc(next, func(string) bool { return r.IntN(4) == 0 })
		for k := range r.IntN(4) {
			at := r.IntN(len(next) + 1)
			next = slices.Insert(next, at, fmt.Sprint("n", n, "_", k))
		}
		nvals := make([]json.RawMessage, len(next))
		oldAt := map[string]int{}
		for i, k := range keys {
			oldAt[k] = i
		}
		var kept []int
		for j, k := range next {
			v := 0
			if r.IntN(3) == 0 {
				v = 1
			}
			nvals[j] = item(k, v)
			if i, ok := oldAt[k]; ok {
				kept = append(kept, i)
			}
		}
		steps, ok := listSteps(keys, next, vals, nvals)
		if !ok {
			t.Fatalf("%v → %v: refused", keys, next)
		}
		got, moved := applySteps(t, vals, steps)
		if fmt.Sprint(got) != fmt.Sprint(nvals) {
			t.Fatalf("%v → %v: steps %s give\n%s, want\n%s", keys, next, steps, got, nvals)
		}
		if want := len(kept) - lisLen(kept); moved != want {
			t.Fatalf("%v → %v: steps %s move %d, the fewest is %d", keys, next, steps, moved, want)
		}
	}
}

func TestListSteps(t *testing.T) {
	ks := func(s string) []string { return strings.Fields(s) }
	vs := func(s string, changed ...string) []json.RawMessage {
		var out []json.RawMessage
		for _, k := range strings.Fields(s) {
			v := 0
			if slices.Contains(changed, k) {
				v = 1
			}
			out = append(out, item(k, v))
		}
		return out
	}
	for _, c := range []struct {
		old, new string
		changed  []string
		want     string
	}{
		{"a b c", "a b c", nil, `[3]`},
		{"a b c", "a c", nil, `[1,-1,1]`},
		{"a b c", "a b", nil, `[2]`}, // the rest go with the cursor's end
		{"a b c", "c a b", nil, `[{"m":2},2]`},
		{"a b c", "b a c", nil, `[{"m":1},1,-1,1]`},
		{"a b", "a x b", nil, `[1,{"n":{"id":"x","v":0}},1]`},
		{"a b c", "a b c", []string{"b"}, `[1,{"u":{"id":"b","v":1}},1]`},
		{"a b c", "c a b", []string{"c"}, `[{"m":2,"u":{"id":"c","v":1}},2]`},
		{"", "x", nil, `[{"n":{"id":"x","v":0}}]`},
		{"a", "", nil, `[]`},
	} {
		got, ok := listSteps(ks(c.old), ks(c.new), vs(c.old), vs(c.new, c.changed...))
		if !ok || string(got) != c.want {
			t.Errorf("%q → %q: %s %v, want %s", c.old, c.new, got, ok, c.want)
		}
	}
	if _, ok := listSteps(ks("a a"), ks("a"), vs("a a"), vs("a")); ok {
		t.Error("a repeated old key took steps")
	}
	if _, ok := listSteps(ks("a"), ks("a a"), vs("a"), vs("a a")); ok {
		t.Error("a repeated new key took steps")
	}
}

// itemKeys reads keys from a list prop's JSON, at a field path; anything
// else isn't a keyed list.
func TestItemKeys(t *testing.T) {
	ok, keys, _ := itemKeys(json.RawMessage(`[{"id":1,"x":{"k":"a"}},{"id":"1","x":{"k":"b"}}]`), []string{"id"})
	if !ok || fmt.Sprint(keys) != `[1 "1"]` {
		t.Errorf("by id: %v %q", ok, keys)
	}
	if ok, keys, _ = itemKeys(json.RawMessage(`[{"x":{"k":"a"}},{"x":{"k":"b"}}]`), []string{"x", "k"}); !ok || fmt.Sprint(keys) != `["a" "b"]` {
		t.Errorf("by path: %v %q", ok, keys)
	}
	for _, raw := range []string{`[1,2]`, `[{"x":1},{"id":2}]`, `{"id":1}`} {
		if ok, _, _ := itemKeys(json.RawMessage(raw), []string{"id"}); ok {
			t.Errorf("%s has keys", raw)
		}
	}
	if ok, keys, _ := itemKeys(json.RawMessage(`null`), []string{"id"}); !ok || keys != nil {
		t.Error("a nil list is an empty one")
	}
}
