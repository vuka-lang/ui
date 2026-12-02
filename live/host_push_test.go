package live_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// Pushes from handlers (vuka-lang/web#184): a result of event, info or
// update moves the page, runs commands and fires events once the reply is
// applied, as a Go handler's PushNavigate, PushPatch, PushJS and
// PushEvent do; an event's result is the patch's, which a push's Success
// reads. A move to a URL a script mustn't load is dropped, as a Go
// handler's redirect to one is, and the call goes on.

const pushManifest = `{
  "v": 0,
  "name": "pushes",
  "routes": [{"path": "/notes/{id}", "component": "Note"}],
  "components": [{
    "name": "Note",
    "ir": {"s": ["<main><p>", "</p></main>"], "d": [{"t": "v", "p": ["count"], "esc": "text"}]},
    "state": {"id": {"kind": "int", "url": "id"}, "count": {"kind": "int"}},
    "events": ["Save", "Next", "Bad", "Ping", "Calc", "Obj", "Cmds", "BadCmd", "Both", "Sanitized", "BadNav"]
  }]
}`

func pushApp(t *testing.T, results map[string]func(map[string]any, []any) (host.StateResult, error)) (*host.App, *hosttest.Fake) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(pushManifest))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Note": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["count"] = 0
			return st, []string{"notes"}, nil
		},
		Results: results,
		InfoResult: func(st map[string]any, _ string, data any) (host.StateResult, error) {
			st["count"] = data
			return host.StateResult{State: st, Pushes: host.Pushes{Patch: &host.Move{URL: "/notes/9"}}}, nil
		},
	}})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	return app, f
}

func bump(st map[string]any) map[string]any {
	st["count"] = float64(hosttest.Num(st["count"]) + 1)
	return st
}

func pushedOps(t *testing.T, m live.ServerMessage) string {
	t.Helper()
	var all []string
	for _, p := range m.JS {
		all = append(all, string(p.Ops))
	}
	return strings.Join(all, " ")
}

