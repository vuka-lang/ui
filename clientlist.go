package ui

import (
	"bytes"
	"encoding/json"
	"html"
	"strconv"
	"strings"
)

// A live parent's patch of a client component (client-components.md §5,
// §10): the server knows what the browser's mount holds and what it holds
// now, so instead of the attribute's text it sends what changed — each
// prop's new value, and a keyed list prop as the steps from its old order
// to its new one, which the browser applies to the prop and to the rows
// of a keyed range over it without a diff of its own.

// mountAttr starts a client component's mount attribute as a render
// tree's dynamic holds it.
const mountAttr = ` data-vk-c="`

// IsClientMount reports whether s, a render tree's dynamic, is a client
// component's mount attribute.
func IsClientMount(s string) bool { return strings.HasPrefix(s, mountAttr) }

// mountDoc is a mount attribute's value, read back.
type mountDoc struct {
	C  string                     `json:"c"`
	H  string                     `json:"h"`
	P  map[string]json.RawMessage `json:"p"`
	St json.RawMessage            `json:"st"`
	O  json.RawMessage            `json:"o"`
	K  json.RawMessage            `json:"k"`
	I  json.RawMessage            `json:"i"`
	Z  json.RawMessage            `json:"z"`
}

func readMount(s string) (*mountDoc, bool) {
	v, ok := strings.CutPrefix(s, mountAttr)
	if v, ok = strings.CutSuffix(v, `"`); !ok {
		return nil, false
	}
	var d mountDoc
	if json.Unmarshal([]byte(html.UnescapeString(v)), &d) != nil {
		return nil, false
	}
	return &d, true
}

// ClientMountPatch is the change from mount attribute old to new, both a
// render tree's dynamics, as the browser applies it to the attribute it
// holds: {"cp": {prop: change}}, each change {"v": value} or, for a keyed
// list prop, {"k": steps} (listSteps). false when the patch can't say it —
// another program, other states, helpers, server values (k), place (i)
// or prototypes (z), nothing it would shorten — and new is sent whole.
func ClientMountPatch(old, new string) ([]byte, bool) {
	a, ok := readMount(old)
	if !ok {
		return nil, false
	}
	b, ok := readMount(new)
	if !ok || a.C != b.C || a.H != b.H || !bytes.Equal(a.St, b.St) || !bytes.Equal(a.O, b.O) || !bytes.Equal(a.K, b.K) || !bytes.Equal(a.I, b.I) || !bytes.Equal(a.Z, b.Z) || len(a.P) != len(b.P) {
		return nil, false
	}
	programsMu.RLock()
	p := programs[b.C]
	programsMu.RUnlock()
	if p == nil {
		return nil, false
	}
	var out []byte
	for _, k := range p.props {
		ov, ok1 := a.P[k]
		nv, ok2 := b.P[k]
		if !ok1 || !ok2 {
			return nil, false
		}
		if bytes.Equal(ov, nv) {
			continue
		}
		if len(out) == 0 {
			out = append(out, `{"cp":{`...)
		} else {
			out = append(out, ',')
		}
		out = strconv.AppendQuote(out, k)
		out = append(out, ':')
		if path, ok := p.listKeys[k]; ok {
			if steps, ok := propSteps(ov, nv, path); ok && len(steps) < len(nv) {
				out = append(out, `{"k":`...)
				out = append(out, steps...)
				out = append(out, '}')
				continue
			}
		}
		out = append(out, `{"v":`...)
		out = append(out, nv...)
		out = append(out, '}')
	}
	if len(out) == 0 {
		return nil, false
	}
	out = append(out, "}}"...)
	if len(out) >= len(new) {
		return nil, false
	}
	return out, true
}

// propSteps is listSteps for a list prop's old and new JSON, its items
// keyed by the field at path.
func propSteps(old, new json.RawMessage, path []string) ([]byte, bool) {
	ok1, ov, ovals := itemKeys(old, path)
	ok2, nk, nvals := itemKeys(new, path)
	if !ok1 || !ok2 {
		return nil, false
	}
	return listSteps(ov, nk, ovals, nvals)
}

