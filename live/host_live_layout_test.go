package live_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

const liveLayoutApp = `{
  "v": 0,
  "name": "app",
  "layouts": [{"name": "shell", "component": "layouts.Shell"}],
  "routes": [{"path": "/", "component": "Board", "layouts": ["shell"]}],
  "components": [{
    "name": "Board",
    "ir": {"s": ["<p>", "</p><button class=\"go\"", ">go</button>"], "d": [{"t": "v", "p": ["title"], "esc": "text"}, {"t": "send", "event": "Go"}]},
    "state": {"title": {"kind": "string"}},
    "events": ["Go"]
  }, {
    "name": "layouts.Shell",
    "embedded": true,
    "children": true,
    "ir": {
      "s": ["<div class=\"shell\"><b>", "</b>", "<button class=\"menu\"", ">menu</button></div>"],
      "d": [
        {"t": "v", "p": ["opened"], "esc": "text"},
        {"t": "children"},
        {"t": "send", "event": "Toggle"}
      ]
    },
    "state": {"opened": {"kind": "int"}},
    "events": ["Toggle"]
  }]
}`

// A live layout wraps the page with an instance of its own: its event
// patches its state and leaves the page's, the page's event leaves the
// layout's state and mount alone.
func TestHostLiveLayout(t *testing.T) {
	m, err := host.DecodeManifest([]byte(liveLayoutApp))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{
		"Board": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				return map[string]any{"title": "one"}, nil, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Go": func(st map[string]any, _ []any) (map[string]any, error) { st["title"] = "two"; return st, nil },
			},
		},
		"layouts.Shell": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				st["opened"] = float64(0)
				return st, nil, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Toggle": func(st map[string]any, _ []any) (map[string]any, error) {
					st["opened"] = float64(hosttest.Num(st["opened"]) + 1)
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
	if got := c.HTML(); !strings.Contains(got, "<b>0</b>") || !strings.Contains(got, "<p>one</p>") {
		t.Fatalf("first render: %s", got)
	}
	if err := c.Click(".menu"); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, "<b>1</b>") || !strings.Contains(got, "<p>one</p>") {
		t.Fatalf("the layout's event: %s", got)
	}
	if err := c.Click(".go"); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, "<b>1</b>") || !strings.Contains(got, "<p>two</p>") {
		t.Fatalf("the page's event keeps the layout's state: %s", got)
	}
	if n := len(f.CallsOf("mount")); n != 2 {
		t.Fatalf("%d mounts: the page's and the layout's, once each", n)
	}
}

func TestHostLiveLayoutChecks(t *testing.T) {
	for name, tc := range map[string]struct{ from, to, want string }{
		"no children": {`"children": true,
    "ir": {
      "s": ["<div class=\"shell\"><b>", "</b>", "<button class=\"menu\"", ">menu</button></div>"],
      "d": [
        {"t": "v", "p": ["opened"], "esc": "text"},
        {"t": "children"},
        {"t": "send", "event": "Toggle"}
      ]
    },`, `"ir": {"s": ["<div class=\"shell\"><b>", "</b><button class=\"menu\"", ">menu</button></div>"], "d": [{"t": "v", "p": ["opened"], "esc": "text"}, {"t": "send", "event": "Toggle"}]},`, "takes no content"},
		"not embedded": {`"embedded": true,`, ``, "isn't embedded"},
		"unknown":      {`"component": "layouts.Shell"`, `"component": "layouts.Nope"`, "isn't one the manifest declares"},
		"with ir":      {`"component": "layouts.Shell"`, `"component": "layouts.Shell", "ir": {"s": ["x"], "d": []}`, "has no \"ir\""},
	} {
		t.Run(name, func(t *testing.T) {
			bad := strings.Replace(liveLayoutApp, tc.from, tc.to, 1)
			if _, err := host.DecodeManifest([]byte(bad)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
		})
	}
}
