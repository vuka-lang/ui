package host_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
)

// templatesManifest is a manifest of one component, Page, rendering ir
// over state fields a, items and title, with the templates.
func templatesManifest(ir, templates string) string {
	return `{"v":0,"name":"app","routes":[{"path":"/","component":"Page"}],
	"components":[{"name":"Page","ir":` + ir + `,"state":{"a":{"kind":"any"},"items":{"kind":"any"},"title":{"kind":"string"}},"events":["Like","Open"]}],
	"templates":` + templates + `}`
}

const cardTemplate = `{"name":"components.Card","params":[{"name":"title","kind":"any"},{"name":"tags","kind":"list"}],"children":true,
	"ir":{"s":["<article class=\"card\"><h2>","</h2><ul>","</ul><div>","</div></article>"],"d":[
		{"t":"v","p":["title"],"esc":"text"},
		{"t":"for","over":["tags"],"as":"title","key":null,"tree":{"s":["<li>","</li>"],"d":[{"t":"v","p":["title"],"esc":"text"}]}},
		{"t":"children"}]}}`

const badgeTemplate = `{"name":"components.Badge","params":[{"name":"n","kind":"any"}],"children":false,
	"ir":{"s":["<b","><i>","</i></b>"],"d":[{"t":"send","event":"Like","args":[{"p":["n"]}]},{"t":"v","p":["n"],"esc":"text"}]}}`

