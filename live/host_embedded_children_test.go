package live_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

const childrenApp = `{
  "v": 0,
  "name": "app",
  "routes": [{"path": "/", "component": "Board"}],
  "components": [{
    "name": "Board",
    "ir": {
      "s": ["<main>", "<button class=\"go\"", ">go</button></main>"],
      "d": [
        {"t": "call", "component": "widgets.Panel", "args": {}, "children": {"s": ["<p>", "</p>"], "d": [{"t": "v", "p": ["title"], "esc": "text"}]}},
        {"t": "send", "event": "Go"}
      ]
    },
    "state": {"title": {"kind": "string"}},
    "events": ["Go", "Inc"]
  }, {
    "name": "widgets.Panel",
    "embedded": true,
    "children": true,
    "ir": {
      "s": ["<section><b>", "</b>", "<button class=\"inc\"", ">+</button></section>"],
      "d": [
        {"t": "v", "p": ["n"], "esc": "text"},
        {"t": "children"},
        {"t": "send", "event": "Inc"}
      ]
    },
    "state": {"n": {"kind": "int"}},
    "events": ["Inc"]
  }]
}`

func TestHostEmbeddedChildren(t *testing.T) {
	m, err := host.DecodeManifest([]byte(childrenApp))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{
		"Board": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				return map[string]any{"title": "one"}, nil, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Go": func(st map[string]any, _ []any) (map[string]any, error) {
					st["title"] = "two"
					return st, nil
				},
			},
		},
		"widgets.Panel": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				st["n"] = float64(0)
				return st, nil, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Inc": func(st map[string]any, _ []any) (map[string]any, error) {
					st["n"] = float64(hosttest.Num(st["n"]) + 1)
					return st, nil
				},
			},
			Update: func(st map[string]any, _ string, _ map[string]string) (map[string]any, error) { return st, nil },
		},
	})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/")
	if got := c.HTML(); !strings.Contains(got, "<b>0</b><p>one</p>") {
		t.Fatalf("first render: %s", got)
	}
	if err := c.Click(".inc"); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, "<b>1</b><p>one</p>") {
		t.Fatalf("the child's own event keeps the parent's content: %s", got)
	}
	if err := c.Click(".go"); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, "<b>1</b><p>two</p>") {
		t.Fatalf("the parent's render gives the content its scope's values, the state kept: %s", got)
	}
	if n := len(f.CallsOf("update")); n != 0 {
		t.Fatalf("%d updates: content alone is no prop", n)
	}
}

func TestHostEmbeddedChildrenRefused(t *testing.T) {
	bad := strings.Replace(childrenApp, `"children": true,`, ``, 1)
	if _, err := host.DecodeManifest([]byte(bad)); err == nil || !strings.Contains(err.Error(), "takes no content") {
		t.Fatalf("content for a component without children: %v", err)
	}
}

const slotsApp = `{
  "v": 0,
  "name": "app",
  "routes": [{"path": "/", "component": "Board"}],
  "components": [{
    "name": "Board",
    "ir": {
      "s": ["<main>", "<button class=\"go\"", ">go</button></main>"],
      "d": [
        {"t": "call", "component": "widgets.Panel", "args": {"Actions": {"slot": {"let": ["n"], "tree": {"s": ["<p>", "/", "</p>"], "d": [{"t": "v", "p": ["title"], "esc": "text"}, {"t": "v", "p": ["n"], "esc": "text"}]}}}, "Footer": {"lit": null}}, "children": null},
        {"t": "send", "event": "Go"}
      ]
    },
    "state": {"title": {"kind": "string"}},
    "events": ["Go", "Inc"]
  }, {
    "name": "widgets.Panel",
    "embedded": true,
    "slots": ["Actions", "Footer"],
    "ir": {
      "s": ["<section><b>", "</b>", "", "<button class=\"inc\"", ">+</button></section>"],
      "d": [
        {"t": "v", "p": ["n"], "esc": "text"},
        {"t": "cslot", "p": ["Actions"], "args": [{"p": ["n"]}]},
        {"t": "cslot", "p": ["Footer"], "fallback": {"s": ["<i>no footer</i>"], "d": []}},
        {"t": "send", "event": "Inc"}
      ]
    },
    "state": {"n": {"kind": "int"}},
    "events": ["Inc"]
  }]
}`

func TestHostEmbeddedSlots(t *testing.T) {
	m, err := host.DecodeManifest([]byte(slotsApp))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{
		"Board": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				return map[string]any{"title": "one"}, nil, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Go": func(st map[string]any, _ []any) (map[string]any, error) {
					st["title"] = "two"
					return st, nil
				},
			},
		},
		"widgets.Panel": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				st["n"] = float64(0)
				return st, nil, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Inc": func(st map[string]any, _ []any) (map[string]any, error) {
					st["n"] = float64(hosttest.Num(st["n"]) + 1)
					return st, nil
				},
			},
			Update: func(st map[string]any, _ string, _ map[string]string) (map[string]any, error) { return st, nil },
		},
	})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/")
	if got := c.HTML(); !strings.Contains(got, "<b>0</b><p>one/0</p><i>no footer</i>") {
		t.Fatalf("first render: %s", got)
	}
	if err := c.Click(".inc"); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, "<b>1</b><p>one/1</p>") {
		t.Fatalf("the child's state reaches the slot's values: %s", got)
	}
	if err := c.Click(".go"); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, "<b>1</b><p>two/1</p>") {
		t.Fatalf("the parent's render updates the slot, the state kept: %s", got)
	}
	if n := len(f.CallsOf("update")); n != 0 {
		t.Fatalf("%d updates: a slot is no prop", n)
	}
}

