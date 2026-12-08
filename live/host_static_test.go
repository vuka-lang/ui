package live_test

import (
	"context"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

const staticApp = `{
  "v": 0, "name": "app",
  "routes": [{"path": "/", "component": "Report"}],
  "components": [{
    "name": "Report", "live": false,
    "ir": {"s": ["<h1>", "</h1>"], "d": [{"t": "v", "p": ["title"], "esc": "text"}]},
    "state": {"title": {"kind": "string"}}, "events": []
  }]
}`

// A non-live page mounts for the request, renders and unmounts: plain HTML,
// no instance id, the host asked once each way.
func TestHostStaticPage(t *testing.T) {
	m, err := host.DecodeManifest([]byte(staticApp))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Report": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			return map[string]any{"title": "Q4"}, nil, nil
		},
	}})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	h := app.Tag("/")
	var b strings.Builder
	if err := h.Static().Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); got != "<h1>Q4</h1>" {
		t.Fatalf("plain HTML, no ids: %q", got)
	}
	var _ ui.Node = h.Static()
	if got := methodsOf(f); got != "mount,unmount" {
		t.Fatalf("calls %s", got)
	}
}

func TestHostStaticPageRefusesWhatNeedsALivePage(t *testing.T) {
	for name, tc := range map[string]struct{ from, to, want string }{
		"change": {`"events": []`, `"events": [], "on_change": true`, "has no change call"},
		"signal": {`"title": {"kind": "string"}`, `"title": {"kind": "string"}, "open": {"kind": "signal", "initial": false}`, "signal field"},
	} {
		t.Run(name, func(t *testing.T) {
			bad := strings.Replace(staticApp, tc.from, tc.to, 1)
			if _, err := host.DecodeManifest([]byte(bad)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
		})
	}
}

func methodsOf(f *hosttest.Fake) string {
	var ms []string
	for _, c := range f.Calls() {
		ms = append(ms, c.Method)
	}
	return strings.Join(ms, ",")
}
