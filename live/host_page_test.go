package live_test

import (
	"context"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// Page titles and breadcrumbs (vuka-lang/web#183): a component's title
// and crumbs are read from its URL fields, as a Go page's Title() and
// Crumbs() are before its mount hook; a layout reads them as
// ui.PageTitle(ctx) and ui.PageCrumbs(ctx) compile, ["$page", …], and
// follows the page across a patch; the manifest's head and lang are
// checked.

const pageManifest = `{
  "v": 0,
  "name": "rooms",
  "lang": "sw",
  "head": {"s": ["<link rel=\"icon\" href=\"/favicon.ico\">"], "d": []},
  "layouts": [{"name": "shell", "ir": {
    "s": ["<div class=\"shell\"><ol>", "</ol><h1>", "</h1>", "</div>"],
    "d": [
      {"t": "for", "over": ["$page", "crumbs"], "as": "c", "tree": {
        "s": ["<li>", "</li>"],
        "d": [{"t": "if", "c": ["c", "Href"],
          "then": {"s": ["<a href=\"", "\">", "</a>"], "d": [{"t": "v", "p": ["c", "Href"], "esc": "attr"}, {"t": "v", "p": ["c", "Label"], "esc": "text"}]},
          "else": {"s": ["<b>", "</b>"], "d": [{"t": "v", "p": ["c", "Label"], "esc": "text"}]}}]
      }},
      {"t": "v", "p": ["$page", "title"], "esc": "text"},
      {"t": "slot"}
    ]
  }}],
  "routes": [{"path": "/rooms/{room}", "component": "Room", "layouts": ["shell"]}],
  "components": [{
    "name": "Room",
    "ir": {"s": ["<main><p>", "</p></main>"], "d": [{"t": "v", "p": ["note"], "esc": "text"}]},
    "state": {"room": {"kind": "string", "url": "room"}, "tab": {"kind": "int", "url": "tab"}, "note": {"kind": "string"}},
    "events": ["Write"],
    "title": {"cat": [{"lit": "Room "}, {"p": ["room"]}, {"lit": " · "}, {"p": ["tab"]}]},
    "crumbs": [{"label": {"lit": "Rooms"}, "href": {"lit": "/rooms"}}, {"label": {"p": ["room"]}}]
  }]
}`

func TestHostPageTitle(t *testing.T) {
	m, err := host.DecodeManifest([]byte(pageManifest))
	if err != nil {
		t.Fatal(err)
	}
	if m.Lang != "sw" || m.HeadHTML() != `<link rel="icon" href="/favicon.ico">` {
		t.Fatalf("lang %q head %q", m.Lang, m.HeadHTML())
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Room": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["note"], st["room"] = "hello", "changed by mount" // what mount sets never titles the page
			return st, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Write": func(st map[string]any, _ []any) (map[string]any, error) { st["note"] = "written"; return st, nil },
		},
	}})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}

	// what a serving engine titles the document with: the URL's fields
	u, _ := url.Parse("/rooms/a%20b?tab=2")
	ctx := ui.WithPageURL(context.Background(), u, func(n string) string {
		if n == "room" {
			return "a b"
		}
		return ""
	})
	title, crumbs := app.Component("Room").PageInfo(ctx)
	if title != "Room a b · 2" || !reflect.DeepEqual(crumbs, []ui.Crumb{{Label: "Rooms", Href: "/rooms"}, {Label: "a b"}}) {
		t.Fatalf("PageInfo: %q %+v", title, crumbs)
	}

	c := hostClient(t, app, "/rooms/a?tab=2")
	want := `<div data-vk-id="c1" class="shell"><ol><li><a href="/rooms">Rooms</a></li><li><b>a</b></li></ol><h1>Room a · 2</h1><main><p>hello</p></main></div>`
	if got := c.HTML(); got != want {
		t.Fatalf("first render\ngot  %s\nwant %s", got, want)
	}
	if _, err := c.Event(ui.Event{Target: "c1:Write", Type: "click"}); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, "<h1>Room a · 2</h1>") || !strings.Contains(got, "written") {
		t.Fatalf("after an event: %s", got)
	}
	// a patch to another room: the header follows the page
	if _, err := c.Patch("/rooms/b"); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, "<h1>Room b · </h1>") || !strings.Contains(got, "<li><b>b</b></li>") {
		t.Fatalf("after a patch: %s", got)
	}
	if h := c.S.HTML(); h != c.HTML() {
		t.Fatalf("the client holds\n%s\nthe session renders\n%s", c.HTML(), h)
	}
}

func TestHostPageManifestErrors(t *testing.T) {
	for _, tc := range []struct{ old, new, want string }{
		{`{"p": ["room"]}, {"lit": " · "}`, `{"p": ["note"]}, {"lit": " · "}`, `field "note" isn't bound from the URL`},
		{`{"p": ["room"]}, {"lit": " · "}`, `{"p": ["nope"]}, {"lit": " · "}`, `declares no field "nope"`},
		{`"label": {"lit": "Rooms"}`, `"label": {"lit": {}}`, "a string, a number or a boolean"},
		{`"label": {"lit": "Rooms"}`, `"text": {"lit": "Rooms"}`, `unknown field "text"`},
		{`"lang": "sw"`, `"lang": "sw en"`, "isn't a language tag"},
		{`"lang": "sw"`, `"lang": ""`, `"lang": empty`},
		{`<link rel=\"icon\" href=\"/favicon.ico\">`, `<title>x</title>`, "the engine writes the document's title"},
		{`<link rel=\"icon\" href=\"/favicon.ico\">`, `<body>`, "a body> tag"},
		{`"d": []},`, `"d": [{"t":"v","p":["x"],"esc":"text"}]},`, "1 statics around 1 dynamics"},
		{`["$page", "title"]`, `["$page", "name"]`, "the page has a title and crumbs"},
	} {
		src := strings.Replace(pageManifest, tc.old, tc.new, 1)
		if src == pageManifest {
			t.Fatalf("%q isn't in the manifest", tc.old)
		}
		_, err := host.DecodeManifest([]byte(src))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.new, err, tc.want)
		}
	}
	// a head reading nothing but holding a dynamic: markup alone
	src := strings.Replace(pageManifest, `"head": {"s": ["<link rel=\"icon\" href=\"/favicon.ico\">"], "d": []}`,
		`"head": {"s": ["<meta name=\"x\" content=\"", "\">"], "d": [{"t":"v","p":["x"],"esc":"attr"}]}`, 1)
	if _, err := host.DecodeManifest([]byte(src)); err == nil || !strings.Contains(err.Error(), "markup alone") {
		t.Errorf("a dynamic head: %v", err)
	}
}
