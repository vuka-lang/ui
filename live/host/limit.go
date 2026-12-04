package host

import (
	"fmt"
	"time"
)

// Rate limits (vuka-lang/web#229, vuka-lang/vuka docs/design/host-engine.md,
// "Rate limits"): a route, an endpoint, an API prefix or a raw prefix may
// declare a "limit" — how many requests of one client the engine admits in
// a window — and the engine refuses the rest with 429 and Retry-After
// before the host hears of them, as it checks a gate. The counters live on
// the engine's store, so on a shared store (redis, db) every engine of the
// app counts together; declaring is the manifest's side, enforcing the
// engine's (vuka-lang/web internal/hostengine).

// Limit is a route's, an endpoint's or a prefix's "limit": at most Rate
// plus Burst requests of one client in each fixed window of Per. Each
// window admits that many and refuses the rest, so a client pacing at
// Rate per Per is never refused, and Burst is the slack a single window
// tolerates above it.
type Limit struct {
	// Rate is the requests a window admits, at least 1.
	Rate int `json:"rate"`
	// Per is the window, a Go duration from 1s to 1h; "1m" when absent.
	Per string `json:"per,omitempty"`
	// Burst is extra requests a window admits beyond Rate; 0 when absent.
	Burst int `json:"burst,omitempty"`
	// Key is who a counter counts: "" or "user" for the signed-in user,
	// the client address when nobody is; "ip" for the client address
	// always (ClientIP: X-Forwarded-For from a trusted proxy only).
	Key string `json:"key,omitempty"`
	// Events, on a route's limit, counts the page's live events against
	// the same counter as its renders.
	Events bool `json:"events,omitempty"`
}

// DefaultLimitWindow is a limit's window when "per" is absent.
const DefaultLimitWindow = time.Minute

// Window is the limit's window: Per parsed, DefaultLimitWindow when
// absent.
func (l *Limit) Window() time.Duration {
	if l.Per == "" {
		return DefaultLimitWindow
	}
	d, err := time.ParseDuration(l.Per)
	if err != nil {
		return DefaultLimitWindow
	}
	return d
}

// Cap is the requests one window admits: Rate + Burst.
func (l *Limit) Cap() int { return l.Rate + l.Burst }

// ByIP reports whether the limit counts by client address alone.
func (l *Limit) ByIP() bool { return l.Key == "ip" }

// check is a limit's validity; route lets it declare events.
func (l *Limit) check(at string, route bool) error {
	if l == nil {
		return nil
	}
	at += ".limit"
	if l.Rate < 1 {
		return fmt.Errorf("%s.rate: %d; a limit admits at least 1 request per window", at, l.Rate)
	}
	if l.Burst < 0 {
		return fmt.Errorf("%s.burst: %d; extra requests a window admits, 0 or more", at, l.Burst)
	}
	if l.Per != "" {
		d, err := time.ParseDuration(l.Per)
		if err != nil {
			return fmt.Errorf("%s.per: %q isn't a duration (\"30s\", \"1m\", \"1h\")", at, l.Per)
		}
		if d < time.Second || d > time.Hour {
			return fmt.Errorf("%s.per: %s; a window is 1s to 1h", at, l.Per)
		}
	}
	switch l.Key {
	case "", "user", "ip":
	default:
		return fmt.Errorf("%s.key: %q; a counter counts the signed-in user (\"user\", the default — the client address when nobody is) or the client address alone (\"ip\")", at, l.Key)
	}
	if l.Events && !route {
		return fmt.Errorf("%s.events: only a route's limit counts live events", at)
	}
	return nil
}

// checkLimits checks every "limit" the manifest declares.
func (m *Manifest) checkLimits() error {
	for i, r := range m.Routes {
		if err := r.Limit.check(fmt.Sprintf("routes[%d] (%s)", i, r.Path), true); err != nil {
			return err
		}
	}
	for i, e := range m.Endpoints {
		if e == nil {
			continue // checkEndpoints reports it
		}
		if err := e.Limit.check(fmt.Sprintf("endpoints[%d] (%s %s)", i, e.Method, e.Path), false); err != nil {
			return err
		}
	}
	for i, a := range m.API {
		if a == nil {
			continue // checkAPI reports it
		}
		if err := a.Limit.check(fmt.Sprintf("api[%d] (%s)", i, a.Prefix), false); err != nil {
			return err
		}
	}
	for i, r := range m.Raw {
		if r == nil {
			continue // checkRaw reports it
		}
		if err := r.Limit.check(fmt.Sprintf("raw[%d] (%s)", i, r.Prefix), false); err != nil {
			return err
		}
	}
	return nil
}

// RouteLimit is the limit of the route matching path (its "limit") with
// the route's pattern, whose counters are the same for every URL of the
// route; "" and nil for none, or no route.
func (a *App) RouteLimit(path string) (string, *Limit) {
	r, _, ok := a.matchRoute(path)
	if !ok || r.Limit == nil {
		return "", nil
	}
	return r.Path, r.Limit
}
