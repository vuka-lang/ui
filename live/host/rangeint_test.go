package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

// A loop over a count renders its body for 0 up to the count, the item
// the number, as a Go range over an integer.
func TestLoopOverACount(t *testing.T) {
	st := `{"n":3,"neg":-2,"l":[1,2]}`
	for _, tc := range []struct{ name, loop, want string }{
		{"a literal", `{"t":"for","count":{"lit":4},"as":"_","tree":{"s":["<i>x</i>"],"d":[]}}`, "<i>x</i><i>x</i><i>x</i><i>x</i>"},
		{"the number", `{"t":"for","count":{"p":["n"]},"as":"i","tree":{"s":["<b>","</b>"],"d":[{"t":"v","p":["i"],"esc":"text"}]}}`, "<b>0</b><b>1</b><b>2</b>"},
		{"an expression", `{"t":"for","count":{"op":"len","args":[{"p":["l"]}]},"as":"i","tree":{"s":["<b>","</b>"],"d":[{"t":"v","p":["i"],"esc":"text"}]}}`, "<b>0</b><b>1</b>"},
		{"the index name", `{"t":"for","count":{"lit":2},"as":"_","index":"k","tree":{"s":["<b>","</b>"],"d":[{"t":"v","p":["k"],"esc":"text"}]}}`, "<b>0</b><b>1</b>"},
		{"a negative count", `{"t":"for","count":{"p":["neg"]},"as":"_","tree":{"s":["x"],"d":[]}}`, ""},
		{"zero", `{"t":"for","count":{"lit":0},"as":"_","tree":{"s":["x"],"d":[]}}`, ""},
	} {
		tr := decode(t, `{"s":["<main>","</main>"],"d":[`+tc.loop+`]}`)
		out, err := host.Render(tr, state(t, st), "")
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if got := html(out); got != "<main>"+tc.want+"</main>" {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestLoopOverACountErrors(t *testing.T) {
	for _, tc := range []struct{ name, loop, state, want string }{
		{"not a number", `{"t":"for","count":{"p":["s"]},"as":"_","tree":{"s":["x"],"d":[]}}`, `{"s":"a"}`, "not a whole number"},
		{"a fraction", `{"t":"for","count":{"lit":1.5},"as":"_","tree":{"s":["x"],"d":[]}}`, `{}`, "not a whole number"},
		{"too many", `{"t":"for","count":{"lit":2000000},"as":"_","at":"p.html:3","tree":{"s":["x"],"d":[]}}`, `{}`, "beyond the 1000000 iterations"},
	} {
		tr := decode(t, `{"s":["<main>","</main>"],"d":[`+tc.loop+`]}`)
		_, err := host.Render(tr, state(t, tc.state), "")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	for _, bad := range []string{
		`{"t":"for","over":["l"],"count":{"lit":1},"as":"_","tree":{"s":["x"],"d":[]}}`,
		`{"t":"for","as":"_","tree":{"s":["x"],"d":[]}}`,
	} {
		if _, err := host.DecodeManifest([]byte(`{"v":0,"name":"a","routes":[{"path":"/","component":"P"}],"components":[{"name":"P","ir":{"s":["<main>","</main>"],"d":[` + bad + `]},"state":{"l":{"kind":"any"}},"events":[]}]}`)); err == nil || !strings.Contains(err.Error(), "list or a count") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

// A loop whose item is unused, over a path holding a number, counts: the
// compiler can't tell an integer from a list by its path.
func TestLoopOverANumberPath(t *testing.T) {
	tr := decode(t, `{"s":["<main>","","</main>"],"d":[{"t":"for","over":["n"],"as":"_","index":"i","tree":{"s":["<b>","</b>"],"d":[{"t":"v","p":["i"],"esc":"text"}]}},{"t":"for","over":["n"],"as":"_","tree":{"s":["<u>x</u>"],"d":[]}}]}`)
	out, err := host.Render(tr, state(t, `{"n":2}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := html(out), "<main><b>0</b><b>1</b><u>x</u><u>x</u></main>"; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	bad := decode(t, `{"s":["<main>","</main>"],"d":[{"t":"for","over":["n"],"as":"it","tree":{"s":["x"],"d":[]}}]}`)
	if _, err := host.Render(bad, state(t, `{"n":2}`), ""); err == nil || !strings.Contains(err.Error(), "not a list") {
		t.Fatalf("a number with an item named: %v", err)
	}
}
