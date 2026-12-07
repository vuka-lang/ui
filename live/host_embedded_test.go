package live_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// Embedded live components: a page places counters, each an instance of
// its own with its own state and events, identified by its key.
const embeddedApp = `{
  "v": 0,
  "name": "app",
  "routes": [{"path": "/", "component": "Board"}],
  "components": [{
    "name": "Board",
    "ir": {
      "s": ["<main><h1>", "</h1>", "<button class=\"go\"", ">go</button><button class=\"rev\"", ">rev</button></main>"],
      "d": [
        {"t": "v", "p": ["title"], "esc": "text"},
        {"t": "for", "over": ["items"], "as": "it", "key": ["id"], "tree": {"s": ["", ""], "d": [
          {"t": "call", "component": "widgets.Counter", "args": {"start": {"p": ["it", "start"]}}, "key": {"p": ["it", "id"]}, "children": null}]}},
        {"t": "send", "event": "Go"},
        {"t": "send", "event": "Reverse"}
      ]
    },
    "state": {"title": {"kind": "string"}, "items": {"kind": "any"}},
    "events": ["Go", "Reverse", "Bump", "Drop", "Dup"]
  }, {
    "name": "widgets.Counter",
    "embedded": true,
    "ir": {
      "s": ["<div class=\"ctr\"><b>", "</b><i>", "</i><button class=\"inc\"", ">+</button></div>"],
      "d": [
        {"t": "v", "p": ["n"], "esc": "text"},
        {"t": "v", "p": ["start"], "esc": "text"},
        {"t": "send", "event": "Inc"}
      ]
    },
    "state": {"start": {"kind": "int", "prop": true}, "n": {"kind": "int"}},
    "events": ["Inc"]
  }]
}`

type embeddedHost struct {
	app *host.App
	f   *hosttest.Fake
}

func newEmbedded(t *testing.T, manifest string, update bool) embeddedHost {
	t.Helper()
	m, err := host.DecodeManifest([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	item := func(id, start int) map[string]any { return map[string]any{"id": id, "start": start} }
	f := hosttest.NewFake(map[string]hosttest.Behavior{
		"Board": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				return map[string]any{"title": "Board", "items": []any{item(1, 10), item(2, 20)}}, nil, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Go": func(st map[string]any, _ []any) (map[string]any, error) {
					st["title"] = "Went"
					return st, nil
				},
				"Bump": func(st map[string]any, _ []any) (map[string]any, error) {
					items := st["items"].([]any)
					items[0].(map[string]any)["start"] = float64(5)
					return st, nil
				},
				"Drop": func(st map[string]any, _ []any) (map[string]any, error) {
					st["items"] = st["items"].([]any)[1:]
					return st, nil
				},
				"Dup": func(st map[string]any, _ []any) (map[string]any, error) {
					st["items"] = []any{item(1, 1), item(1, 2)}
					return st, nil
				},
				"Reverse": func(st map[string]any, _ []any) (map[string]any, error) {
					items := st["items"].([]any)
					st["items"] = []any{items[1], items[0]}
					return st, nil
				},
			},
		},
		"widgets.Counter": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				st["n"] = st["start"]
				return st, []string{"ctr"}, nil
			},
			Info: func(st map[string]any, topic string, data any) (map[string]any, error) {
				st["n"] = float64(99)
				return st, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Inc": func(st map[string]any, _ []any) (map[string]any, error) {
					st["n"] = float64(hosttest.Num(st["n"]) + 1)
					return st, nil
				},
			},
			Update: func(st map[string]any, _ string, _ map[string]string) (map[string]any, error) {
				st["n"] = float64(hosttest.Num(st["start"]) * 10)
				return st, nil
			},
		},
	})
	var b host.HostBridge = f
	if !update {
		b = hosttest.WithoutUpdate(f)
	}
	app, err := host.NewApp(m, b)
	if err != nil {
		t.Fatal(err)
	}
	return embeddedHost{app, f}
}

func TestHostEmbedded(t *testing.T) {
	h := newEmbedded(t, embeddedApp, true)
	c := hostClient(t, h.app, "/")
	if got := c.HTML(); !strings.Contains(got, "<b>10</b><i>10</i>") || !strings.Contains(got, "<b>20</b><i>20</i>") {
		t.Fatalf("first render: %s", got)
	}
	mounts := h.f.CallsOf("mount")
	if len(mounts) != 3 || mounts[1].Component != "widgets.Counter" || mounts[1].Session == mounts[2].Session {
		t.Fatalf("mounts: %+v", mounts)
	}
	if mounts[1].State["start"] != float64(10) {
		t.Fatalf("a mount carries the props: %+v", mounts[1].State)
	}
}

func idx(html, sub string) int { return strings.Index(html, sub) }

