package live_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// Template components in a live session: a page rendering a card per item,
// each card's content the page's markup, and a badge inside it whose send
// is the page's event.
const templatesApp = `{
  "v": 0,
  "name": "app",
  "routes": [{"path": "/", "component": "Board"}],
  "components": [{
    "name": "Board",
    "ir": {
      "s": ["<main><h1>", "</h1>", "<button class=\"add\"", ">add</button></main>"],
      "d": [
        {"t": "v", "p": ["title"], "esc": "text"},
        {"t": "for", "over": ["items"], "as": "it", "key": ["id"], "tree": {"s": ["", ""], "d": [
          {"t": "call", "component": "components.Card", "args": {"title": {"p": ["it", "name"]}, "tags": {"p": ["it", "tags"]}},
           "children": {"s": ["<p class=\"note\">", " on ", "</p>", ""], "d": [
             {"t": "v", "p": ["it", "note"], "esc": "text"},
             {"t": "v", "p": ["title"], "esc": "text"},
             {"t": "call", "component": "components.Badge", "args": {"n": {"p": ["it", "id"]}}, "children": null}]}}]}},
        {"t": "send", "event": "Add"}
      ]
    },
    "state": {"title": {"kind": "string"}, "items": {"kind": "any"}},
    "events": ["Add", "Like"]
  }],
  "templates": [{
    "name": "components.Card",
    "params": [{"name": "tags", "kind": "list"}, {"name": "title", "kind": "any"}],
    "children": true,
    "ir": {
      "s": ["<article class=\"card\"><h2>", "</h2><ul class=\"tags\">", "</ul>", "</article>"],
      "d": [
        {"t": "v", "p": ["title"], "esc": "text"},
        {"t": "for", "over": ["tags"], "as": "tag", "key": null, "tree": {"s": ["<li>", "</li>"], "d": [{"t": "v", "p": ["tag"], "esc": "text"}]}},
        {"t": "children"}
      ]
    }
  }, {
    "name": "components.Badge",
    "params": [{"name": "n", "kind": "any"}],
    "children": false,
    "ir": {"s": ["<b class=\"badge\"", ">#", "</b>"], "d": [{"t": "send", "event": "Like", "args": [{"p": ["n"]}]}, {"t": "v", "p": ["n"], "esc": "text"}]}
  }]
}`

func templatesHost(t *testing.T) (*host.App, *hosttest.Fake) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(templatesApp))
	if err != nil {
		t.Fatal(err)
	}
	item := func(id int, name string) map[string]any {
		return map[string]any{"id": id, "name": name, "note": "note " + name, "tags": []any{"x", name}}
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Board": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			return map[string]any{"title": "Board", "items": []any{item(1, "a"), item(2, "b")}}, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Add": func(st map[string]any, _ []any) (map[string]any, error) {
				items := st["items"].([]any)
				st["items"] = append(items, item(len(items)+1, "c"))
				return st, nil
			},
			"Like": func(st map[string]any, _ []any) (map[string]any, error) {
				st["title"] = "Liked"
				return st, nil
			},
		},
	}})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	return app, f
}

func cardHTML(id, name, page string) string {
	return `<article class="card"><h2>` + name + `</h2><ul class="tags"><li>x</li><li>` + name + `</li></ul>` +
		`<p class="note">note ` + name + ` on ` + page + `</p>` +
		`<b class="badge" data-vk-js-click="[[&#34;push&#34;,{&#34;h&#34;:&#34;c1:Like&#34;,&#34;args&#34;:[` + id + `]}]]">#` + id + `</b></article>`
}

