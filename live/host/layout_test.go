package host_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

const shellIR = `{"s":["<div class=\"shell\"><h1>","</h1><main>","</main></div>"],"d":[{"t":"v","p":["title"],"esc":"text"},{"t":"slot"}]}`

// layouts is a manifest of component C (state title and n) at / in the
// layouts given, the route's chain and guards the JSON given.
func layouts(ls, route string) string {
	return `{"v":0,"name":"app","layouts":[` + ls + `],"routes":[{"path":"/","component":"C"` + route + `}],` +
		`"components":[{"name":"C","ir":` + okIR + `,"state":{"title":{"kind":"string"},"n":{"kind":"int"}},"events":["Add"]}]}`
}

func TestDecodeLayouts(t *testing.T) {
	m := hosttest.LayoutApp()
	if len(m.Layouts) != 2 || m.Layouts[0].Name != "site" || strings.Join(m.Routes[0].Layouts, ",") != "site,panel" || strings.Join(m.Routes[2].Guards, ",") != "signed_in,owner" {
		t.Fatalf("%+v", m)
	}
	// a manifest without layouts or guards marshals as it did
	b, err := json.Marshal(hosttest.App())
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); strings.Contains(s, `"layouts"`) || strings.Contains(s, `"guards"`) {
		t.Fatalf("%s", s)
	}
	if _, err := host.DecodeManifest([]byte(layouts(`{"name":"shell","ir":`+shellIR+`}`, `,"layouts":["shell"],"guards":["signed_in"]`))); err != nil {
		t.Fatal(err)
	}
}

// A malformed layout, chain or guard list is an error naming what is
// wrong.
func TestDecodeLayoutErrors(t *testing.T) {
	slotIn := func(tree string) string { return `{"name":"shell","ir":` + tree + `}` }
	for _, tc := range []struct{ ls, route, want string }{
		{slotIn(shellIR), `,"layouts":["shel"]`, `routes[0] (/): layout "shel" isn't one the manifest declares (layouts), did you mean shell?`},
		{slotIn(shellIR), `,"layouts":["shell","shell"]`, `layout shell twice in the chain`},
		{slotIn(shellIR) + `,` + slotIn(shellIR), ``, `layouts[1] (shell): a second layout named shell`},
		{`{"name":"","ir":` + shellIR + `}`, ``, `layouts[0]: "" isn't a layout's name`},
		{`{"name":"shell"}`, ``, `layouts[0] (shell): missing "ir"`},
		{`{"name":"shell","ir":` + shellIR + `,"state":{}}`, ``, `layouts[0]: json: unknown field "state"`},
		{slotIn(`{"s":["<main>","</main>"],"d":[{"t":"v","p":["title"],"esc":"text"}]}`), ``, `layouts[0] (shell).ir: a layout has one slot ({"t":"slot"}), where the page renders; this one has 0`},
		{slotIn(`{"s":["<main>","","</main>"],"d":[{"t":"slot"},{"t":"slot"}]}`), ``, `layouts[0] (shell).ir.d[1] (slot): a second slot`},
		{slotIn(`{"s":["<main>","</main>"],"d":[{"t":"if","c":["n"],"then":{"s":["",""],"d":[{"t":"slot"}]},"else":null}]}`), ``, `ir.d[0] (if).then.d[0] (slot): a layout's slot renders outside any if or for`},
		{slotIn(`{"s":["<main>","</main>"],"d":[{"t":"for","over":["xs"],"as":"x","tree":{"s":["",""],"d":[{"t":"slot"}]}}]}`), ``, `a layout's slot renders outside any if or for`},
		{slotIn(`{"s":["<main class=\"","\">","</main>"],"d":[{"t":"slot"},{"t":"slot"}]}`), ``, `ir.d[0] (slot): a slot renders between tags, not the value of class on <main>`},
		{slotIn(`{"s":["<main><button","></button>","</main>"],"d":[{"t":"send","event":"Add"},{"t":"slot"}]}`), ``, `a layout binds no events: layouts are stateless (bind Add in the page)`},
		{slotIn(`{"s":["<main>","","</main>"],"d":[{"t":"v","p":["user"],"esc":"text"},{"t":"slot"}]}`), `,"layouts":["shell"]`, `routes[0] (/): layout shell reads user, which component C's state doesn't declare`},
		{slotIn(`{"s":["<main>","","</main>"],"d":[{"t":"slot","p":["x"]},{"t":"slot"}]}`), ``, `unknown field "p"`},
		{slotIn(shellIR), `,"guards":["signed in"]`, `routes[0] (/).guards: "signed in" isn't a guard's name`},
		{slotIn(shellIR), `,"guards":["a","a"]`, `routes[0] (/).guards: a twice`},
	} {
		_, err := host.DecodeManifest([]byte(layouts(tc.ls, tc.route)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %s:\ngot  %v\nwant …%s…", tc.ls, tc.route, err, tc.want)
		}
	}
	// a slot in a component's tree
	m := `{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":{"s":["<p>","</p>"],"d":[{"t":"slot"}]},"state":{},"events":[]}]}`
	if _, err := host.DecodeManifest([]byte(m)); err == nil || !strings.Contains(err.Error(), "components[0] (C).ir.d[0] (slot): a slot renders only in a layout's tree") {
		t.Errorf("got %v", err)
	}
}

// A layout renders against the page's state, its slot the page's tree.
func TestRenderLayoutStandalone(t *testing.T) {
	m := hosttest.LayoutApp()
	app, err := host.NewApp(m, hosttest.NewFake(hosttest.LayoutBehaviors()))
	if err != nil {
		t.Fatal(err)
	}
	if tag := app.Tag("/nope"); tag != nil {
		t.Fatal("a tag of no route")
	}
	if tag := app.Tag("/"); tag == nil || tag.Def().Name != "Dash" {
		t.Fatalf("%+v", tag)
	}
}
