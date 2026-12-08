package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

// A slot is markup the caller writes, rendered by the component with the
// values it passes, in the caller's scope; one left out shows the fallback.
const gridTemplate = `{"name":"components.Grid","params":[{"name":"rows","kind":"list"},{"name":"Columns","kind":"list"},{"name":"Footer","kind":"slot"},{"name":"Row","kind":"slot"}],"children":false,
	"ir":{"s":["<table>","","<tr>","</tr></table>"],"d":[
		{"t":"for","over":["rows"],"as":"r","index":"i","key":null,"tree":{"s":["<tr>","","</tr>"],"d":[
			{"t":"for","over":["Columns"],"as":"c","key":null,"tree":{"s":["<td>","</td>"],"d":[{"t":"cslot","p":["c","Cell"],"args":[{"p":["r"]},{"p":["i"]}]}]}},
			{"t":"cslot","p":["Row"],"args":[{"p":["r"]}]}]}},
		{"t":"if","c":{"op":"has","args":[{"p":["Footer"]}]},"then":{"s":["<tfoot>","</tfoot>"],"d":[{"t":"cslot","p":["Footer"]}]},"else":null},
		{"t":"cslot","p":["Footer"],"fallback":{"s":["<i>none</i>"],"d":[]}}]}}`

func TestSlotsRender(t *testing.T) {
	ir := `{"s":["<main>","</main>"],"d":[
		{"t":"call","component":"components.Grid","args":{
			"rows":{"p":["items"]},
			"Columns":{"op":"list","args":[
				{"op":"object","args":[{"lit":"Cell"},{"slot":{"tree":{"s":["<b>","-","</b>"],"d":[{"t":"v","p":["r","name"],"esc":"text"},{"t":"expr","x":{"op":"+","args":[{"p":["n"]},{"lit":1}]},"esc":"text"}]},"let":["r","n"]}}]}]},
			"Footer":{"lit":null},
			"Row":{"slot":{"tree":{"s":["<u>","</u>"],"d":[{"t":"v","p":["title"],"esc":"text"}]},"let":["x"]}}},
		 "children":null}]}`
	m := templatesManifest(ir, `[`+gridTemplate+`]`)
	tr := renderPage(t, m, `{"title":"T","items":[{"id":1,"name":"A"},{"id":2,"name":"B"}]}`)
	want := `<main><table><tr><td><b>A-1</b></td><u>T</u></tr><tr><td><b>B-2</b></td><u>T</u></tr><tr><i>none</i></tr></table></main>`
	if got := html(tr); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestSlotsFooterHas(t *testing.T) {
	ir := `{"s":["<main>","</main>"],"d":[
		{"t":"call","component":"components.Grid","args":{"rows":{"lit":null},"Columns":{"lit":null},"Row":{"lit":null},
			"Footer":{"slot":{"tree":{"s":["<p>","</p>"],"d":[{"t":"v","p":["title"],"esc":"text"}]}}}},"children":null}]}`
	m := templatesManifest(ir, `[`+gridTemplate+`]`)
	tr := renderPage(t, m, `{"title":"T","items":[]}`)
	if got, want := html(tr), `<main><table><tfoot><p>T</p></tfoot><tr><p>T</p></tr></table></main>`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestSlotsRefused(t *testing.T) {
	for _, c := range []struct{ name, ir, want string }{
		{"a slot outside a call", `{"s":["<main>","</main>"],"d":[{"t":"cslot","p":["nope"]}]}`, "nope"},
		{"unbalanced slot tree", `{"s":["<main>","</main>"],"d":[{"t":"call","component":"components.Grid","args":{"rows":{"lit":null},"Columns":{"lit":null},"Row":{"lit":null},"Footer":{"slot":{"tree":{"s":["<p>"],"d":[]}}}},"children":null}]}`, "closes what it opens"},
		{"a slot name that isn't a name", `{"s":["<main>","</main>"],"d":[{"t":"call","component":"components.Grid","args":{"rows":{"lit":null},"Columns":{"lit":null},"Row":{"lit":null},"Footer":{"slot":{"tree":{"s":["x"],"d":[]},"let":["1"]}}},"children":null}]}`, "isn't a name"},
		{"an unknown member", `{"s":["<main>","</main>"],"d":[{"t":"call","component":"components.Grid","args":{"Footer":{"slot":{"tree":{"s":["x"],"d":[]},"x":1}}},"children":null}]}`, `"x"`},
	} {
		_, err := host.DecodeManifest([]byte(templatesManifest(c.ir, `[`+gridTemplate+`]`)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

// A markup func is a let of a slot: called by a cslot of its name, with the
// values it takes; a list literal is an argument of a list param.
func TestMarkupFuncLet(t *testing.T) {
	ir := `{"s":["<main>","","","</main>"],"d":[
		{"t":"let","name":"card","x":{"slot":{"let":["p"],"tree":{"s":["<b>","</b>"],"d":[{"t":"v","p":["p"],"esc":"text"}]}}}},
		{"t":"cslot","p":["card"],"args":[{"p":["title"]}]},
		{"t":"call","component":"components.Grid","args":{"rows":{"lit":["x","y"]},"Columns":{"lit":null},"Footer":{"lit":null},"Row":{"p":["card"]}},"children":null}]}`
	m := templatesManifest(ir, `[`+gridTemplate+`]`)
	tr := renderPage(t, m, `{"title":"T"}`)
	if got, want := html(tr), `<main><b>T</b><table><tr><b>x</b></tr><tr><b>y</b></tr><tr><i>none</i></tr></table></main>`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