func TestHostPushes(t *testing.T) {
	r := func(p host.Pushes) func(map[string]any, []any) (host.StateResult, error) {
		return func(st map[string]any, _ []any) (host.StateResult, error) {
			return host.StateResult{State: bump(st), Pushes: p}, nil
		}
	}
	app, _ := pushApp(t, map[string]func(map[string]any, []any) (host.StateResult, error){
		"Save":      r(host.Pushes{Navigate: &host.Move{URL: "/notes/7/view", Replace: true}}),
		"Next":      r(host.Pushes{Patch: &host.Move{URL: "/notes/8"}}),
		"Bad":       r(host.Pushes{Navigate: &host.Move{URL: "javascript:alert(1)"}}),
		"Ping":      r(host.Pushes{Events: []host.PushedEvent{{Name: "saved", Detail: map[string]any{"id": 7}}}}),
		"Calc":      r(host.Pushes{Result: json.RawMessage(`42`)}),
		"Obj":       r(host.Pushes{Result: json.RawMessage(`{"id":7,"title":"x"}`)}),
		"Cmds":      r(host.Pushes{JS: json.RawMessage(`[["add_class",{"to":{"sel":"#n"},"names":["done"]}],["hide",{}]]`)}),
		"BadCmd":    r(host.Pushes{JS: json.RawMessage(`[["push",{"event":"Save"}]]`)}),
		"Both":      r(host.Pushes{Navigate: &host.Move{URL: "/a"}, Patch: &host.Move{URL: "/b"}}),
		"Sanitized": r(host.Pushes{JS: json.RawMessage(`[["set_attr",{"name":"href","value":"data:text/html,x"}]]`)}),
		"BadNav":    r(host.Pushes{JS: json.RawMessage(`[["navigate",{"href":"javascript:alert(1)"}],["hide",{}]]`)}),
	})
	c := hostClient(t, app, "/notes/7")
	ev := func(name string) live.ServerMessage {
		t.Helper()
		m, err := c.Event(ui.Event{Target: "c1:" + name, Type: "click"})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	m := ev("Save")
	if m.Error != "" || pushedOps(t, m) != `[["navigate",{"href":"/notes/7/view","replace":true}]]` || m.JS[0].ID != "c1" {
		t.Fatalf("Save: %+v %s", m, pushedOps(t, m))
	}
	if !strings.Contains(c.HTML(), "<p>1</p>") {
		t.Fatalf("Save's state: %s", c.HTML())
	}
	if m = ev("Next"); pushedOps(t, m) != `[["patch",{"href":"/notes/8"}]]` {
		t.Fatalf("Next: %s", pushedOps(t, m))
	}

	// a URL a script mustn't load: the move dropped, as a Go handler's
	// redirect to one is; the state taken
	m = ev("Bad")
	if m.Error != "" || len(m.JS) != 0 || !strings.Contains(c.HTML(), "<p>3</p>") {
		t.Fatalf("Bad: %+v %s", m, c.HTML())
	}
	if got := pushedOps(t, ev("BadNav")); got != `[["hide",{}]]` {
		t.Fatalf("BadNav: %s", got)
	}

	// an event: PushEvent's vk:event, and the event itself, bubbling
	if got := pushedOps(t, ev("Ping")); got != `[["dispatch",{"bubbles":false,"detail":{"name":"saved","payload":{"id":7}},"event":"vk:event"}],["dispatch",{"bubbles":true,"detail":{"id":7},"event":"saved"}]]` {
		t.Fatalf("Ping: %s", got)
	}

	// an event's result, as a Go handler's: a scalar's text, an object's fields
	if m = ev("Calc"); string(m.Result) != `{"value":"42"}` || len(m.JS) != 0 {
		t.Fatalf("Calc: %+v", m)
	}
	if m = ev("Obj"); string(m.Result) != `{"fields":{"id":7,"title":"x"}}` {
		t.Fatalf("Obj: %+v", m)
	}
	if m = ev("Save"); len(m.Result) != 0 {
		t.Fatalf("Save after Obj carries a result: %s", m.Result)
	}

	if got := pushedOps(t, ev("Cmds")); got != `[["add_class",{"to":{"sel":"#n"},"names":["done"]}],["hide",{}]]` {
		t.Fatalf("Cmds: %s", got)
	}
	for _, name := range []string{"BadCmd", "Both", "Sanitized"} {
		before := c.HTML()
		if m = ev(name); m.Error == "" || len(m.JS) != 0 || c.HTML() != before {
			t.Fatalf("%s: %+v", name, m)
		}
	}
}

// An info's result pushes too; an update's or an info's result carrying
// a result value is refused.
func TestHostPushesFromInfo(t *testing.T) {
	app, _ := pushApp(t, nil)
	c := hostClient(t, app, "/notes/7")
	pushed, err := c.S.Info("notes", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(pushed.JS) != 1 || string(pushed.JS[0].Ops) != `[["patch",{"href":"/notes/9"}]]` || !strings.Contains(c.S.HTML(), "<p>5</p>") {
		t.Fatalf("info: %+v", pushed)
	}
}

func TestHostPushChecks(t *testing.T) {
	for _, tc := range []struct {
		p    host.Pushes
		want string
	}{
		{host.Pushes{JS: json.RawMessage(`[["nope",{}]]`)}, `"nope" isn't an op`},
		{host.Pushes{JS: json.RawMessage(`[["set_attr",{"name":"onclick","value":"x"}]]`)}, "event handler attributes"},
		{host.Pushes{JS: json.RawMessage(`{"x":1}`)}, "a list of ops"},
		{host.Pushes{Events: []host.PushedEvent{{Name: "vk:error"}}}, "the runtime's"},
		{host.Pushes{Events: []host.PushedEvent{{Name: "a b"}}}, "no spaces"},
		{host.Pushes{Patch: &host.Move{URL: ""}}, "names its URL"},
	} {
		err := host.CheckPushes(tc.p)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want %q", tc.p, err, tc.want)
		}
	}
	// a move to a URL a script mustn't load is dropped, not refused
	if err := host.CheckPushes(host.Pushes{Patch: &host.Move{URL: "data:text/html,x"}}); err != nil {
		t.Errorf("an unsafe patch: %v, want it dropped", err)
	}
	if err := host.CheckPushes(host.Pushes{Result: json.RawMessage(`1`)}); err == nil || !strings.Contains(err.Error(), "an event's") {
		t.Errorf("a result outside an event: %v", err)
	}
}