// itemKeys reads a list prop's JSON: each item's value and its key, the
// JSON of the field at path. false when it isn't a list of objects each
// holding a key.
func itemKeys(raw json.RawMessage, path []string) (bool, []string, []json.RawMessage) {
	if bytes.Equal(raw, []byte("null")) {
		return true, nil, nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return false, nil, nil
	}
	keys := make([]string, len(items))
	for i, it := range items {
		v := it
		for _, f := range path {
			var obj map[string]json.RawMessage
			if json.Unmarshal(v, &obj) != nil {
				return false, nil, nil
			}
			if v = obj[f]; v == nil {
				return false, nil, nil
			}
		}
		keys[i] = string(v)
	}
	return true, keys, items
}

// listSteps is the change from items oldVals, keyed oldKeys, to newVals,
// keyed newKeys, as steps the browser applies in order over the old items
// with a cursor: n > 0 the next n old items, unchanged; -n the next n
// skipped (gone, unless a move takes one); {"m": i} old item i, moved
// here, with "u" its new value when it changed; {"u": v} the next old item,
// now v; {"n": v} a new item. The items kept in place are a longest run
// of them already in order, so the fewest move. false when a key repeats.
func listSteps(oldKeys, newKeys []string, oldVals, newVals []json.RawMessage) ([]byte, bool) {
	at := make(map[string]int, len(oldKeys))
	for i, k := range oldKeys {
		if _, dup := at[k]; dup {
			return nil, false
		}
		at[k] = i
	}
	from := make([]int, len(newKeys))
	seen := make(map[string]bool, len(newKeys))
	for j, k := range newKeys {
		if seen[k] {
			return nil, false
		}
		seen[k] = true
		from[j] = -1
		if i, ok := at[k]; ok {
			from[j] = i
		}
	}
	stay := increasingRun(from)
	out := []byte{'['}
	n, keep, cur := 0, 0, 0
	sep := func() {
		if n > 0 {
			out = append(out, ',')
		}
		n++
	}
	flush := func() {
		if keep > 0 {
			sep()
			out = strconv.AppendInt(out, int64(keep), 10)
			keep = 0
		}
	}
	for j, i := range from {
		switch {
		case i < 0:
			flush()
			sep()
			out = append(append(append(out, `{"n":`...), newVals[j]...), '}')
		case stay[j]:
			if i > cur {
				flush()
				sep()
				out = strconv.AppendInt(out, int64(cur-i), 10)
			}
			cur = i + 1
			if bytes.Equal(oldVals[i], newVals[j]) {
				keep++
				continue
			}
			flush()
			sep()
			out = append(append(append(out, `{"u":`...), newVals[j]...), '}')
		default:
			flush()
			sep()
			out = strconv.AppendInt(append(out, `{"m":`...), int64(i), 10)
			if !bytes.Equal(oldVals[i], newVals[j]) {
				out = append(append(out, `,"u":`...), newVals[j]...)
			}
			out = append(out, '}')
		}
	}
	flush()
	return append(out, ']'), true
}

// increasingRun marks a longest increasing run of the non-negative values
// of xs.
func increasingRun(xs []int) []bool {
	var tails []int
	prev := make([]int, len(xs))
	for j, x := range xs {
		if x < 0 {
			continue
		}
		lo, hi := 0, len(tails)
		for lo < hi {
			if m := (lo + hi) / 2; xs[tails[m]] < x {
				lo = m + 1
			} else {
				hi = m
			}
		}
		prev[j] = -1
		if lo > 0 {
			prev[j] = tails[lo-1]
		}
		if lo == len(tails) {
			tails = append(tails, j)
		} else {
			tails[lo] = j
		}
	}
	out := make([]bool, len(xs))
	if len(tails) > 0 {
		for j := tails[len(tails)-1]; j >= 0; j = prev[j] {
			out[j] = true
		}
	}
	return out
}