// An event on one instance runs on it, with its state, and patches it
// alone; the page and the other instance are not in the reply.
func TestHostEmbeddedEvent(t *testing.T) {
	h := newEmbedded(t, embeddedApp, true)
	c := hostClient(t, h.app, "/")
	mounts := h.f.CallsOf("mount")
	reply, err := c.Event(ui.Event{Target: "c2:Inc", Type: "click"})
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Trees) != 1 || reply.Trees[0].ID != "c2" {
		t.Fatalf("a child's event patches the child alone: %+v", reply.Trees)
	}
	ev := h.f.CallsOf("event")
	if len(ev) != 1 || ev[0].Component != "widgets.Counter" || ev[0].Session != mounts[1].Session || ev[0].State["n"] != float64(10) {
		t.Fatalf("events: %+v", ev)
	}
	if !strings.Contains(c.HTML(), "<b>11</b><i>10</i>") || !strings.Contains(c.HTML(), "<b>20</b>") {
		t.Fatalf("page: %s", c.HTML())
	}
}

// The parent's own event renders the page again: the children keep their
// state, and none mounts or updates.
func TestHostEmbeddedKeepsState(t *testing.T) {
	h := newEmbedded(t, embeddedApp, true)
	c := hostClient(t, h.app, "/")
	if err := c.Click("[data-vk-id=c2] .inc"); err != nil {
		t.Fatal(err)
	}
	if err := c.Click(".go"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.HTML(), "Went") || !strings.Contains(c.HTML(), "<b>11</b><i>10</i>") {
		t.Fatalf("page: %s", c.HTML())
	}
	if n := len(h.f.CallsOf("mount")); n != 3 {
		t.Fatalf("%d mounts: the instances were mounted again", n)
	}
	if n := len(h.f.CallsOf("update")); n != 0 {
		t.Fatalf("%d updates with the props unchanged", n)
	}
}

// An instance is its key's: when the loop reorders, each keeps its state.
func TestHostEmbeddedKeys(t *testing.T) {
	h := newEmbedded(t, embeddedApp, true)
	c := hostClient(t, h.app, "/")
	if err := c.Click("[data-vk-key=\"1\"] .inc"); err != nil {
		t.Fatal(err)
	}
	if err := c.Click(".rev"); err != nil {
		t.Fatal(err)
	}
	got := c.HTML()
	if a, b := idx(got, "<b>20</b>"), idx(got, "<b>11</b>"); a < 0 || b < 0 || a > b {
		t.Fatalf("reordered: %s", got)
	}
	if n := len(h.f.CallsOf("mount")); n != 3 {
		t.Fatalf("%d mounts after a reorder", n)
	}
	if n := len(h.f.CallsOf("unmount")); n != 0 {
		t.Fatalf("%d unmounts after a reorder", n)
	}
}

// New props run the host's update once, with the state they changed, and
// the state it returns is the instance's.
func TestHostEmbeddedUpdate(t *testing.T) {
	h := newEmbedded(t, embeddedApp, true)
	c := hostClient(t, h.app, "/")
	if err := c.Click(".go"); err != nil { // same props: no update
		t.Fatal(err)
	}
	if err := c.Click(".bump"); err == nil {
		t.Fatal("no .bump button")
	}
	if _, err := c.Event(ui.Event{Target: "c1:Bump", Type: "click"}); err != nil {
		t.Fatal(err)
	}
	ups := h.f.CallsOf("update")
	if len(ups) != 1 || ups[0].Component != "widgets.Counter" || ups[0].State["start"] != float64(5) || ups[0].State["n"] != float64(10) || len(ups[0].Params) != 0 {
		t.Fatalf("updates: %+v", ups)
	}
	if !strings.Contains(c.HTML(), "<b>50</b><i>5</i>") || !strings.Contains(c.HTML(), "<b>20</b><i>20</i>") {
		t.Fatalf("page: %s", c.HTML())
	}
}

