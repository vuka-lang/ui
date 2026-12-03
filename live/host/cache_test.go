package host_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vuka-lang/ui/v2/live/host"
)

// cacheManifest is an app of pages over the host's variables site (shared)
// and cart (personal): / reads neither, /shop reads site in its tree and
// cart through a template its layout calls, /me reads csrfToken and
// messages alone; the routes' caches and the endpoints are the JSON given.
func cacheManifest(rootCache, shopCache, endpoints string) string {
	return `{"v":0,"name":"app",
	"context":[{"name":"site","fields":["title"]},{"name":"cart","personal":true}],
	"templates":[
		{"name":"components.Cart","params":[],"children":false,"ir":{"s":["<b>","</b>"],"d":[{"t":"v","p":["cart","n"],"esc":"text"}]}},
		{"name":"components.Bar","params":[],"children":false,"ir":{"s":["<nav>","</nav>"],"d":[{"t":"call","component":"components.Cart","args":{}}]}}],
	"layouts":[{"name":"shell","ir":{"s":["<div>","<main>","</main></div>"],"d":[{"t":"call","component":"components.Bar","args":{}},{"t":"slot"}]}}],
	"routes":[
		{"path":"/","component":"Home"` + rootCache + `},
		{"path":"/shop/{id}","component":"Shop","layouts":["shell"]` + shopCache + `},
		{"path":"/me","component":"Me","cache":{"ttl":5}}],
	"components":[
		{"name":"Home","ir":{"s":["<p>","</p>"],"d":[{"t":"v","p":["n"],"esc":"text"}]},"state":{"n":{"kind":"int"}},"events":[]},
		{"name":"Shop","ir":{"s":["<h1>","</h1>"],"d":[{"t":"v","p":["site","title"],"esc":"text"}]},"state":{"id":{"kind":"int","url":"id"}},"events":[]},
		{"name":"Me","ir":{"s":["<p title=\"","\"><i>","</i></p>"],"d":[{"t":"v","p":["csrfToken"],"esc":"attr"},{"t":"v","p":["messages"],"esc":"text"}]},"state":{},"events":[]}]` + endpoints + `}`
}

func TestDecodeCache(t *testing.T) {
	m, err := host.DecodeManifest([]byte(cacheManifest(`,"cache":{"ttl":60,"tags":["products","home"]}`, `,"cache":{"ttl":0.5,"personal":true}`,
		`,"endpoints":[{"method":"GET","path":"/api/items","cache":{"ttl":30,"tags":["products"]}},{"method":"POST","path":"/api/items"}]`)))
	if err != nil {
		t.Fatal(err)
	}
	c := m.Routes[0].Cache
	if c == nil || c.TTL != 60 || strings.Join(c.Tags, ",") != "products,home" || c.Personal || c.Duration() != time.Minute {
		t.Fatalf("%+v", c)
	}
	if c := m.Routes[1].Cache; c == nil || !c.Personal || c.Duration() != 500*time.Millisecond {
		t.Fatalf("%+v", c)
	}
	if e := m.Endpoints[0].Cache; e == nil || e.TTL != 30 || e.Tags[0] != "products" {
		t.Fatalf("%+v", e)
	}
	if m.Endpoints[1].Cache != nil {
		t.Fatal("an endpoint without a cache has one")
	}
	// a manifest without caches marshals as it did
	b, err := json.Marshal(&host.Route{Path: "/", Component: "C"})
	if err != nil || strings.Contains(string(b), "cache") {
		t.Fatalf("%s, %v", b, err)
	}
}

func TestDecodeCacheErrors(t *testing.T) {
	for _, tc := range []struct{ root, ep, want string }{
		{`,"cache":{"ttl":0}`, ``, `routes[0] (/).cache.ttl: 0, not a number of seconds`},
		{`,"cache":{"ttl":-1}`, ``, `routes[0] (/).cache.ttl: -1`},
		{`,"cache":{"ttl":86401}`, ``, `not a number of seconds from 0.001 to 86400`},
		{`,"cache":{}`, ``, `routes[0] (/).cache.ttl: 0`},
		{`,"cache":{"ttl":"60s"}`, ``, `cannot unmarshal string`},
		{`,"cache":{"ttl":1,"tags":[""]}`, ``, `routes[0] (/).cache.tags[0]: empty`},
		{`,"cache":{"ttl":1,"tags":["a","a"]}`, ``, `routes[0] (/).cache.tags: "a" twice`},
		{`,"cache":{"ttl":1,"per":true}`, ``, `unknown field "per"`},
		{``, `,"endpoints":[{"method":"POST","path":"/api","cache":{"ttl":1}}]`, `endpoints[0] (POST /api).cache: only a GET endpoint is cached`},
		{``, `,"endpoints":[{"method":"GET","path":"/api","cache":{"ttl":0}}]`, `endpoints[0] (GET /api).cache.ttl: 0`},
	} {
		_, err := host.DecodeManifest([]byte(cacheManifest(tc.root, ``, tc.ep)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s%s: %v, want %q", tc.root, tc.ep, err, tc.want)
		}
	}
}

// A route's variables are its tree's, its layouts', and the templates they
// call, through the templates those call; its personal ones are the host's
// alone, never the engine's built-ins.
func TestRouteVars(t *testing.T) {
	m, err := host.DecodeManifest([]byte(cacheManifest(`,"cache":{"ttl":1}`, `,"cache":{"ttl":1}`, ``)))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct{ vars, personal string }{
		{"", ""},
		{"cart,site", "cart"},
		{"csrfToken,messages", ""},
	} {
		r := m.Routes[i]
		if got := strings.Join(m.RouteVars(r), ","); got != want.vars {
			t.Errorf("%s: vars %q, want %q", r.Path, got, want.vars)
		}
		if got := strings.Join(m.PersonalVars(r), ","); got != want.personal {
			t.Errorf("%s: personal %q, want %q", r.Path, got, want.personal)
		}
	}
	if m.CachedPerVisitor(m.Routes[0]) || !m.CachedPerVisitor(m.Routes[1]) || m.CachedPerVisitor(m.Routes[2]) {
		t.Fatal("per visitor: / no, /shop (reads cart) yes, /me (built-ins alone) no")
	}
	// declared personal: per visitor whatever it reads
	m, err = host.DecodeManifest([]byte(cacheManifest(`,"cache":{"ttl":1,"personal":true}`, ``, ``)))
	if err != nil {
		t.Fatal(err)
	}
	if !m.CachedPerVisitor(m.Routes[0]) || m.CachedPerVisitor(m.Routes[1]) {
		t.Fatal("per visitor: / declared, /shop uncached")
	}
}