func renderPage(t *testing.T, manifest string, st string) *ui.Tree {
	t.Helper()
	m, err := host.DecodeManifest([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := host.Render(m.Components[0].IR, state(t, st), "c1")
	if err != nil {
		t.Fatal(err)
	}
	checkAligned(t, tr)
	return tr
}

// A call renders the template's tree against its args, read in the
// caller's scope; its content renders where the template holds children,
// in the caller's scope — its loops included — however the template names
// its own; a template's loop shadows its param inside the loop.
func TestTemplateRender(t *testing.T) {
	ir := `{"s":["<main>","","</main>"],"d":[
		{"t":"for","over":["items"],"as":"it","key":["id"],"tree":{"s":["",""],"d":[
			{"t":"call","component":"components.Card","args":{"title":{"p":["it","name"]},"tags":{"p":["it","tags"]}},
			 "children":{"s":["<p>","/","</p>",""],"d":[{"t":"v","p":["it","note"],"esc":"text"},{"t":"v","p":["title"],"esc":"text"},
			   {"t":"call","component":"components.Badge","args":{"n":{"p":["it","id"]}},"children":null}]}}]}},
		{"t":"call","component":"components.Card","args":{"title":{"lit":"<none>"},"tags":{"lit":null}},"children":null}]}`
	m := templatesManifest(ir, `[`+cardTemplate+`,`+badgeTemplate+`]`)
	tr := renderPage(t, m, `{"title":"Page","items":[{"id":1,"name":"A","note":"n1","tags":["x","y"]},{"id":2,"name":"B","note":"n2","tags":[]}]}`)
	want := `<main>` +
		`<article class="card"><h2>A</h2><ul><li>x</li><li>y</li></ul><div><p>n1/Page</p><b data-vk-js-click="[[&#34;push&#34;,{&#34;h&#34;:&#34;c1:Like&#34;,&#34;args&#34;:[1]}]]"><i>1</i></b></div></article>` +
		`<article class="card"><h2>B</h2><ul></ul><div><p>n2/Page</p><b data-vk-js-click="[[&#34;push&#34;,{&#34;h&#34;:&#34;c1:Like&#34;,&#34;args&#34;:[2]}]]"><i>2</i></b></div></article>` +
		`<article class="card"><h2>&lt;none&gt;</h2><ul></ul><div></div></article>` +
		`</main>`
	if got := html(tr); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// Every call of a template is a tree with the template's statics — the
// one slice, under one fingerprint — so a session interns them once; its
// children are trees with their caller's statics.
func TestTemplateStaticsShared(t *testing.T) {
	ir := `{"s":["<main>","","</main>"],"d":[
		{"t":"for","over":["items"],"as":"it","key":null,"tree":{"s":["",""],"d":[
			{"t":"call","component":"components.Card","args":{"title":{"p":["it"]},"tags":{"lit":null}},"children":{"s":["<em>","</em>"],"d":[{"t":"v","p":["it"],"esc":"text"}]}}]}},
		{"t":"call","component":"components.Card","args":{"title":{"p":["title"]},"tags":{"p":["items"]}},"children":null}]}`
	tr := renderPage(t, templatesManifest(ir, `[`+cardTemplate+`]`), `{"title":"T","items":["a","b","c"]}`)
	var cards, kids []*ui.Tree
	for _, it := range tr.Dyn[0].(*ui.TreeList).Items {
		c := it.Dyn[0].(*ui.Tree)
		cards = append(cards, c)
		kids = append(kids, c.Dyn[2].(*ui.TreeList).Items[0])
	}
	cards = append(cards, tr.Dyn[1].(*ui.Tree))
	for i, c := range cards {
		if c.Key != cards[0].Key || &c.Statics[0] != &cards[0].Statics[0] {
			t.Fatalf("call %d: key %#x statics %p, call 0: %#x %p", i, c.Key, &c.Statics[0], cards[0].Key, &cards[0].Statics[0])
		}
	}
	for _, k := range kids {
		if k.Key != kids[0].Key || &k.Statics[0] != &kids[0].Statics[0] || k.Key == cards[0].Key {
			t.Fatalf("children trees: %#x, %#x; the card's %#x", k.Key, kids[0].Key, cards[0].Key)
		}
	}
	if l := cards[3].Dyn[2].(*ui.TreeList); len(l.Items) != 0 {
		t.Fatalf("a call without content renders %d children", len(l.Items))
	}
	if tr.Key == cards[0].Key {
		t.Fatal("the page and the template share a fingerprint")
	}
}

// A template forwards its own content into a call in its tree: children
// inside a call's content is the enclosing template's, rendered in its
// caller's scope.
func TestTemplateForwardsChildren(t *testing.T) {
	layout := `{"name":"components.Layout","params":[{"name":"heading","kind":"any"}],"children":true,
		"ir":{"s":["<div class=\"layout\">","</div>"],"d":[
			{"t":"call","component":"components.Card","args":{"title":{"p":["heading"]},"tags":{"lit":null}},"children":{"s":["<section>","</section>"],"d":[{"t":"children"}]}}]}}`
	ir := `{"s":["",""],"d":[{"t":"call","component":"components.Layout","args":{"heading":{"p":["title"]}},"children":{"s":["<p>","</p>"],"d":[{"t":"v","p":["a"],"esc":"text"}]}}]}`
	tr := renderPage(t, templatesManifest(ir, `[`+cardTemplate+`,`+layout+`]`), `{"title":"T","a":"page's a"}`)
	if got, want := html(tr), `<div class="layout"><article class="card"><h2>T</h2><ul></ul><div><section><p>page&#39;s a</p></section></div></article></div>`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// A template rendering itself stops where its values stop it; one that
// doesn't fails the render at MaxCallDepth, naming the template.
func TestTemplateRecursion(t *testing.T) {
	tree := `{"name":"components.Tree","params":[{"name":"node","kind":"object"}],"children":false,
		"ir":{"s":["<li>","","</li>"],"d":[{"t":"v","p":["node","label"],"esc":"text"},
			{"t":"if","c":["node","kids"],"then":{"s":["<ul>","</ul>"],"d":[
				{"t":"for","over":["node","kids"],"as":"k","key":null,"tree":{"s":["",""],"d":[
					{"t":"call","component":"components.Tree","args":{"node":{"p":["k"]}},"children":null}]}}]},"else":null}]}}`
	m := templatesManifest(`{"s":["<ul>","</ul>"],"d":[{"t":"call","component":"components.Tree","args":{"node":{"p":["a"]}},"children":null}]}`, `[`+tree+`]`)
	tr := renderPage(t, m, `{"a":{"label":"root","kids":[{"label":"x","kids":[{"label":"y"}]},{"label":"z"}]}}`)
	if got, want := html(tr), `<ul><li>root<ul><li>x<ul><li>y</li></ul></li><li>z</li></ul></li></ul>`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}

	deep := map[string]any{"label": "leaf"}
	for range host.MaxCallDepth + 5 {
		deep = map[string]any{"label": "n", "kids": []any{deep}}
	}
	mm, err := host.DecodeManifest([]byte(m))
	if err != nil {
		t.Fatal(err)
	}
	_, err = host.Render(mm.Components[0].IR, map[string]any{"a": deep}, "c1")
	var re *host.RenderError
	if !errors.As(err, &re) || !strings.Contains(err.Error(), "calls nest deeper than 64: components.Tree renders itself") {
		t.Fatalf("got %v", err)
	}

	shallow := map[string]any{"label": "leaf"}
	for range host.MaxCallDepth - 1 {
		shallow = map[string]any{"label": "n", "kids": []any{shallow}}
	}
	if _, err := host.Render(mm.Components[0].IR, map[string]any{"a": shallow}, "c1"); err != nil {
		t.Fatalf("%d nested calls: %v", host.MaxCallDepth, err)
	}
}

// A manifest's templates and calls are checked when it is decoded; each
// error names what is wrong.
func TestTemplateManifestErrors(t *testing.T) {
	call := func(args, children string) string {
		return `{"s":["<main>","</main>"],"d":[{"t":"call","component":"components.Card","args":` + args + `,"children":` + children + `}]}`
	}
	okArgs := `{"title":{"p":["title"]},"tags":{"p":["items"]}}`
	for _, tc := range []struct{ ir, templates, want string }{
		{call(okArgs, "null"), `[]`, `components[0] (Page).ir.d[0] (call): template "components.Card" isn't one the manifest declares (templates)`},
		{call(`{"title":{"p":["title"]}}`, "null"), `[` + cardTemplate + `]`, `.ir.d[0] (call).args: missing components.Card's param "tags"`},
		{call(`{"title":{"p":["title"]},"tags":{"p":["items"]},"x":{"lit":1}}`, "null"), `[` + cardTemplate + `]`, `.args: components.Card has no param "x"`},
		{call(`{"title":{"p":["title"]},"tags":{"lit":"a,b"}}`, "null"), `[` + cardTemplate + `]`, `.args.tags: a string, and components.Card's tags is a list param: a path or null`},
		{call(`{"title":{"p":["nope"]},"tags":{"lit":null}}`, "null"), `[` + cardTemplate + `]`, `.args.title: path nope: the component's state declares no field "nope"`},
		{call(`{"n":{"lit":1}}`, `{"s":["x"],"d":[]}`), `[` + strings.Replace(badgeTemplate, "Badge", "Card", 1) + `]`, `.children: components.Card renders no children`},
		{call(okArgs, `{"s":["<p>","</p>"],"d":[{"t":"v","p":["zzz"],"esc":"text"}]}`), `[` + cardTemplate + `]`, `.children.d[0] (v): path zzz: the component's state declares no field "zzz"`},
		{call(okArgs, `{"s":["<p>"],"d":[]}`), `[` + cardTemplate + `]`, `.children: it ends inside <p>`},
		{`{"s":["<p title=\"","\"></p>"],"d":[{"t":"call","component":"components.Card","args":` + okArgs + `,"children":null}]}`, `[` + cardTemplate + `]`, `a call renders in text, not the value of title on <p>`},
		{`{"s":["<p>","</p>"],"d":[{"t":"children"}]}`, `[]`, `children render in a template's tree, and this is a component's`},
		{`{"s":[""],"d":[]}`, `[{"name":"components.X","params":[],"children":false,"ir":{"s":["",""],"d":[{"t":"children"}]}}]`, `templates[0] (components.X).ir.d[0] (children): components.X renders its children, and declares none`},
		{`{"s":[""],"d":[]}`, `[{"name":"components.X","params":[],"children":false,"ir":{"s":["",""],"d":[{"t":"v","p":["a"],"esc":"text"}]}}]`, `path a: template components.X has no param "a"`},
		{`{"s":[""],"d":[]}`, `[{"name":"components.X","params":[{"name":"a","kind":"string"}],"children":false,"ir":{"s":[""],"d":[]}}]`, `params[0] (a): kind "string", not any, object or list`},
		{`{"s":[""],"d":[]}`, `[{"name":"components.X","params":[{"name":"children","kind":"any"}],"children":false,"ir":{"s":[""],"d":[]}}]`, `"children" isn't a param's name`},
		{`{"s":[""],"d":[]}`, `[{"name":"components.X","params":[],"children":false,"ir":{"s":[""],"d":[]}},{"name":"components.X","params":[],"children":false,"ir":{"s":[""],"d":[]}}]`, `templates[1] (components.X): a second template named components.X`},
		{`{"s":[""],"d":[]}`, `[{"name":"a..b","params":[],"children":false,"ir":{"s":[""],"d":[]}}]`, `name "a..b" isn't a component's`},
		{`{"s":[""],"d":[]}`, `[{"name":"components.X","params":[],"children":false,"ir":{"s":[""],"d":[]},"slots":[]}]`, `templates[0]: json: unknown field "slots"`},
		{`{"s":[""],"d":[]}`, `[{"name":"components.X","params":[],"children":false}]`, `templates[0] (components.X): missing "ir"`},
		{`{"s":["",""],"d":[{"t":"call","component":"components.Badge","args":{"n":{"lit":1}},"children":null}]}`,
			`[` + strings.Replace(badgeTemplate, `"event":"Like"`, `"event":"Delete"`, 1) + `]`, `components.Badge sends event "Delete", which the component doesn't declare (events)`},
		{`{"s":["",""],"d":[{"t":"call","component":"components.Card","args":{},"children":null,"slot":1}]}`, `[]`, `unknown field "slot"`},
		{`{"s":["",""],"d":[{"t":"call","component":"components.Card","children":null}]}`, `[]`, `(call): missing "args"`},
		{`{"s":["",""],"d":[{"t":"call","component":"components.Card","args":[],"children":null}]}`, `[]`, `.args: want an object of the params' values`},
		{`{"s":["",""],"d":[{"t":"children","x":1}]}`, `[]`, `(children): unknown field "x"`},
	} {
		_, err := host.DecodeManifest([]byte(templatesManifest(tc.ir, tc.templates)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s\n%s:\n  got  %v\n  want …%s…", tc.ir, tc.templates, err, tc.want)
		}
	}
}

// A template's events reach the page rendering it through the templates
// that call it, and are checked against that page's: a template calling
// one that sends Delete can't render in a page without Delete.
func TestTemplateEventsTransitive(t *testing.T) {
	wrap := `{"name":"components.Wrap","params":[],"children":false,"ir":{"s":["<div>","</div>"],"d":[{"t":"call","component":"components.Badge","args":{"n":{"lit":1}},"children":null}]}}`
	badge := strings.Replace(badgeTemplate, `"event":"Like"`, `"event":"Delete"`, 1)
	_, err := host.DecodeManifest([]byte(templatesManifest(`{"s":["",""],"d":[{"t":"call","component":"components.Wrap","args":{},"children":null}]}`, `[`+wrap+`,`+badge+`]`)))
	if err == nil || !strings.Contains(err.Error(), `components.Wrap sends event "Delete"`) {
		t.Fatalf("got %v", err)
	}
}

// A tree with calls marshals back to the IR it was; a call decoded
// outside a manifest doesn't render.
func TestTemplateRoundTrip(t *testing.T) {
	src := `{"s":["<main>","","</main>"],"d":[{"t":"call","component":"components.Card","args":{"tags":{"lit":null},"title":{"p":["title"]}},"children":{"s":["<i>","</i>"],"d":[{"t":"v","p":["a"],"esc":"text"}]}},{"t":"call","component":"components.Card","args":{"tags":{"p":["items"]},"title":{"lit":"x"}},"children":null}]}`
	tr := decode(t, src)
	j, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	var x, y any
	json.Unmarshal([]byte(src), &x)
	json.Unmarshal(j, &y)
	xs, _ := json.Marshal(x)
	ys, _ := json.Marshal(y)
	if string(xs) != string(ys) {
		t.Fatalf("marshals as\n%s\nnot\n%s", ys, xs)
	}
	_, err = host.Render(tr, map[string]any{}, "c1")
	if err == nil || !strings.Contains(err.Error(), "the call isn't resolved") {
		t.Fatalf("got %v", err)
	}
	m, err := host.DecodeManifest([]byte(templatesManifest(src, `[`+cardTemplate+`]`)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.DecodeManifest(b); err != nil {
		t.Fatalf("a marshalled manifest doesn't decode: %v\n%s", err, b)
	}
}

// A call's argument may be an expression, read in the caller's scope.
func TestTemplateExprArg(t *testing.T) {
	ir := `{"s":["",""],"d":[{"t":"call","component":"components.Badge","args":{"n":{"op":"+","args":[{"p":["a"]},{"lit":1}]}},"children":null}]}`
	tr := renderPage(t, templatesManifest(ir, `[`+badgeTemplate+`]`), `{"a":4}`)
	if got := html(tr); !strings.Contains(got, `<i>5</i>`) {
		t.Fatalf("got %s", got)
	}
	link := `{"s":["",""],"d":[{"t":"call","component":"components.Badge","args":{"n":{"url":"home"}},"children":null}]}`
	lm := strings.Replace(templatesManifest(link, `[`+badgeTemplate+`]`), `"routes":[`, `"routes":[{"path":"/home","component":"Page","name":"home"},`, 1)
	if _, err := host.DecodeManifest([]byte(lm)); err != nil {
		t.Fatalf("a link is an argument: %v", err)
	}
	bad := `{"s":["",""],"d":[{"t":"call","component":"components.Badge","args":{"n":{"op":"+","args":[{"p":["nope"]},{"lit":1}]}},"children":null}]}`
	if _, err := host.DecodeManifest([]byte(templatesManifest(bad, `[`+badgeTemplate+`]`))); err == nil || !strings.Contains(err.Error(), "path nope") {
		t.Fatalf("an expression argument's paths are checked: %v", err)
	}
}

// A layout calls the manifest's templates as a component does; one the
// manifest lacks is named.
func TestLayoutCallsTemplates(t *testing.T) {
	plain := `{"name":"components.Plain","params":[{"name":"n","kind":"any"}],"children":false,"ir":{"s":["<i>","</i>"],"d":[{"t":"v","p":["n"],"esc":"text"}]}}`
	layout := func(component string) string {
		return `{"v":0,"name":"app","routes":[{"path":"/","component":"Page","layouts":["shell"]}],
		"layouts":[{"name":"shell","ir":{"s":["<nav>","</nav><main>","</main>"],"d":[{"t":"call","component":"` + component + `","args":{"n":{"op":"+","args":[{"p":["a"]},{"lit":1}]}},"children":null},{"t":"slot"}]}}],
		"components":[{"name":"Page","ir":{"s":["",""],"d":[{"t":"v","p":["a"],"esc":"text"}]},"state":{"a":{"kind":"any"}},"events":["Like"]}],
		"templates":[` + plain + `,` + badgeTemplate + `]}`
	}
	m, err := host.DecodeManifest([]byte(layout("components.Plain")))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.Layouts[0].Reads(), ","); got != "a" {
		t.Fatalf("reads %q", got)
	}
	if _, err := host.DecodeManifest([]byte(layout("components.Badge"))); err == nil || !strings.Contains(err.Error(), "sends event") {
		t.Fatalf("a layout binds no events: %v", err)
	}
	if _, err := host.DecodeManifest([]byte(layout("components.Nope"))); err == nil || !strings.Contains(err.Error(), `template "components.Nope" isn't one the manifest declares`) {
		t.Fatalf("got %v", err)
	}
}