// A host without update takes the props into the state alone.
func TestHostEmbeddedNoUpdate(t *testing.T) {
	h := newEmbedded(t, embeddedApp, false)
	c := hostClient(t, h.app, "/")
	if _, err := c.Event(ui.Event{Target: "c1:Bump", Type: "click"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.HTML(), "<b>10</b><i>5</i>") {
		t.Fatalf("page: %s", c.HTML())
	}
}

// A placement that goes away unmounts its instance.
func TestHostEmbeddedUnmount(t *testing.T) {
	h := newEmbedded(t, embeddedApp, true)
	c := hostClient(t, h.app, "/")
	mounts := h.f.CallsOf("mount")
	if _, err := c.Event(ui.Event{Target: "c1:Drop", Type: "click"}); err != nil {
		t.Fatal(err)
	}
	um := h.f.CallsOf("unmount")
	if len(um) != 1 || um[0].Component != "widgets.Counter" || um[0].Session != mounts[1].Session {
		t.Fatalf("unmounts: %+v", um)
	}
	if strings.Contains(c.HTML(), "<b>10</b>") || !strings.Contains(c.HTML(), "<b>20</b>") {
		t.Fatalf("page: %s", c.HTML())
	}
}

// A component's mount subscribes its own instance: a message on the
// topic reaches its info, and only its render changes.
func TestHostEmbeddedInfo(t *testing.T) {
	h := newEmbedded(t, embeddedApp, true)
	c := hostClient(t, h.app, "/")
	if err := c.Info("ctr", map[string]any{"x": 1}); err != nil {
		t.Fatal(err)
	}
	infos := h.f.CallsOf("info")
	if len(infos) != 2 || infos[0].Component != "widgets.Counter" || infos[0].Topic != "ctr" {
		t.Fatalf("infos: %+v", infos)
	}
	if strings.Count(c.HTML(), "<b>99</b>") != 2 {
		t.Fatalf("page: %s", c.HTML())
	}
}

// Two siblings with one key are an error that names the component.
func TestHostEmbeddedDuplicateKey(t *testing.T) {
	h := newEmbedded(t, embeddedApp, true)
	c := hostClient(t, h.app, "/")
	reply, err := c.Event(ui.Event{Target: "c1:Dup", Type: "click"})
	msg := reply.Error
	if err != nil {
		msg += err.Error()
	}
	if !strings.Contains(msg, "<widgets.Counter>") || !strings.Contains(msg, "share the key") {
		t.Fatalf("reply %+v, err %v", reply, err)
	}
}

// Without a key an instance is its position's.
func TestHostEmbeddedPosition(t *testing.T) {
	m := strings.Replace(embeddedApp, `"key": {"p": ["it", "id"]}, `, "", 1)
	h := newEmbedded(t, m, true)
	c := hostClient(t, h.app, "/")
	if err := c.Click("[data-vk-id=c2] .inc"); err != nil {
		t.Fatal(err)
	}
	if err := c.Click(".go"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.HTML(), "<b>11</b>") || len(h.f.CallsOf("mount")) != 3 {
		t.Fatalf("page: %s", c.HTML())
	}
}

// A session adopted from its page's HTTP render keeps its instances.
// A page's first render, before any socket, holds its instances' markup.
func TestHostEmbeddedFirstRender(t *testing.T) {
	h := newEmbedded(t, embeddedApp, true)
	ctx, render, err := h.app.Page(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	s := live.NewSession(ctx, render)
	t.Cleanup(s.Close)
	out, err := s.Render()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "<b>10</b><i>10</i>") || !strings.Contains(out, "<b>20</b><i>20</i>") || strings.Contains(out, "\x00") {
		t.Fatalf("the first render: %s", out)
	}
}

func TestHostEmbeddedAdopt(t *testing.T) {
	h := newEmbedded(t, embeddedApp, true)
	ctx, render, err := h.app.Page(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	s := live.NewSession(ctx, render)
	t.Cleanup(s.Close)
	if _, err := s.Render(); err != nil {
		t.Fatal(err)
	}
	if err := s.Adopt(ctx, render); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Render(); err != nil {
		t.Fatal(err)
	}
	if n := len(h.f.CallsOf("mount")); n != 3 {
		t.Fatalf("%d mounts after adopting", n)
	}
}

func TestHostEmbeddedManifestErrors(t *testing.T) {
	cases := []struct{ name, from, to, want string }{
		{"not a prop", `"args": {"start": {"p": ["it", "start"]}}`, `"args": {"n": {"p": ["it", "start"]}}`, `has no prop "n"`},
		{"unknown arg", `"args": {"start": {"p": ["it", "start"]}}`, `"args": {"strat": {"p": ["it", "start"]}}`, `did you mean start`},
		{"literal kind", `"args": {"start": {"p": ["it", "start"]}}`, `"args": {"start": {"lit": "x"}}`, `string, and widgets.Counter's start is a int prop`},
		{"children", `"key": {"p": ["it", "id"]}, "children": null`, `"key": {"p": ["it", "id"]}, "children": {"s": ["x"], "d": []}`, `takes no content`},
		{"routed", `"routes": [{"path": "/", "component": "Board"}]`, `"routes": [{"path": "/", "component": "widgets.Counter"}]`, `which is embedded`},
		{"prop outside", `"state": {"title": {"kind": "string"}`, `"state": {"title": {"kind": "string", "prop": true}`, `a prop is a field of an embedded component`},
		{"bad key", `"key": {"p": ["it", "id"]}`, `"key": {"p": ["nope"]}`, `nope`},
		{"url field", `"n": {"kind": "int"}`, `"n": {"kind": "int", "url": "n"}`, `binds no URL`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := strings.Replace(embeddedApp, tc.from, tc.to, 1)
			if m == embeddedApp {
				t.Fatal("no change")
			}
			_, err := host.DecodeManifest([]byte(m))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// A call's key survives the IR's round trip.
func TestHostEmbeddedKeyRoundTrip(t *testing.T) {
	const ir = `{"s":["",""],"d":[{"t":"call","component":"w.C","args":{},"children":null,"key":{"p":["id"]}}]}`
	tr, err := host.DecodeTree([]byte(ir))
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(tr)
	if err != nil || !strings.Contains(string(out), `"key":{"p":["id"]}`) {
		t.Fatalf("%s %v", out, err)
	}
}
