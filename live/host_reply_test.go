package live_test

import (
	"context"
	"encoding/json"
	"html"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// A Go host's result, encoded as a Go handler's reply (ui.EncodeResult):
// the patch carries it as it is; a push step's into, mode and result, and a
// read (Options) signed for the page, render as a Go chain's do.

const replyManifest = `{
  "v": 0,
  "name": "replies",
  "routes": [{"path": "/r", "component": "R"}],
  "components": [{
    "name": "R",
    "ir": {"s": ["<main><button", ">go</button><select", "></select></main>"], "d": [
      {"t": "js", "on": "click", "ops": [["push", {"event": "Val", "args": [{"lit": 3}], "result": true, "into": "#out", "mode": "append"}]]},
      {"t": "js", "on": "change", "ops": [["push", {"event": "Opts", "args": [{"$read": {"value": true}}], "read": true, "result": true, "into": {"ref": "city"}}]]}
    ]},
    "state": {},
    "events": ["Val", "Opts", "Fields", "Cmds", "BadCmd", "BadKey", "Both"]
  }]
}`

func replyApp(t *testing.T) *host.App {
	t.Helper()
	m, err := host.DecodeManifest([]byte(replyManifest))
	if err != nil {
		t.Fatal(err)
	}
	r := func(p host.Pushes) func(map[string]any, []any) (host.StateResult, error) {
		return func(st map[string]any, _ []any) (host.StateResult, error) {
			return host.StateResult{State: st, Pushes: p}, nil
		}
	}
	enc := func(v any) json.RawMessage {
		res, err := ui.EncodeResult(context.Background(), v)
		if err != nil {
			t.Fatal(err)
		}
		j, _ := json.Marshal(res)
		return j
	}
	type addr struct {
		City    string
		Primary bool
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"R": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) { return st, nil, nil },
		Results: map[string]func(map[string]any, []any) (host.StateResult, error){
			"Val":    r(host.Pushes{Reply: enc(3.5)}),
			"Opts":   r(host.Pushes{Reply: enc([]ui.Option{{Value: "dar", Label: "Dar"}, {Value: "aru", Label: "Arusha", Group: "North"}})}),
			"Fields": r(host.Pushes{Reply: enc(addr{City: "Dar", Primary: true})}),
			"Cmds":   r(host.Pushes{Reply: enc(ui.JS.Show(ui.Sel("#x")))}),
			"BadCmd": r(host.Pushes{Reply: json.RawMessage(`{"js":[["push",{"event":"Val"}]]}`)}),
			"BadKey": r(host.Pushes{Reply: json.RawMessage(`{"value":"1","html":"<b>"}`)}),
			"Both":   r(host.Pushes{Reply: enc(1), Result: json.RawMessage(`1`)}),
		},
	}})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func TestHostReplies(t *testing.T) {
	c := hostClient(t, replyApp(t), "/r")
	ev := func(name string) live.ServerMessage {
		t.Helper()
		m, err := c.Event(ui.Event{Target: "c1:" + name, Type: "click"})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	for name, want := range map[string]string{
		"Val":    `{"value":"3.5"}`,
		"Opts":   `{"options":[{"value":"dar","label":"Dar"},{"group":"North","options":[{"value":"aru","label":"Arusha"}]}]}`,
		"Fields": `{"fields":{"city":"Dar","primary":true}}`,
		"Cmds":   `{"js":[["show",{"to":{"sel":"#x"}}]]}`,
	} {
		if m := ev(name); m.Error != "" || string(m.Result) != want {
			t.Errorf("%s: %s, error %q; want %s", name, m.Result, m.Error, want)
		}
	}
	for _, name := range []string{"BadCmd", "BadKey", "Both"} {
		if m := ev(name); m.Error == "" || len(m.Result) != 0 {
			t.Errorf("%s: no error: %+v", name, m)
		}
	}
}

func TestHostPushIntoAndRead(t *testing.T) {
	app := replyApp(t)
	c := hostClient(t, app, "/r")
	page := html.UnescapeString(c.HTML())
	if !strings.Contains(page, `data-vk-js-click="[["push",{"h":"c1:Val","args":[3],"result":true,"into":"#out","mode":"append"}]]"`) {
		t.Fatalf("the push into a target: %s", page)
	}
	at := ui.WithPushScope(context.Background(), "/r") // what the page signs for: its path
	ref := ui.HostPushRef(at, "R", "Opts")
	if !strings.Contains(page, `data-vk-js-change="[["push",{"m":"`+ref+`","args":[{"$read":{"value":true}}],"read":true,"result":true,"into":{"ref":"city"}}]]"`) {
		t.Fatalf("the read: %s", page)
	}
	call, err := ui.ParseHostPushCall(at, ref, `["tz"]`)
	if err != nil || call.Component != "R" || call.Event != "Opts" || string(call.Args[0]) != `"tz"` {
		t.Fatalf("parse: %+v %v", call, err)
	}
	if _, err := ui.ParseHostPushCall(ui.WithPushScope(context.Background(), "/other"), ref, ""); err != ui.ErrPushRef {
		t.Fatalf("a ref of another scope: %v", err)
	}
	if _, err := ui.ParseHostPushCall(at, ref[:len(ref)-2]+"xx", ""); err != ui.ErrPushRef {
		t.Fatalf("a forged ref: %v", err)
	}
	res, err := app.Read(context.Background(), call.Component, call.Event, call.Args)
	if j, _ := json.Marshal(res); err != nil || !strings.HasPrefix(string(j), `{"options":[`) {
		t.Fatalf("read: %s %v", j, err)
	}
	if _, err := app.Read(context.Background(), "R", "Nope", nil); err == nil {
		t.Fatal("a read of no event answered")
	}
}

func TestNavigateReplace(t *testing.T) {
	j, err := ui.EncodeJS(context.Background(), ui.JS.NavigateReplace("/orders/7"))
	if err != nil || string(j) != `[["navigate",{"href":"/orders/7","replace":true}]]` {
		t.Fatalf("%s %v", j, err)
	}
	if _, err := ui.EncodeResult(context.Background(), []string{"x"}); err == nil {
		t.Fatal("a []string result encoded")
	}
}
