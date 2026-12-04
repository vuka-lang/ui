package host

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

// APIs (vuka-lang/web#188, vuka-lang/vuka docs/design/host-engine.md,
// "APIs: tokens and CORS"): the manifest's "api" declares path prefixes
// whose endpoints other clients call — a mobile app, a partner's server, a
// script on another origin — as a Go app declares them with web.TokenOnly
// and web.CORS. The engine applies both before routing: it answers CORS
// preflights itself, says which origins may read the answers, and under a
// token-only prefix takes the request's cookies off, drops its answer's
// Set-Cookie, lifts the cross-origin check (no cookie rides along to abuse)
// and gives the host the Authorization header. Under the "identity"
// capability a bearer token — one the engine issued (issue_token), or a JWT
// the app's [jwt] table verifies — signs the request in, as a Go app's auth
// module reads Authorization: Bearer.

// API is one of the manifest's "api": the routes under Prefix ("/api/"
// covers /api and every path under it).
type API struct {
	Prefix string `json:"prefix"`
	// TokenOnly makes the prefix a token API (web.TokenOnly): a request
	// there signs in with its Authorization header alone. Pages need the
	// visitor's cookie, so no route may lie under a token-only prefix.
	TokenOnly bool `json:"token_only,omitempty"`
	// CORS lets other origins call the routes under the prefix
	// (web.CORS); nil: same-origin only.
	CORS *CORS `json:"cors,omitempty"`
	// Limit is the prefix's rate limit (limit.go): one budget shared by
	// the endpoints and raw requests under it, unless one declares its
	// own. Nil: the app's, if it has one.
	Limit *Limit `json:"limit,omitempty"`
}

// CORS is an API's "cors": web.CORSConfig, with its defaults.
type CORS struct {
	// Origins are the origins allowed, exactly as a browser sends them
	// ("https://shop.example"); ["*"] alone allows every one.
	Origins []string `json:"origins"`
	// Methods a request may use: GET, HEAD and POST when absent.
	Methods []string `json:"methods,omitempty"`
	// Headers a request may carry besides the CORS-safelisted ones:
	// Content-Type when absent, and Authorization too under a token-only
	// prefix; "*" allows every one.
	Headers []string `json:"headers,omitempty"`
	// ExposeHeaders are the response headers a script may read besides
	// the safelisted ones.
	ExposeHeaders []string `json:"expose_headers,omitempty"`
	// Credentials lets the origins send cookies (never with "*", never
	// under a token-only prefix).
	Credentials bool `json:"credentials,omitempty"`
	// MaxAge is how long a browser may keep a preflight's answer, a Go
	// duration: "5m" when absent, a negative one for never.
	MaxAge string `json:"max_age,omitempty"`
}

// MaxAgeDuration is MaxAge parsed: 0 when absent (web.CORSConfig's 5
// minutes).
func (c *CORS) MaxAgeDuration() (time.Duration, error) {
	if c == nil || c.MaxAge == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(c.MaxAge)
	if err != nil {
		return 0, fmt.Errorf("max_age: %q isn't a duration (\"5m\", \"-1s\" for never)", c.MaxAge)
	}
	if d == 0 {
		return 0, fmt.Errorf("max_age: \"0s\": leave it out for 5 minutes, or give a negative duration for never")
	}
	return d, nil
}

// apiBase is prefix cleaned, without its trailing slash ("" for "/").
func apiBase(prefix string) (string, bool) {
	if !strings.HasPrefix(prefix, "/") || strings.HasPrefix(prefix, "//") || strings.ContainsAny(prefix, "?#{}") {
		return "", false
	}
	return strings.TrimSuffix(path.Clean(prefix), "/"), true
}

// Covers reports whether the request path p lies under the API's prefix.
func (a *API) Covers(p string) bool {
	base, ok := apiBase(a.Prefix)
	if !ok {
		return false
	}
	p = path.Clean(p)
	return base == "" || p == base || strings.HasPrefix(p, base+"/")
}

// TokenOnlyPath reports whether p lies under one of m's token-only
// prefixes.
func (m *Manifest) TokenOnlyPath(p string) bool {
	return slices.ContainsFunc(m.API, func(a *API) bool { return a != nil && a.TokenOnly && a.Covers(p) })
}

// checkAPI checks the manifest's "api": each a path prefix, declared
// once, saying something (token_only or cors); its cors's origins listed
// and its max_age a duration; no page route under a token-only prefix.
// What web.CORS refuses (an origin with a path, credentials with "*" or
// under token_only) the engine reports when it builds the app.
func (m *Manifest) checkAPI() error {
	seen := map[string]bool{}
	for i, a := range m.API {
		at := fmt.Sprintf("api[%d]", i)
		if a == nil {
			return fmt.Errorf("%s: null", at)
		}
		base, ok := apiBase(a.Prefix)
		if !ok {
			return fmt.Errorf("%s: prefix %q isn't a path prefix (\"/api/\")", at, a.Prefix)
		}
		at += " (" + a.Prefix + ")"
		if seen[base] {
			return fmt.Errorf("%s: a second api for the prefix", at)
		}
		seen[base] = true
		if !a.TokenOnly && a.CORS == nil && a.Limit == nil {
			return fmt.Errorf("%s: neither token_only, cors nor limit: an api says one of them", at)
		}
		if c := a.CORS; c != nil {
			if len(c.Origins) == 0 {
				return fmt.Errorf("%s.cors: no origins: list the origins allowed, or [\"*\"]", at)
			}
			if _, err := c.MaxAgeDuration(); err != nil {
				return fmt.Errorf("%s.cors.%v", at, err)
			}
		}
		if !a.TokenOnly {
			continue
		}
		for _, r := range m.Routes {
			if a.Covers(literalPrefix(r.Path)) {
				return fmt.Errorf("%s: the page route %s lies under a token-only prefix, whose requests carry no cookie: a page needs the visitor's", at, r.Path)
			}
		}
		if m.Identity != nil && a.Covers(m.Identity.LoginPath()) {
			return fmt.Errorf("%s: identity.login %s lies under a token-only prefix: the login page needs the visitor's cookie", at, m.Identity.LoginPath())
		}
	}
	return nil
}

// literalPrefix is a route's path up to its first parameter.
func literalPrefix(p string) string {
	if i := strings.Index(p, "{"); i >= 0 {
		return p[:i]
	}
	return p
}
