package host

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
)

// App is a manifest's routes and components with the bridge to their
// host: what a serving engine registers, and what tests build sessions
// from the way package live's tests do (live.NewSession, driven by
// livetest).
type App struct {
	Manifest *Manifest
	Bridge   HostBridge
	// Publish broadcasts msg on topic to the app's sessions: what carries
	// presence diffs (presence.go). A serving engine sets it to its
	// broadcast; nil publishes nothing, the lists still kept.
	Publish func(ctx context.Context, topic string, msg any) error

	comps    map[string]*Component
	routes   []appRoute
	uploads  *Uploads
	presence *Presence

	navs       sync.Map     // a URL with no query: its parsed form, shared by the pages at it
	navsN      atomic.Int32 // how many it holds
	sharedOnce sync.Once
	sharedApp  *hostApp
	nodes      sync.Map // a route: the tag its pages' first renders share
	renders    sync.Map // a shared tag: the render function of its page
}

// pageNav is what serving a URL with no query gives: the same for every page
// at it, so the pages share one.
type pageNav struct {
	u      *url.URL
	route  *appRoute
	params map[string]string
	param  func(name string) string
}

// maxNavs is how many URLs an app shares the parse of.
const maxNavs = 1024

type appRoute struct {
	Route
	pat     pattern
	layouts []*Layout // Route.Layouts, outermost first
	live    []*Layout // the live layouts at the head of them: the engine nests them around the page (NestLive)
}

// NewApp is the app of m, a checked manifest (DecodeManifest's), bridged
// by b.
func NewApp(m *Manifest, b HostBridge) (*App, error) {
	if m == nil || b == nil {
		return nil, fmt.Errorf("host: NewApp takes a manifest and a bridge")
	}
	a := &App{Manifest: m, Bridge: b, comps: map[string]*Component{}, uploads: NewUploads(nil)}
	a.presence = &Presence{app: a}
	for _, c := range m.Components {
		if c.events == nil {
			return nil, fmt.Errorf("host: NewApp: the manifest isn't checked: decode it with DecodeManifest, or call its Check")
		}
		a.comps[c.Name] = c
	}
	for _, r := range m.Routes {
		pat, err := parsePattern(r.Path)
		if err != nil {
			return nil, err
		}
		ls, err := m.layoutsOf(r)
		if err != nil {
			return nil, err
		}
		live := 0
		for live < len(ls) && ls[live].comp != nil {
			live++
		}
		for _, l := range ls[live:] {
			if l.comp != nil {
				return nil, fmt.Errorf("host: NewApp: route %s: live layout %s is inside a stateless one: a live layout wraps the stateless ones, as the engine nests it around the page", r.Path, l.Name)
			}
		}
		a.routes = append(a.routes, appRoute{Route: r, pat: pat, layouts: ls[live:], live: ls[:live]})
	}
	return a, nil
}

// Uploads is the app's upload fields' files (upload.go): what a serving
// engine's upload route stores them through and read_upload reads.
func (a *App) Uploads() *Uploads { return a.uploads }

// Presence is the app's memberships: what its instances track.
func (a *App) Presence() *Presence { return a.presence }

// shared is what the app's tags share.
func (a *App) shared() *hostApp {
	a.sharedOnce.Do(func() { a.sharedApp = &hostApp{bridge: a.Bridge, pres: a.presence, ups: a.uploads} })
	return a.sharedApp
}

// tag is a tag of c in the route's layouts, with the app's presence and
// uploads.
func (a *App) tag(c *Component, ls []*Layout) *HostComponent {
	h := New(c, a.Bridge).InLayouts(ls...)
	h.hostApp = a.shared()
	return h
}

// Component is the component of that name; nil when there is none.
func (a *App) Component(name string) *Component { return a.comps[name] }

// Match is the component the route matching path renders, with the
// route's path parameters; false when no route matches.
func (a *App) Match(path string) (*Component, map[string]string, bool) {
	r, params, ok := a.matchRoute(path)
	if !ok {
		return nil, nil, false
	}
	return a.comps[r.Component], params, true
}

// matchRoute is the route matching path, with its path parameters.
func (a *App) matchRoute(path string) (*appRoute, map[string]string, bool) {
	for i := range a.routes {
		if params, ok := a.routes[i].pat.match(path); ok {
			return &a.routes[i], params, true
		}
	}
	return nil, nil, false
}

// NoRouteError is a URL no route of the app matches.
type NoRouteError struct{ Path string }

func (e *NoRouteError) Error() string       { return "host: no route matches " + e.Path }
func (e *NoRouteError) StatusCode() int     { return 404 }
func (*NoRouteError) PublicMessage() string { return "not found" }

