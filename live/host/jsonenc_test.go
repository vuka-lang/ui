package host

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// stdJSON is what marshal must equal: encoding/json's Encoder without HTML
// escaping, its newline dropped.
func stdJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

func checkMarshal(t *testing.T, v any) {
	t.Helper()
	want, werr := stdJSON(v)
	got, gerr := marshal(v)
	if (werr == nil) != (gerr == nil) || werr != nil && werr.Error() != gerr.Error() {
		t.Fatalf("%#v: error %v, encoding/json's %v", v, gerr, werr)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%#v:\n got %q\nwant %q", v, got, want)
	}
}

type marshaler struct{}

func (marshaler) MarshalJSON() ([]byte, error) { return []byte(`{"m": 1}`), nil }

// marshal writes encoding/json's bytes for every value, its fast path's
// and the rest.
func TestMarshalIsEncodingJSON(t *testing.T) {
	var all strings.Builder
	for c := 0; c < 0x80; c++ {
		all.WriteByte(byte(c))
	}
	vals := []any{
		nil, true, false, "", "a", "a b", `q"\`, all.String(), "<a href='x'>&amp;</a>",
		"\u2028\u2029", "héllo wörld ✓ 😀", "bad\xffutf8\xc3", "\xed\xa0\x80", "\u007f\u0080\u00a0\ufeff",
		0.0, math.Copysign(0, -1), 1.0, -1.0, 7.0, 1.5, -2.25, 0.1, 1e20, 1e21, 123456789e15, 1e-6, 1e-7,
		9.999999e-7, 1.2345e-10, -3e-300, 1e300, math.MaxFloat64, math.SmallestNonzeroFloat64, 1 << 53, 1<<53 + 2,
		math.NaN(), math.Inf(1), math.Inf(-1),
		0, 42, -7, int64(math.MaxInt64), int64(math.MinInt64),
		[]any{}, []any(nil), []any{1.0, "x", nil, []any{true}, map[string]any{"b": 1.0, "a": "y"}},
		map[string]any{}, map[string]any(nil), map[string]any{"z": 1.0, "a": nil, "é": "x", "\n": "\u2028", "": []any{}},
		map[string]any{"k1": 1.0, "k2": 2.0, "k3": 3.0, "k4": 4.0, "k5": 5.0, "k6": 6.0, "k7": 7.0, "k8": 8.0, "k9": 9.0, "k10": 10.0},
		json.RawMessage(`{"a":1,"b":[true,null,"x y"]}`), json.RawMessage(`{ "a" : 1 }`), json.RawMessage("\"\u2028\""),
		json.RawMessage(`"<&>"`), json.RawMessage(`{bad`), json.RawMessage(nil), json.RawMessage(`"a\"b \\"`),
		[]any{json.RawMessage(`[1, 2]`)}, map[string]any{"v": json.RawMessage(`{"x":"é"}`)},
		[]any{math.NaN()}, map[string]any{"m": marshaler{}}, []any{1.0, marshaler{}},
		[]string{"a"}, map[string]string{"b": "c"}, struct{ A int }{1}, float32(1.1), uint8(3), json.Number("12"),
		[]any{map[string]any{"v": map[string]any{"deep": []any{1e-9, -0.0, "t\tab"}}}},
	}
	for _, v := range vals {
		checkMarshal(t, v)
	}
}

func FuzzMarshalString(f *testing.F) {
	for _, s := range []string{"", "a", "\u2028", "\xff", "\"\\", "\x00\x1f\x7f", "😀"} {
		f.Add(s, 1.5)
	}
	f.Fuzz(func(t *testing.T, s string, x float64) {
		checkMarshal(t, s)
		checkMarshal(t, x)
		checkMarshal(t, map[string]any{s: []any{s, x}})
		checkMarshal(t, json.RawMessage(s))
	})
}

// The values a render marshals cost one allocation: the bytes returned.
func TestMarshalAllocs(t *testing.T) {
	var v any = []any{"c1:Save", map[string]any{"k": "c1:x:1", "v": 3.0}, true, nil}
	if n := testing.AllocsPerRun(100, func() { marshal(v) }); n > 1 {
		t.Errorf("marshal: %v allocations, want 1", n)
	}
	if n := testing.AllocsPerRun(100, func() { marshal("c1:Save") }); n > 1 {
		t.Errorf("marshal string: %v allocations, want 1", n)
	}
}
