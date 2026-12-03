package host

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Identity (vuka-lang/web#180, vuka-lang/vuka docs/design/host-engine.md,
// "Identity"): who a host app's visitor is signed in as, under the
// "identity" capability. The engine keeps the sign-in in the visitor's
// session and loads the user from the host (the load_user call), as a Go
// app's auth module keeps its session and loads the user through the
// app's Users; a host signs a visitor in and out through a result's
// session write (SignIn, SignOut), and reads the user on every call's
// visitor (Visitor.User).

// IdentityConfig is the manifest's "identity": how the engine treats
// sign-ins, mirroring the Go auth module's Config. Every key is
// optional; durations are Go duration strings ("5m", "90s").
type IdentityConfig struct {
	// Login is where a page visit without a sign-in is sent by a route's
	// gate, with ?next=<the page> (auth.Config.LoginPath); "/login" by
	// default.
	Login string `json:"login,omitempty"`
	// UserCache keeps the user load_user returns this long, so a request
	// of a signed-in visitor needs no load_user call (auth.Config.UserCache);
	// "0s" (the default) loads it once per HTTP request.
	UserCache string `json:"user_cache,omitempty"`
	// LiveRecheck is how often a live page loads its user again to see
	// that it is still there with the same perms and roles
	// (auth.Config.LiveRecheck); "60s" by default, a negative duration
	// for never.
	LiveRecheck string `json:"live_recheck,omitempty"`
	// Roles maps a role to its perms: a user's roles add them
	// (auth.Config.Roles).
	Roles map[string][]string `json:"roles,omitempty"`
	// Throttle limits failed logins (auth.Config.Throttle); the Go
	// defaults (5 per login, 50 per address, in 15 minutes) when absent.
	Throttle *Throttle `json:"throttle,omitempty"`
	// FailedLoginTime is the least time a call reporting a failed login
	// takes to answer (auth.Config.FailedLoginTime); "300ms" by default,
	// a negative duration for none.
	FailedLoginTime string `json:"failed_login_time,omitempty"`
	// TokenTTL is how long a bearer token issue_token makes lasts without
	// a ttl of its own (auth.Config.TokenTTL; tokens.go); "720h" (30 days)
	// by default.
	TokenTTL string `json:"token_ttl,omitempty"`
}

// Throttle is the manifest's identity.throttle: after PerLogin failures
// for one login, or for the account a login finds, or PerIP from one
// address, within Window, further attempts are refused until the oldest
// failure is Window old (auth.Throttle). A zero count turns its limit
// off.
type Throttle struct {
	PerLogin int    `json:"per_login"`
	PerIP    int    `json:"per_ip"`
	Window   string `json:"window"`
}

// Durations are the config's durations, defaults applied.
func (c *IdentityConfig) Durations() (userCache, liveRecheck, failedLogin time.Duration, err error) {
	if c == nil {
		c = &IdentityConfig{}
	}
	parse := func(name, s string, def time.Duration) (time.Duration, error) {
		if s == "" {
			return def, nil
		}
		d, err := time.ParseDuration(s)
		if err != nil {
			return 0, fmt.Errorf("identity.%s: %q isn't a duration (\"5m\", \"90s\")", name, s)
		}
		return d, nil
	}
	if userCache, err = parse("user_cache", c.UserCache, 0); err != nil {
		return
	}
	if liveRecheck, err = parse("live_recheck", c.LiveRecheck, time.Minute); err != nil {
		return
	}
	if liveRecheck == 0 {
		liveRecheck = time.Minute
	}
	if failedLogin, err = parse("failed_login_time", c.FailedLoginTime, 300*time.Millisecond); err != nil {
		return
	}
	if failedLogin == 0 {
		failedLogin = 300 * time.Millisecond
	}
	return
}

// LoginPath is Login, "/login" by default.
func (c *IdentityConfig) LoginPath() string {
	if c == nil || c.Login == "" {
		return "/login"
	}
	return c.Login
}

// ThrottleLimits are the throttle's counts and window, the Go defaults
// when there is no throttle.
func (c *IdentityConfig) ThrottleLimits() (perLogin, perIP int, window time.Duration, err error) {
	if c == nil || c.Throttle == nil {
		return 5, 50, 15 * time.Minute, nil
	}
	t := c.Throttle
	window, err = time.ParseDuration(t.Window)
	if err != nil || window <= 0 {
		return 0, 0, 0, fmt.Errorf("identity.throttle.window: %q isn't a positive duration (\"15m\")", t.Window)
	}
	return t.PerLogin, t.PerIP, window, nil
}

func (c *IdentityConfig) check() error {
	if c == nil {
		return nil
	}
	if c.Login != "" && (!strings.HasPrefix(c.Login, "/") || strings.HasPrefix(c.Login, "//")) {
		return fmt.Errorf("identity.login: %q isn't a path of the app (\"/login\")", c.Login)
	}
	uc, _, _, err := c.Durations()
	if err != nil {
		return err
	}
	if uc < 0 {
		return fmt.Errorf("identity.user_cache: %s is negative (\"0s\" loads the user once per request)", c.UserCache)
	}
	for role, perms := range c.Roles {
		if role == "" {
			return fmt.Errorf("identity.roles: a role with an empty name")
		}
		for _, p := range perms {
			if p == "" {
				return fmt.Errorf("identity.roles.%s: an empty perm", role)
			}
		}
	}
	if c.Throttle != nil {
		if c.Throttle.PerLogin < 0 || c.Throttle.PerIP < 0 {
			return fmt.Errorf("identity.throttle: a negative count")
		}
		if _, _, _, err := c.ThrottleLimits(); err != nil {
			return err
		}
	}
	return nil
}

// Gate is a route's or an endpoint's "auth": what it needs of the
// visitor, the declarative form of a Go route's @auth.Required,
// @auth.Requires and @auth.RequiresAny. One key, one of:
// {"require": "user"} a sign-in; {"requires": [perms…]} a sign-in with
// every perm; {"requires_any": [perms…]} a sign-in with one of them.
// Perms match as Go's do: "orders.*" grants everything under orders, "*"
// everything. A route or endpoint without one is open to everyone, as
// with auth.Config.PublicByDefault.
type Gate struct {
	Require     string   `json:"require,omitempty"`
	Requires    []string `json:"requires,omitempty"`
	RequiresAny []string `json:"requires_any,omitempty"`
}

func (g *Gate) check(at string) error {
	if g == nil {
		return nil
	}
	n := 0
	if g.Require != "" {
		n++
		if g.Require != "user" {
			return fmt.Errorf("%s.auth: require %q: the one value is \"user\"", at, g.Require)
		}
	}
	for _, l := range []struct {
		name  string
		perms []string
	}{{"requires", g.Requires}, {"requires_any", g.RequiresAny}} {
		if l.perms == nil {
			continue
		}
		n++
		if len(l.perms) == 0 {
			return fmt.Errorf("%s.auth: %s: an empty list (a sign-in alone is {\"require\": \"user\"})", at, l.name)
		}
		for _, p := range l.perms {
			if p == "" {
				return fmt.Errorf("%s.auth: %s: an empty perm", at, l.name)
			}
		}
	}
	if n != 1 {
		return fmt.Errorf("%s.auth: one of \"require\", \"requires\" and \"requires_any\"", at)
	}
	return nil
}

// String is the gate as the engine's notes name it, as Go's gates are
// named.
func (g *Gate) String() string {
	switch {
	case g == nil:
		return "Public"
	case g.Requires != nil:
		return "Requires " + strings.Join(g.Requires, ", ")
	case g.RequiresAny != nil:
		return "RequiresAny " + strings.Join(g.RequiresAny, ", ")
	}
	return "Required"
}

// Allow is nil when a visitor signed in as u (nil: anonymous) may pass
// g: ErrUnauthenticated without a sign-in, ErrForbidden without the
// perms.
func (g *Gate) Allow(u *User) error {
	if g == nil {
		return nil
	}
	if u == nil {
		return ErrUnauthenticated
	}
	switch {
	case g.Requires != nil:
		for _, p := range g.Requires {
			if !u.Can(p) {
				return ErrForbidden
			}
		}
	case g.RequiresAny != nil:
		for _, p := range g.RequiresAny {
			if u.Can(p) {
				return nil
			}
		}
		return ErrForbidden
	}
	return nil
}

// The errors of Gate.Allow.
var (
	ErrUnauthenticated = &Error{Code: "unauthenticated", Message: "a sign-in is needed"}
	ErrForbidden       = &Error{Code: "forbidden", Message: "forbidden"}
)

// User is a visitor's signed-in identity as calls carry it
// (Visitor.User): the user id, its perms (its own and its roles',
// expanded) and roles, and Record, what the host's load_user returned
// for it. Go's auth.Identity, the record its User.
type User struct {
	ID     string   `json:"id"`
	Perms  []string `json:"perms"`
	Roles  []string `json:"roles"`
	Record any      `json:"record"`
}

// Can reports whether u has perm, directly or by a wildcard: "orders.*"
// grants everything under orders, "*" everything (auth.Identity.Can).
func (u *User) Can(perm string) bool {
	if u == nil {
		return false
	}
	for _, p := range u.Perms {
		if PermMatch(p, perm) {
			return true
		}
	}
	return false
}

// PermMatch reports whether the granted perm p covers perm: equal, "*",
// or "x.*" for perm under x.
func PermMatch(p, perm string) bool {
	switch {
	case p == perm, p == "*":
		return true
	case strings.HasSuffix(p, ".*"):
		return strings.HasPrefix(perm, p[:len(p)-1])
	}
	return false
}

// SignIn is a session write's "sign_in": the visitor is signed in as
// User, a user id load_user knows. The engine loads the user afresh,
// gives the session a new id and cookie (as a cycle), and closes the old
// session's live pages, as Go's auth.SignIn does; like a cycle it needs
// an HTTP response.
type SignIn struct {
	User string `json:"user"`
}

// LoginAttempt is a session write's "login": the outcome of a password
// check, which the engine's login throttle counts (auth.Login's). Login
// is what the visitor typed (an email, a username), User the account it
// found when it found one, OK whether the password was right. A failure
// is counted and its answer padded to identity.failed_login_time; a
// success clears the login's and the account's failures — unless the
// throttle holds them, which refuses the whole result (429 for a
// request, a "throttled" error for another call).
type LoginAttempt struct {
	Login string `json:"login"`
	User  string `json:"user,omitempty"`
	OK    bool   `json:"ok"`
}

// UserLoader is a bridge whose host answers load_user: what the
// "identity" capability needs.
type UserLoader interface {
	// LoadUser is the user whose id req.ID is: Found false when there is
	// none (the user is gone: a session signed in as it is signed out).
	LoadUser(ctx context.Context, req LoadUserRequest) (LoadUserResult, error)
}

// LoadUserRequest is load_user's params.
type LoadUserRequest struct {
	ID string `json:"id"`
}

// LoadUserResult is load_user's result: {"user": <record>, "perms",
// "roles"}, {"user": null} for no such user. Perms and roles are
// optional; a role's perms come from the manifest's identity.roles.
type LoadUserResult struct {
	User  any      `json:"user"`
	Perms []string `json:"perms,omitempty"`
	Roles []string `json:"roles,omitempty"`
}

// RefreshUserRequest is refresh_user's params (host → engine): the
// engine forgets the cached user of ID and moves its permission version,
// so the next request loads it and its live pages load it again at their
// next call (auth.Refresh).
type RefreshUserRequest struct {
	ID string `json:"id"`
}

// LoginWaitRequest is login_wait's params (host → engine): before
// checking a password, how long attempts for Login (and the account
// User, when the host found one) from the visitor whose call Call names
// must wait. Call is the visitor's "call" of the request, event or mount
// being served, valid while it runs.
type LoginWaitRequest struct {
	Call  string `json:"call"`
	Login string `json:"login"`
	User  string `json:"user,omitempty"`
}

// LoginWaitResult is login_wait's result: RetryAfter seconds to wait
// (0: go ahead) and, when waiting, the throttle's message ("too many
// failed logins; try again in 15 minutes").
type LoginWaitResult struct {
	RetryAfter int    `json:"retry_after"`
	Message    string `json:"message,omitempty"`
}

// checkIdentity checks the manifest's identity and its routes' and
// endpoints' gates.
func (m *Manifest) checkIdentity() error {
	if err := m.Identity.check(); err != nil {
		return err
	}
	for i, r := range m.Routes {
		if err := r.Auth.check(fmt.Sprintf("routes[%d]", i)); err != nil {
			return err
		}
	}
	for i, ep := range m.Endpoints {
		if ep != nil {
			if err := ep.Auth.check(fmt.Sprintf("endpoints[%d]", i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Gated reports whether a route or an endpoint of m has a gate.
func (m *Manifest) Gated() (string, bool) {
	for _, r := range m.Routes {
		if r.Auth != nil {
			return "route " + r.Path, true
		}
	}
	for _, ep := range m.Endpoints {
		if ep != nil && ep.Auth != nil {
			return "endpoint " + ep.Method + " " + ep.Path, true
		}
	}
	return "", false
}

// RouteGate is the gate of the route matching path (its "auth"); nil for
// none, or no route.
func (a *App) RouteGate(path string) *Gate {
	r, _, ok := a.matchRoute(path)
	if !ok {
		return nil
	}
	return r.Auth
}