// A page's calls render in the session as any frame does: a template's
// statics go out once however many cards there are, a card's content
// reads the page's loop item and state, a template's send is the page's
// event, and a patch adding a card sends none of the card's statics.
func TestHostTemplates(t *testing.T) {
	app, f := templatesHost(t)

	// the first render: one card's statics, two cards
	s, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	join, _ := json.Marshal(live.ClientMessage{Type: live.Join, V: 2, Ext: live.Extensions, Ref: 1})
	first := string(s.HandleJSON(join))
	for _, static := range []string{`<article class=\"card\"><h2>`, `<b class=\"badge\"`, `<p class=\"note\">`} {
		if n := strings.Count(first, static); n != 1 {
			t.Fatalf("%s is sent %d times in the first render:\n%s", static, n, first)
		}
	}

	app, f = templatesHost(t)
	c := hostClient(t, app, "/")
	page := func(title string, cards ...string) string {
		return `<main data-vk-id="c1"><h1>` + title + `</h1>` + strings.Join(cards, "") + `<button class="add" data-vk-on-click="c1:Add">add</button></main>`
	}
	if got, want := c.HTML(), page("Board", cardHTML("1", "a", "Board"), cardHTML("2", "b", "Board")); got != want {
		t.Fatalf("first render\ngot  %s\nwant %s", got, want)
	}

	// a template's send: the page's event, its argument read in the call
	if err := c.Click("b.badge"); err != nil {
		t.Fatal(err)
	}
	evs := f.CallsOf("event")
	if len(evs) != 1 || evs[0].Event != "Like" || !reflect.DeepEqual(evs[0].Args, []any{float64(1)}) {
		t.Fatalf("events: %+v", evs)
	}
	if got, want := c.HTML(), page("Liked", cardHTML("1", "a", "Liked"), cardHTML("2", "b", "Liked")); got != want {
		t.Fatalf("after Like\ngot  %s\nwant %s", got, want)
	}

	// a new card: its values, none of the statics
	m, err := c.Event(ui.Event{Target: "c1:Add", Type: "click"})
	if err != nil || m.Error != "" {
		t.Fatalf("Add: %+v %v", m, err)
	}
	patch := js(m)
	for _, static := range []string{`"s":`, "article", "badge", "class", "<li>", "<main"} {
		if strings.Contains(patch, static) {
			t.Fatalf("the patch sends %q again: %s", static, patch)
		}
	}
	if got, want := c.HTML(), page("Liked", cardHTML("1", "a", "Liked"), cardHTML("2", "b", "Liked"), cardHTML("3", "c", "Liked")); got != want {
		t.Fatalf("after Add\ngot  %s\nwant %s", got, want)
	}
	if h := c.S.HTML(); h != c.HTML() {
		t.Fatalf("the client holds\n%s\nthe session renders\n%s", c.HTML(), h)
	}
}

// A call nesting without end fails the render with the error naming the
// template, as any render error does; the session keeps its last state.
func TestHostTemplateDepth(t *testing.T) {
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[{"path":"/","component":"P"}],
	  "components":[{"name":"P","ir":{"s":["<ul>","</ul>"],"d":[{"t":"call","component":"components.Tree","args":{"node":{"p":["root"]}},"children":null}]},"state":{"root":{"kind":"any"}},"events":["Grow"]}],
	  "templates":[{"name":"components.Tree","params":[{"name":"node","kind":"object"}],"children":false,"ir":{"s":["<li>","","</li>"],"d":[
	    {"t":"v","p":["node","label"],"esc":"text"},
	    {"t":"for","over":["node","kids"],"as":"k","key":null,"tree":{"s":["<ul>","</ul>"],"d":[{"t":"call","component":"components.Tree","args":{"node":{"p":["k"]}},"children":null}]}}]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"P": {
		Mount: func(map[string]any, string) (map[string]any, []string, error) {
			return map[string]any{"root": map[string]any{"label": "r"}}, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Grow": func(st map[string]any, _ []any) (map[string]any, error) {
				deep := map[string]any{"label": "leaf"}
				for range host.MaxCallDepth + 1 {
					deep = map[string]any{"label": "n", "kids": []any{deep}}
				}
				st["root"] = deep
				return st, nil
			},
		},
	}})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	c, err := livetest.Join(mustSession(t, app, "/"), 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); got != `<ul data-vk-id="c1"><li>r</li></ul>` {
		t.Fatalf("first render: %s", got)
	}
	reply, err := c.Event(ui.Event{Target: "c1:Grow", Type: "click"})
	if err == nil && reply.Error == "" && reply.Type != live.Error {
		t.Fatalf("a render nesting %d calls succeeded: %+v", host.MaxCallDepth+1, reply)
	}
	if h := c.S.HTML(); !strings.Contains(h, "<li>r</li>") {
		t.Fatalf("the session after the failed render: %s", h)
	}
}

func mustSession(t *testing.T, app *host.App, rawURL string) *live.Session {
	t.Helper()
	s, err := app.NewSession(context.Background(), rawURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}
