package host_test

import (
	"strings"
	"testing"
)

// A component declaring Fallthrough writes what its tag passed on with the
// spread modes and the operations of ui.Fallthrough's methods.
const boxTemplate = `{"name":"components.Box","params":[{"name":"Label","kind":"any"},{"name":"Fallthrough","kind":"attrs"}],"children":false,
	"ir":{"s":["<div"," class=\"","\"><b",">","|","</b></div>"],"d":[
		{"t":"spread","p":["Fallthrough"],"tag":"div","mode":"attrs"},
		{"t":"expr","x":{"op":"ftmerge","args":[{"p":["Fallthrough"]},{"lit":"card "},{"p":["Label"]}]},"esc":"attr"},
		{"t":"spread","p":["Fallthrough"],"tag":"b","mode":"all"},
		{"t":"expr","x":{"op":"ftclass","args":[{"p":["Fallthrough"]}]},"esc":"text"},
		{"t":"expr","x":{"op":"fthas","args":[{"p":["Fallthrough"]},{"lit":"id"}]},"esc":"text"}]}}`

func TestFallthroughFieldOps(t *testing.T) {
	ir := `{"s":["<main>","</main>"],"d":[{"t":"call","component":"components.Box","args":{"Label":{"lit":"x"},"Fallthrough":{"lit":null}},
		"fwd":[{"name":"class","x":{"lit":"mt-4 p-4"}},{"name":"id","x":{"lit":"a"}}],"children":null}]}`
	tr := renderPage(t, templatesManifest(ir, `[`+boxTemplate+`]`), `{"title":"T"}`)
	want := `<main><div id="a" class="card x mt-4 p-4"><b id="a" class="mt-4 p-4">mt-4 p-4|true</b></div></main>`
	if got := html(tr); !strings.Contains(got, `<div id="a" class="card x mt-4 p-4">`) || !strings.Contains(got, `mt-4 p-4|true`) {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
