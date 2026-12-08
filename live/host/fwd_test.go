package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

// fwdCard is a template whose one element is its forward element: a class
// of its own, a role a caller replaces, content.
const fwdCard = `{"name":"components.Card","params":[],"children":true,
	"ir":{"s":["",""],"d":[{"t":"fwdel","tag":"div","all":false,"attrs":[
		{"name":"class","class":true,"tree":{"s":[" class=\"rounded border bg-card\""],"d":[]}},
		{"name":"role","or":true,"tree":{"s":[" role=\"region\""],"d":[]}}],
	 "kids":{"s":["",""],"d":[{"t":"children"}]}}]}}`

func fwdPage(call string) string {
	return templatesManifest(`{"s":["<main>","</main>"],"d":[`+call+`]}`, `[`+fwdCard+`]`)
}

// A call's attributes land on the forward element after its tag name, its
// class merged with the element's, an attribute of the element's it sets
// replacing it.
func TestFwdCallPassesAttributesOn(t *testing.T) {
	call := `{"t":"call","component":"components.Card","args":{},"fwd":[
		{"name":"id","x":{"lit":"billing"}},
		{"name":"class","x":{"lit":"bg-muted mt-4"}},
		{"name":"role","x":{"lit":"alert"}},
		{"name":"title","x":{"p":["title"]},"omit":true}],
	 "children":{"s":["<p>x</p>"],"d":[]}}`
	got := html(renderPage(t, fwdPage(call), `{"title":""}`))
	want := `<main><div id="billing" role="alert" class="rounded border bg-muted mt-4"><p>x</p></div></main>`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	got = html(renderPage(t, fwdPage(`{"t":"call","component":"components.Card","args":{},"children":null}`), `{"title":""}`))
	if want = `<main><div class="rounded border bg-card" role="region"></div></main>`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// asChild: the child is the forward element, taking its attributes: its
// class merged last, its own attributes kept.
func TestFwdAsChild(t *testing.T) {
	call := `{"t":"call","component":"components.Card","args":{},"fwd":[{"name":"id","x":{"lit":"c"}}],
	 "aschild":{"tag":"a","attrs":[{"name":"href","tree":{"s":[" href=\"/x\""],"d":[]}},{"name":"class","class":true,"tree":{"s":[" class=\"px-2 bg-red\""],"d":[]}}],
	            "kids":{"s":["go"],"d":[]}}}`
	got := html(renderPage(t, fwdPage(call), `{"title":""}`))
	want := `<main><a href="/x" class="rounded border px-2 bg-red" id="c" role="region">go</a></main>`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// Attrs: a template declaring it takes everything, its markup spreading it.
func TestFwdAttrsSpread(t *testing.T) {
	tpl := `{"name":"components.Field","params":[{"name":"Attrs","kind":"attrs"}],"children":false,
		"ir":{"s":["<input type=\"text\"",">"],"d":[{"t":"spread","p":["Attrs"],"tag":"input"}]}}`
	ir := `{"s":["",""],"d":[{"t":"call","component":"components.Field","args":{"Attrs":{"lit":null}},"fwd":[{"name":"id","x":{"lit":"e"}},{"name":"disabled","x":{"lit":true}}]}]}`
	got := html(renderPage(t, templatesManifest(ir, `[`+tpl+`]`), `{"title":""}`))
	if want := `<input type="text" id="e" disabled>`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestFwdDecodeErrors(t *testing.T) {
	for _, c := range []struct{ name, call, want string }{
		{"two values", `"fwd":[{"name":"id","x":{"lit":1},"parts":[{"lit":"a"}]}]`, "x, parts or tree, one of them"},
		{"no value", `"fwd":[{"name":"id"}]`, "x, parts or tree, one of them"},
		{"a bad name", `"fwd":[{"name":"i d","x":{"lit":1}}]`, "isn't an attribute's name"},
		{"an unknown member", `"fwd":[{"name":"id","y":1}]`, "unknown field"},
		{"a child with no tag", `"aschild":{"attrs":[],"kids":null}`, "aschild.tag"},
		{"a spread outside Attrs", `"fwd":[]`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := fwdPage(`{"t":"call","component":"components.Card","args":{},` + c.call + `}`)
			_, err := host.DecodeManifest([]byte(m))
			switch {
			case c.want == "" && err != nil:
				t.Fatal(err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
	bad := `{"name":"components.Bad","params":[],"children":false,"ir":{"s":["",""],"d":[{"t":"fwdel","tag":"div","attrs":[],"kids":null}]}}`
	if _, err := host.DecodeManifest([]byte(templatesManifest(`{"s":[""],"d":[]}`, `[`+bad+`]`))); err == nil || !strings.Contains(err.Error(), "has content") {
		t.Fatalf("a fwdel with no kids: %v", err)
	}
}
