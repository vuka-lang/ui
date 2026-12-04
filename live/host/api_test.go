package host

import (
	"strings"
	"testing"
	"time"
)

// apiManifest is a manifest with a token API, a CORS-only prefix and a
// [jwt] table.
const apiManifest = `{
  "v": 0, "name": "shop",
  "identity": {"token_ttl": "24h"},
  "routes": [{"path": "/", "component": "Home"}, {"path": "/shop/{id}", "component": "Home"}],
  "endpoints": [{"method": "GET", "path": "/api/orders", "auth": {"require": "user"}}],
  "components": [{"name": "Home", "ir": {"s": ["<p>hi</p>"], "d": []}, "state": {}, "events": []}],
  "config": [{"section": "jwt", "fields": {"key": "string", "issuer": "string", "leeway": "duration"}}],
  "api": [
    {"prefix": "/api/", "token_only": true,
     "cors": {"origins": ["https://shop.example"], "methods": ["GET", "POST"], "expose_headers": ["ETag"], "max_age": "10m"}},
    {"prefix": "/feeds", "cors": {"origins": ["*"]}}
  ]
}`

func TestAPIManifest(t *testing.T) {
	m, err := DecodeManifest([]byte(apiManifest))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.API) != 2 || !m.API[0].TokenOnly || m.API[0].CORS.Methods[1] != "POST" || m.API[1].CORS.Origins[0] != "*" {
		t.Fatalf("api: %+v", m.API)
	}
	if d, err := m.API[0].CORS.MaxAgeDuration(); err != nil || d != 10*time.Minute {
		t.Fatalf("max_age: %v %v", d, err)
	}
	for p, want := range map[string]bool{"/api": true, "/api/": true, "/api/orders/7": true, "/apix": false, "/": false, "/feeds/x": false} {
		if m.TokenOnlyPath(p) != want {
			t.Errorf("TokenOnlyPath(%q): want %v", p, want)
		}
	}
	if ttl, err := m.Identity.TokenTTLDuration(); err != nil || ttl != 24*time.Hour {
		t.Fatalf("token_ttl: %v %v", ttl, err)
	}
	if !m.JWTDeclared() {
		t.Fatal("[jwt] not seen")
	}
	if ttl, _ := (*IdentityConfig)(nil).TokenTTLDuration(); ttl != DefaultTokenTTL {
		t.Fatalf("default token_ttl: %v", ttl)
	}
}

func TestAPIManifestRefuses(t *testing.T) {
	for _, tc := range []struct{ name, from, to, want string }{
		{"not a path", `"prefix": "/feeds"`, `"prefix": "feeds"`, `prefix "feeds" isn't a path prefix`},
		{"twice", `"prefix": "/feeds"`, `"prefix": "/api"`, "a second api for the prefix"},
		{"says nothing", `{"prefix": "/feeds", "cors": {"origins": ["*"]}}`, `{"prefix": "/feeds"}`, "neither token_only, cors nor limit"},
		{"no origins", `"origins": ["*"]`, `"origins": []`, "no origins"},
		{"max_age", `"max_age": "10m"`, `"max_age": "soon"`, `max_age: "soon" isn't a duration`},
		{"a page under token_only", `"prefix": "/api/", "token_only": true`, `"prefix": "/shop", "token_only": true`, "the page route /shop/{id} lies under a token-only prefix"},
		{"unknown key", `"max_age": "10m"`, `"max_age": "10m", "allow": true`, `unknown field "allow"`},
		{"token_ttl", `"token_ttl": "24h"`, `"token_ttl": "-1h"`, "identity.token_ttl"},
		{"a jwt key", `"key": "string"`, `"secret": "string"`, "config [jwt]: secret isn't one of its keys"},
		{"a jwt kind", `"leeway": "duration"`, `"leeway": "int"`, `leeway is declared "int", not "duration"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(apiManifest, tc.from, tc.to, 1)
			if src == apiManifest {
				t.Fatal("the replacement didn't apply")
			}
			_, err := DecodeManifest([]byte(src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error holding %q", err, tc.want)
			}
		})
	}
}
