package live_test

import (
	"context"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// ctx.shared.name reads the app's shared data, the manifest's template
// variable "shared", and only as ctx.shared: the variable has no bare name.

const sharedManifest = `{"v":0,"name":"app","context":[{"name":"shared","fields":["appName","year"],"personal":true}],
  "routes":[{"path":"/","component":"C"}],
  "components":[{"name":"C","ir":{"s":["<h1>","</h1><i>","</i>"],"d":[{"t":"v","p":["ctx","shared","appName"],"esc":"text"},{"t":"v","p":["ctx","shared","year"],"esc":"text"}]},"state":{},"events":[]}]}`

func TestHostCtxShared(t *testing.T) {
	m, err := host.DecodeManifest([]byte(sharedManifest))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, hosttest.NewFake(map[string]hosttest.Behavior{"C": {}}))
	if err != nil {
		t.Fatal(err)
	}
	p := newProcs(map[string]func() any{"shared": func() any { return map[string]any{"appName": "Portal", "year": 2026} }})
	c := contextClient(t, app, p)
	if got := c.HTML(); !strings.Contains(got, "<h1>Portal</h1><i>2026</i>") {
		t.Fatalf("ctx.shared:\n%s", got)
	}
	if p.count("shared") != 1 {
		t.Fatalf("the processor ran %d times for one render", p.count("shared"))
	}
	if _, _, ok := live.BroadcastKeyOf(c.S); ok {
		t.Fatal("a page reading personal shared data shares its render")
	}
}

func TestHostCtxSharedChecked(t *testing.T) {
	for name, tc := range map[string]struct{ manifest, want string }{
		"a bare read":   {strings.Replace(sharedManifest, `"p":["ctx","shared","appName"]`, `"p":["shared","appName"]`, 1), "ctx.shared"},
		"no such field": {strings.Replace(sharedManifest, `"ctx","shared","year"`, `"ctx","shared","yeer"`, 1), `no field "yeer"`},
		"undeclared":    {strings.Replace(sharedManifest, `"context":[{"name":"shared","fields":["appName","year"],"personal":true}],`, "", 1), "declares no shared data"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := host.DecodeManifest([]byte(tc.manifest))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// ctx.can(ability, record) asks the host with the record the template
// reads, once per ability and record in a render.

const canManifest = `{"v":0,"name":"app",
  "routes":[{"path":"/","component":"C"}],
  "components":[{"name":"C","ir":{"s":["<ul>","","</ul>"],"d":[
    {"t":"for","over":["orders"],"as":"o","tree":{"s":["<li>","","</li>"],"d":[{"t":"v","p":["o","id"],"esc":"text"},
      {"t":"if","c":{"op":"can","args":[{"lit":"update"},{"p":["o"]}]},"then":{"s":["<a>edit</a>"],"d":[]},"else":null}]}},
    {"t":"if","c":{"op":"can","args":[{"lit":"update"},{"p":["missing"]}]},"then":{"s":["<u>ghost</u>"],"d":[]},"else":null}]},
    "state":{"orders":{"kind":"any"},"missing":{"kind":"any"}},"events":[]}]}`

func canClient(t *testing.T, can func(string, any) (bool, error)) (string, *hosttest.Fake) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(canManifest))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"C": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["orders"] = []any{map[string]any{"id": 1, "owner": "7"}, map[string]any{"id": 2, "owner": "8"}, map[string]any{"id": 1, "owner": "7"}}
			return st, nil, nil
		},
	}})
	f.CanFunc = can
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	p := newProcs(map[string]func() any{host.CtxName: func() any { return host.CtxValue(&host.User{ID: "7"}) }})
	return contextClient(t, app, p).HTML(), f
}

func TestHostCtxCanRecord(t *testing.T) {
	html, f := canClient(t, func(ability string, rec any) (bool, error) {
		return ability == "update" && rec.(map[string]any)["owner"] == "7", nil
	})
	if !strings.Contains(html, "<li>1<a>edit</a></li>") || !strings.Contains(html, "<li>2</li>") || strings.Contains(html, "ghost") {
		t.Fatalf("a policy on records:\n%s", html)
	}
	calls := f.CallsOf("can")
	if len(calls) != 2 { // the same record twice asks once; no record asks none
		t.Fatalf("%d can calls: %+v", len(calls), calls)
	}
}

func TestHostCtxCanNeedsTheHost(t *testing.T) {
	m, _ := host.DecodeManifest([]byte(canManifest))
	f := hosttest.NewFake(map[string]hosttest.Behavior{"C": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["orders"] = []any{map[string]any{"id": 1}}
			return st, nil, nil
		},
	}})
	app, err := host.NewApp(m, noCan{f})
	if err != nil {
		t.Fatal(err)
	}
	p := newProcs(map[string]func() any{host.CtxName: func() any { return host.CtxValue(nil) }})
	s, err := app.NewSession(ui.WithVarSource(context.Background(), p), "/")
	if err == nil {
		defer s.Close()
		if _, err = livetest.Join(s, 2); err == nil || !strings.Contains(err.Error(), "takes no can") {
			t.Fatalf("a record ability rendered for a host that takes no can: %v", err)
		}
	}
}

// noCan is a bridge that hides its host's optional can call.
type noCan struct{ host.HostBridge }

func TestHostCanArity(t *testing.T) {
	bad := strings.Replace(canManifest, `{"lit":"update"},{"p":["missing"]}`, `{"lit":"a"},{"lit":"b"},{"lit":"c"}`, 1)
	if _, err := host.DecodeManifest([]byte(bad)); err == nil || !strings.Contains(err.Error(), "can takes") {
		t.Fatalf("three operands: %v", err)
	}
}