// Page is what serving rawURL takes: ctx carrying the page's URL and its
// route's path parameters (ui.WithPageURL), and the page's render
// function, a routed tag of the route's component.
func (a *App) Page(ctx context.Context, rawURL string) (context.Context, func(context.Context) ui.Node, error) {
	ctx, tag, _, nest, err := a.page(ctx, rawURL, true)
	if err != nil {
		return nil, nil, err
	}
	if v, ok := a.renders.Load(tag); ok {
		return ctx, v.(func(context.Context) ui.Node), nil // the tag is a route's shared one: so is its render
	}
	render := func(context.Context) ui.Node { return NestLive(nest, a.Bridge, nil, tag) }
	if v, ok := a.nodes.Load(a.routeOf(tag)); ok && v == tag {
		v, _ := a.renders.LoadOrStore(tag, render)
		render = v.(func(context.Context) ui.Node)
	}
	return ctx, render, nil
}

// routeOf is the route a shared tag is of, nil for another.
func (a *App) routeOf(tag *ui.ComponentNode) *appRoute {
	var found *appRoute
	a.nodes.Range(func(k, v any) bool {
		if v == tag {
			found = k.(*appRoute)
			return false
		}
		return true
	})
	return found
}

func (a *App) page(ctx context.Context, rawURL string, shared bool) (context.Context, *ui.ComponentNode, map[string]string, []*Layout, error) {
	nav, err := a.nav(rawURL)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	c := a.comps[nav.route.Component]
	ctx = ui.WithPageURL(ctx, nav.u, nav.param)
	var tag *ui.ComponentNode
	if shared {
		// the first render of a page: every session at this route holds the
		// same tag, which nothing writes (a navigation makes a new one, so
		// that its props are not the page's)
		if v, ok := a.nodes.Load(nav.route); ok {
			tag = v.(*ui.ComponentNode)
		} else {
			tag = &ui.ComponentNode{Site: "host:" + a.Manifest.Name + "." + c.Name, Props: a.tag(c, nav.route.layouts), Routed: true}
			v, _ := a.nodes.LoadOrStore(nav.route, tag)
			tag = v.(*ui.ComponentNode)
		}
	} else {
		tag = &ui.ComponentNode{Site: "host:" + a.Manifest.Name + "." + c.Name, Props: a.tag(c, nav.route.layouts), Routed: true}
	}
	return ctx, tag, nav.params, nav.route.live, nil
}

// nav is rawURL parsed and matched. A URL with no query or fragment is the
// same for every page at it, and its parse is kept (up to maxNavs of them):
// nothing writes it.
func (a *App) nav(rawURL string) (*pageNav, error) {
	shareable := !strings.ContainsAny(rawURL, "?#")
	if shareable {
		if v, ok := a.navs.Load(rawURL); ok {
			return v.(*pageNav), nil
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	r, params, ok := a.matchRoute(u.Path)
	if !ok {
		return nil, &NoRouteError{Path: u.Path}
	}
	n := &pageNav{u: u, route: r, params: params, param: func(name string) string { return params[name] }}
	if shareable && a.navsN.Load() < maxNavs {
		if _, loaded := a.navs.LoadOrStore(rawURL, n); !loaded {
			a.navsN.Add(1)
		}
	}
	return n, nil
}

// Route is the live route of rawURL, what a session navigating to it
// renders (live.Router), once the route's guards pass (Guard: a
// redirect is the route's Redirect, a refusal the browser's to load): the page Page gives, and, when the app's bridge
// takes update (UpdateBridge), a URLPatch for its tag, so that a patch to
// another URL of the route an instance is on keeps the instance and
// updates it; without, every navigation mounts afresh. A URL no route
// matches, or that doesn't parse, is the browser's to load.
func (a *App) Route(ctx context.Context, rawURL string) live.Route {
	if err := a.Guard(ctx, rawURL); err != nil {
		// a guard's redirect moves the page; a refusal, or a guard
		// failing, is the URL's own answer, which the browser loads
		if to, ok := ui.RedirectOf(err); ok {
			return live.Route{Redirect: to}
		}
		return live.Route{Redirect: rawURL}
	}
	ctx, tag, params, nest, err := a.page(ctx, rawURL, false)
	if err != nil {
		return live.Route{Redirect: rawURL}
	}
	rt := live.Route{Ctx: ctx, Render: func(context.Context) ui.Node { return NestLive(nest, a.Bridge, nil, tag) }, URL: rawURL}
	if _, ok := a.Bridge.(UpdateBridge); ok {
		rt.Updates = map[ui.Stateful]any{tag.Props: URLPatch{URL: rawURL, Params: params}}
	}
	return rt
}

// NewSession is a live session of the page at rawURL, not rendered yet:
// its first Render (or a client joining) mounts the component, the
// error of a failed mount being the page's. The route's guards run
// first (Guard): a redirect or a refusal is NewSession's error. It navigates by the app's
// routes (Route).
func (a *App) NewSession(ctx context.Context, rawURL string) (*live.Session, error) {
	if err := a.Guard(ctx, rawURL); err != nil {
		return nil, err
	}
	pctx, render, err := a.Page(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	s := live.NewSession(pctx, render)
	s.SetRouter(func(u string) live.Route { return a.Route(ctx, u) })
	return s, nil
}
