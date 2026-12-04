package host_test

import (
	"strings"
	"testing"
	"time"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// limitManifest declares a limit on a route, an endpoint, an API prefix
// and a raw prefix.
const limitManifest = `{
  "v": 0, "name": "shop",
  "routes": [
    {"path": "/", "component": "Home"},
    {"path": "/reports", "component": "Home", "limit": {"rate": 1, "per": "1h", "events": true}}
  ],
  "endpoints": [
    {"method": "GET", "path": "/scarce", "limit": {"rate": 2, "burst": 3, "key": "ip"}},
    {"method": "GET", "path": "/api/orders"}
  ],
  "components": [{"name": "Home", "ir": {"s": ["<p>hi</p>"], "d": []}, "state": {}, "events": []}],
  "api": [{"prefix": "/api/", "limit": {"rate": 5, "per": "30s"}}],
  "raw": [{"prefix": "/hooks/", "limit": {"rate": 4, "key": "user"}}]
}`

func TestLimitManifest(t *testing.T) {
	m, err := host.DecodeManifest([]byte(limitManifest))
	if err != nil {
		t.Fatal(err)
	}
	r := m.Routes[1].Limit
	if r == nil || r.Rate != 1 || !r.Events || r.Window() != time.Hour || r.Cap() != 1 {
		t.Fatalf("route limit: %+v", r)
	}
	e := m.Endpoints[0].Limit
	if e == nil || e.Cap() != 5 || e.Window() != host.DefaultLimitWindow || !e.ByIP() {
		t.Fatalf("endpoint limit: %+v", e)
	}
	if m.Endpoints[1].Limit != nil {
		t.Fatal("an endpoint without a limit has one")
	}
	if a := m.API[0].Limit; a == nil || a.Window() != 30*time.Second || a.ByIP() {
		t.Fatalf("api limit: %+v", m.API[0].Limit)
	}
	if w := m.Raw[0].Limit; w == nil || w.Rate != 4 || w.Key != "user" || w.ByIP() {
		t.Fatalf("raw limit: %+v", m.Raw[0].Limit)
	}
	app, err := host.NewApp(m, hosttest.NewFake(nil))
	if err != nil {
		t.Fatal(err)
	}
	if p, l := app.RouteLimit("/reports"); l == nil || l.Rate != 1 || p != "/reports" {
		t.Fatalf("RouteLimit(/reports): %q %+v", p, l)
	}
	if p, l := app.RouteLimit("/"); l != nil || p != "" {
		t.Fatalf("RouteLimit(/): %q %+v", p, l)
	}
	if p, l := app.RouteLimit("/nowhere"); l != nil || p != "" {
		t.Fatalf("RouteLimit(/nowhere): %q %+v", p, l)
	}
}

func TestLimitManifestRefuses(t *testing.T) {
	for _, tc := range []struct{ name, from, to, want string }{
		{"no rate", `{"rate": 2, "burst": 3, "key": "ip"}`, `{"burst": 3}`, "endpoints[0] (GET /scarce).limit.rate: 0; a limit admits at least 1 request"},
		{"burst", `"rate": 2, "burst": 3`, `"rate": 2, "burst": -1`, "limit.burst: -1"},
		{"per", `"rate": 5, "per": "30s"`, `"rate": 5, "per": "fast"`, `api[0] (/api/).limit.per: "fast" isn't a duration`},
		{"per range", `"rate": 5, "per": "30s"`, `"rate": 5, "per": "25h"`, "a window is 1s to 1h"},
		{"key", `"key": "user"`, `"key": "session"`, `raw[0] (/hooks/).limit.key: "session"`},
		{"events off a route", `{"rate": 2, "burst": 3, "key": "ip"}`, `{"rate": 2, "events": true}`, "limit.events: only a route's limit counts live events"},
		{"unknown key", `{"rate": 5, "per": "30s"}`, `{"rate": 5, "rpm": 7}`, `unknown field "rpm"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(limitManifest, tc.from, tc.to, 1)
			if src == limitManifest {
				t.Fatal("the replacement changed nothing")
			}
			_, err := host.DecodeManifest([]byte(src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error holding %q", err, tc.want)
			}
		})
	}
}