// A live component forwards the action its tag gave, listed among its
// slots: the caller's binding stays across the component's own events and
// the parent's renders, and is the caller's own.
const actionApp = `{
  "v": 0,
  "name": "app",
  "routes": [{"path": "/", "component": "Board"}],
  "components": [{
    "name": "Board",
    "ir": {
      "s": ["<main>", "<button class=\"go\"", ">go</button></main>"],
      "d": [
        {"t": "call", "component": "widgets.Chip", "args": {"OnClick": {"slot": {"act": true, "tree": {"s": ["", ""], "d": [{"t": "send", "event": "Pick", "args": [{"p": ["title"]}]}]}}}}, "children": null},
        {"t": "send", "event": "Go"}
      ]
    },
    "state": {"title": {"kind": "string"}},
    "events": ["Go", "Pick"]
  }, {
    "name": "widgets.Chip",
    "embedded": true,
    "slots": ["OnClick"],
    "ir": {
      "s": ["<button class=\"chip\"", "><b>", "</b><i class=\"inc\"", ">+</i></button>"],
      "d": [
        {"t": "act", "p": ["OnClick"], "on": "click"},
        {"t": "v", "p": ["n"], "esc": "text"},
        {"t": "send", "event": "Inc"}
      ]
    },
    "state": {"n": {"kind": "int"}},
    "events": ["Inc"]
  }]
}`

func TestHostEmbeddedAction(t *testing.T) {
	m, err := host.DecodeManifest([]byte(actionApp))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{
		"Board": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				return map[string]any{"title": "one"}, nil, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Go": func(st map[string]any, _ []any) (map[string]any, error) {
					st["title"] = "two"
					return st, nil
				},
			},
		},
		"widgets.Chip": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				st["n"] = float64(0)
				return st, nil, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Inc": func(st map[string]any, _ []any) (map[string]any, error) {
					st["n"] = float64(hosttest.Num(st["n"]) + 1)
					return st, nil
				},
			},
			Update: func(st map[string]any, _ string, _ map[string]string) (map[string]any, error) { return st, nil },
		},
	})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/")
	if got := c.HTML(); !strings.Contains(got, `data-vk-on-click="c1:Pick:&#34;one&#34;"`) {
		t.Fatalf("first render: %s", got)
	}
	if err := c.Click(".inc"); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, `<b>1</b>`) || !strings.Contains(got, `c1:Pick:&#34;one&#34;`) {
		t.Fatalf("the child's own event keeps the caller's action: %s", got)
	}
	if err := c.Click(".go"); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, `c1:Pick:&#34;two&#34;`) || !strings.Contains(got, `<b>1</b>`) {
		t.Fatalf("the parent's render gives the action its new arguments: %s", got)
	}
	if n := len(f.CallsOf("update")); n != 0 {
		t.Fatalf("%d updates: an action is no prop", n)
	}
}

const autoIDApp = `{
  "v": 0,
  "name": "app",
  "routes": [{"path": "/", "component": "Board"}],
  "components": [{
    "name": "Board",
    "ir": {"s": ["<main>", "", "", "</main>"], "d": [
      {"t": "call", "component": "widgets.Dlg", "args": {}, "key": {"lit": "a"}},
      {"t": "call", "component": "widgets.Dlg", "args": {"ID": {"lit": "confirm"}}, "key": {"lit": "b"}},
      {"t": "call", "component": "widgets.Dlg", "args": {}, "key": {"lit": "c"}}]},
    "state": {},
    "events": []
  }, {
    "name": "widgets.Dlg",
    "embedded": true,
    "ir": {"s": ["<dialog id=\"", "\"><i>", "</i><button", ">+</button></dialog>"], "d": [
      {"t": "v", "p": ["ID"], "esc": "attr"},
      {"t": "expr", "x": {"op": "suffix", "args": [{"p": ["ID"]}, {"lit": "title"}]}, "esc": "text"},
      {"t": "send", "event": "Inc"}]},
    "state": {"ID": {"kind": "string", "prop": true, "autoid": true}, "n": {"kind": "int"}},
    "events": ["Inc"]
  }]
}`

// An AutoID prop of a live component a tag leaves out is the instance's
// id: unique on the page, the same through the instance's events and the
// parent's renders; the tag's own id wins.
func TestHostEmbeddedAutoID(t *testing.T) {
	m, err := host.DecodeManifest([]byte(autoIDApp))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{
		"Board": {Mount: func(st map[string]any, _ string) (map[string]any, []string, error) { return st, nil, nil }},
		"widgets.Dlg": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				st["n"] = float64(0)
				return st, nil, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Inc": func(st map[string]any, _ []any) (map[string]any, error) {
					st["n"] = float64(hosttest.Num(st["n"]) + 1)
					return st, nil
				},
			},
		},
	})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/")
	ids := func() []string {
		var out []string
		for _, m := range regexp.MustCompile(`<dialog [^>]*? id="([^"]*)"`).FindAllStringSubmatch(c.HTML(), -1) {
			out = append(out, m[1])
		}
		return out
	}
	first := ids()
	if len(first) != 3 || first[1] != "confirm" || first[0] == "" || first[0] == first[2] || !strings.Contains(c.HTML(), "<i>confirm-title</i>") || !strings.Contains(c.HTML(), "<i>"+first[0]+"-title</i>") {
		t.Fatalf("ids %v in %s", first, c.HTML())
	}
	if _, err := c.Event(ui.Event{Target: "c2:Inc", Type: "click"}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); strings.Join(got, ",") != strings.Join(first, ",") {
		t.Fatalf("an event changed the ids: %v then %v", first, got)
	}
}
