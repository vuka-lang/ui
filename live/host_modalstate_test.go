package live_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// A server-rendered let naming a synced signal reads the engine's replica:
// what the browser wrote and an event carried.
const modalStateApp = `{
  "v": 0, "name": "app", "routes": [{"path": "/", "component": "Repos"}],
  "components": [{"name": "Repos",
    "state": {"sync": {"kind": "signal", "initial": null, "sync": true}},
    "events": ["Noop"],
    "ir": {"s": ["<main><button class=\"go\"", ">go</button>", "", "</main>"], "d": [
      {"t": "send", "event": "Noop"},
      {"t": "let", "name": "u", "x": {"sigval": ["sync"]}},
      {"t": "if", "c": ["u"], "then": {"s": ["<p>", "</p>"], "d": [{"t": "v", "p": ["u", "Name"], "esc": "text"}]}, "else": null}]}}]}`

func TestHostLetReadsASyncedSignalsReplica(t *testing.T) {
	m, err := host.DecodeManifest([]byte(modalStateApp))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Repos": {
		Mount:  func(st map[string]any, _ string) (map[string]any, []string, error) { return st, nil, nil },
		Events: map[string]func(map[string]any, []any) (map[string]any, error){"Noop": func(st map[string]any, _ []any) (map[string]any, error) { return st, nil }},
	}})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/")
	if got := c.HTML(); strings.Contains(got, "<p>") {
		t.Fatalf("closed: %s", got)
	}
	v, _ := json.Marshal(map[string]any{"Name": "repo-7"})
	if _, err := c.Event(ui.Event{Target: "c1:Noop", Type: "click", States: map[string]ui.StateWrite{"c1:sync:1": {V: v, N: 1}}}); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, "<p>repo-7</p>") {
		t.Fatalf("the replica's value isn't rendered:\n%s", got)
	}
}
