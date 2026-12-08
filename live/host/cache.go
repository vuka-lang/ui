package host

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// The engine's page cache (vuka-lang/vuka docs/design/host-engine.md,
// "The page cache"): a route, or a GET endpoint, declaring
//
//	"cache": {"ttl": 60, "tags": ["products"]}
//
// lets the engine keep what the host answered — a page's mount, a
// response — and serve later hits from it without calling the host, until
// the ttl passes or a purge names one of its tags. Nothing is cached that
// the manifest doesn't declare. A page is keyed by its route and the state
// its URL bound (its URL-bound fields), and also by the visitor when it is
// personal: its cache says so ("personal"), or its tree — the component's,
// its layouts', the templates they call — reads a personal variable of the
// host's (PersonalVars). The engine's own personal built-ins (csrfToken,
// messages) are read per request and never make a page personal.

// Cache is a route's or a GET endpoint's cache: how long an entry lives,
// in seconds, the tags a purge drops it by, and whether it is kept per
// visitor.
type Cache struct {
	TTL      float64  `json:"ttl"`
	Tags     []string `json:"tags,omitempty"`
	Personal bool     `json:"personal,omitempty"`
}

// MaxCacheTTL is the longest ttl a cache may declare: a day.
const MaxCacheTTL = 24 * 60 * 60

// Duration is the cache's ttl as a duration.
func (c *Cache) Duration() time.Duration {
	return time.Duration(c.TTL * float64(time.Second))
}

func (c *Cache) check(at string) error {
	if math.IsNaN(c.TTL) || c.TTL <= 0 || c.TTL > MaxCacheTTL || c.Duration() < time.Millisecond {
		return fmt.Errorf("%s.ttl: %v, not a number of seconds from 0.001 to %d", at, c.TTL, MaxCacheTTL)
	}
	seen := map[string]bool{}
	for i, t := range c.Tags {
		if t == "" {
			return fmt.Errorf("%s.tags[%d]: empty", at, i)
		}
		if seen[t] {
			return fmt.Errorf("%s.tags: %q twice", at, t)
		}
		seen[t] = true
	}
	return nil
}

// checkCaches checks the routes' and endpoints' caches: a ttl in range,
// tags non-empty and each once, and a cache only on a GET endpoint (a
// request that changes something is never answered from a cache).
func (m *Manifest) checkCaches() error {
	for i, r := range m.Routes {
		if r.Cache == nil {
			continue
		}
		if err := r.Cache.check(fmt.Sprintf("routes[%d] (%s).cache", i, r.Path)); err != nil {
			return err
		}
	}
	for i, e := range m.Endpoints {
		if e.Cache == nil {
			continue
		}
		at := fmt.Sprintf("endpoints[%d] (%s %s).cache", i, e.Method, e.Path)
		if e.Method != "GET" {
			return fmt.Errorf("%s: only a GET endpoint is cached; a %s changes something", at, e.Method)
		}
		if err := e.Cache.check(at); err != nil {
			return err
		}
	}
	return nil
}

// treeUses is what a checked tree reads and calls: the template variables
// its paths read, and the templates its call nodes render.
type treeUses struct {
	vars  map[string]bool
	calls map[string]bool
	links []linkUse // its links to routes by name (routes.go)
	page  bool      // it reads the page's title or crumbs
}

func newUses() *treeUses { return &treeUses{vars: map[string]bool{}, calls: map[string]bool{}} }

func (c *Component) collectUses() *treeUses { c.uses = newUses(); return c.uses }
func (l *Layout) collectUses() *treeUses    { l.uses = newUses(); return l.uses }
func (t *Template) collectUses() *treeUses  { t.uses = newUses(); return t.uses }

// RouteVars is the template variables the route's page reads, sorted: its
// component's tree, its layouts', and the templates any of them calls,
// through the templates those call. A checked manifest's; nil when the
// route's component or a layout isn't declared.
func (m *Manifest) RouteVars(r Route) []string {
	i := slices.IndexFunc(m.Components, func(c *Component) bool { return c != nil && c.Name == r.Component })
	if i < 0 || m.Components[i].uses == nil {
		return nil
	}
	trees := []*treeUses{m.Components[i].uses}
	for _, name := range r.Layouts {
		j := slices.IndexFunc(m.Layouts, func(l *Layout) bool { return l != nil && l.Name == name })
		if j < 0 {
			return nil
		}
		u := m.Layouts[j].uses
		if m.Layouts[j].comp != nil {
			u = m.Layouts[j].comp.uses
		}
		if u == nil {
			return nil
		}
		trees = append(trees, u)
	}
	tpls := map[string]*Template{}
	for _, t := range m.Templates {
		if t != nil {
			tpls[t.Name] = t
		}
	}
	vars, seen := map[string]bool{}, map[string]bool{}
	for len(trees) > 0 {
		u := trees[0]
		trees = trees[1:]
		for v := range u.vars {
			vars[v] = true
		}
		for name := range u.calls {
			if t := tpls[name]; t != nil && !seen[name] && t.uses != nil {
				seen[name] = true
				trees = append(trees, t.uses)
			}
		}
	}
	return sortedKeys(vars)
}

// PersonalVars is the host's personal variables the route's page reads
// (RouteVars), sorted: what keys its cache per visitor. The engine's
// built-ins aren't among them — it reads those per request, with no host
// call — but ctx, the signed-in visitor: a page showing who is signed in
// is that visitor's page.
func (m *Manifest) PersonalVars(r Route) []string {
	var out []string
	for _, name := range m.RouteVars(r) {
		if v := m.vars[name]; v != nil && v.Personal && (!IsBuiltin(name) || name == CtxName) {
			out = append(out, name)
		}
	}
	return out
}

// CachedPerVisitor reports whether the route's cache keeps an entry per
// visitor: it says so, or its page reads a personal variable of the
// host's. False for a route with no cache.
func (m *Manifest) CachedPerVisitor(r Route) bool {
	return r.Cache != nil && (r.Cache.Personal || len(m.PersonalVars(r)) > 0 || m.readsVisitor(r))
}

// readsVisitor reports whether the route's component has reads binding
// the visitor (reads.go): its mount's state is the visitor's.
func (m *Manifest) readsVisitor(r Route) bool {
	i := slices.IndexFunc(m.Components, func(c *Component) bool { return c != nil && c.Name == r.Component })
	return i >= 0 && m.Components[i].ReadsVisitor()
}
