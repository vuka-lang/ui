package host

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// identityManifest is a manifest with an identity block and gated routes
// and endpoints.
const identityManifest = `{
  "v": 0, "name": "shop",
  "identity": {"login": "/signin", "user_cache": "5m", "live_recheck": "30s",
               "roles": {"clerk": ["orders.read", "orders.write"]},
               "throttle": {"per_login": 3, "per_ip": 10, "window": "10m"},
               "failed_login_time": "100ms"},
  "routes": [
    {"path": "/", "component": "Home"},
    {"path": "/account", "component": "Home", "auth": {"require": "user"}},
    {"path": "/orders", "component": "Home", "auth": {"requires": ["orders.read"]}}
  ],
  "endpoints": [{"method": "POST", "path": "/orders", "auth": {"requires_any": ["orders.write", "admin"]}}],
  "components": [{"name": "Home", "ir": {"s": ["<p>hi</p>"], "d": []}, "state": {}, "events": []}]
}`

func TestIdentityManifest(t *testing.T) {
	m, err := DecodeManifest([]byte(identityManifest))
	if err != nil {
		t.Fatal(err)
	}
	id := m.Identity
	if id.LoginPath() != "/signin" || id.Roles["clerk"][1] != "orders.write" {
		t.Fatalf("identity: %+v", id)
	}
	uc, lr, fl, err := id.Durations()
	if err != nil || uc != 5*time.Minute || lr != 30*time.Second || fl != 100*time.Millisecond {
		t.Fatalf("durations: %v %v %v %v", uc, lr, fl, err)
	}
	pl, pi, w, err := id.ThrottleLimits()
	if err != nil || pl != 3 || pi != 10 || w != 10*time.Minute {
		t.Fatalf("throttle: %d %d %v %v", pl, pi, w, err)
	}
	if m.Routes[0].Auth != nil || m.Routes[1].Auth.String() != "Required" || m.Routes[2].Auth.String() != "Requires orders.read" {
		t.Fatalf("routes: %+v", m.Routes)
	}
	if m.Endpoints[0].Auth.String() != "RequiresAny orders.write, admin" {
		t.Fatalf("endpoint: %+v", m.Endpoints[0].Auth)
	}
	if at, ok := m.Gated(); !ok || at != "route /account" {
		t.Fatalf("Gated: %s %v", at, ok)
	}

	// the defaults, as the Go auth module's
	var none *IdentityConfig
	uc, lr, fl, _ = none.Durations()
	pl, pi, w, _ = none.ThrottleLimits()
	if none.LoginPath() != "/login" || uc != 0 || lr != time.Minute || fl != 300*time.Millisecond || pl != 5 || pi != 50 || w != 15*time.Minute {
		t.Fatalf("defaults: %v %v %v %d %d %v", uc, lr, fl, pl, pi, w)
	}
}

func TestIdentityManifestErrors(t *testing.T) {
	for _, tc := range []struct{ old, new, want string }{
		{`{"require": "user"}`, `{"require": "admin"}`, `the one value is "user"`},
		{`{"require": "user"}`, `{"requires": []}`, "an empty list"},
		{`{"require": "user"}`, `{"requires": [""]}`, "an empty perm"},
		{`{"require": "user"}`, `{"require": "user", "requires": ["x"]}`, `one of "require"`},
		{`{"require": "user"}`, `{}`, `one of "require"`},
		{`{"require": "user"}`, `{"role": "x"}`, "unknown field"},
		{`"user_cache": "5m"`, `"user_cache": "soon"`, "isn't a duration"},
		{`"user_cache": "5m"`, `"user_cache": "-1s"`, "is negative"},
		{`"login": "/signin"`, `"login": "signin"`, "isn't a path"},
		{`"window": "10m"`, `"window": "0s"`, "isn't a positive duration"},
		{`"per_ip": 10`, `"per_ip": -1`, "a negative count"},
		{`"clerk": [`, `"": [`, "a role with an empty name"},
	} {
		src := strings.Replace(identityManifest, tc.old, tc.new, 1)
		if _, err := DecodeManifest([]byte(src)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.new, err, tc.want)
		}
	}
}

// Gates decide as Go's auth gates do: a sign-in, every perm, one of them;
// wildcards in the user's perms count.
func TestGateAllow(t *testing.T) {
	u := &User{ID: "7", Perms: []string{"orders.*", "reports.read"}}
	for _, tc := range []struct {
		g    *Gate
		u    *User
		want error
	}{
		{nil, nil, nil},
		{&Gate{Require: "user"}, nil, ErrUnauthenticated},
		{&Gate{Require: "user"}, u, nil},
		{&Gate{Requires: []string{"orders.write", "reports.read"}}, u, nil},
		{&Gate{Requires: []string{"orders.write", "admin"}}, u, ErrForbidden},
		{&Gate{Requires: []string{"admin"}}, nil, ErrUnauthenticated},
		{&Gate{RequiresAny: []string{"admin", "orders.cancel"}}, u, nil},
		{&Gate{RequiresAny: []string{"admin", "users.read"}}, u, ErrForbidden},
		{&Gate{Requires: []string{"anything"}}, &User{ID: "1", Perms: []string{"*"}}, nil},
	} {
		if err := tc.g.Allow(tc.u); !errors.Is(err, tc.want) {
			t.Errorf("%v allow %+v: %v, want %v", tc.g, tc.u, err, tc.want)
		}
	}
	if PermMatch("orders.*", "ordersx") || !PermMatch("orders.*", "orders.a.b") || PermMatch("orders", "orders.read") {
		t.Fatal("PermMatch")
	}
}

// The identity's wire: a visitor's user, the session write's sign-in,
// sign-out and login outcome.
func TestIdentityWire(t *testing.T) {
	b, _ := json.Marshal(Visitor{ID: "v", Values: map[string]any{}, User: &User{ID: "7", Perms: []string{"a"}, Roles: []string{}, Record: map[string]any{"name": "Ann"}}, Call: "c1"})
	if want := `{"id":"v","values":{},"user":{"id":"7","perms":["a"],"roles":[],"record":{"name":"Ann"}},"call":"c1"}`; string(b) != want {
		t.Fatalf("visitor: %s", b)
	}
	var res Response
	if err := json.Unmarshal([]byte(`{"status":303,"session":{"sign_in":{"user":"7"},"login":{"login":"ann@example.com","user":"7","ok":true}}}`), &res); err != nil {
		t.Fatal(err)
	}
	if res.Session.Empty() || res.Session.SignIn.User != "7" || !res.Session.Login.OK || res.Session.Login.Login != "ann@example.com" {
		t.Fatalf("sign-in: %+v", res.Session)
	}
	if (&SessionWrite{SignOut: true}).Empty() || (&SessionWrite{Login: &LoginAttempt{}}).Empty() {
		t.Fatal("Empty")
	}
	var lu LoadUserResult
	if err := json.Unmarshal([]byte(`{"user": null}`), &lu); err != nil || lu.User != nil {
		t.Fatalf("load_user: %+v %v", lu, err)
	}
}
