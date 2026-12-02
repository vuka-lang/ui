package host

import (
	"context"
	"fmt"
	"net/url"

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

	comps  map[string]*Component
	routes []appRoute
}

type appRoute struct {
	Route
	pat pattern
}

// NewApp is the app of m, a checked manifest (DecodeManifest's), bridged
// by b.
func NewApp(m *Manifest, b HostBridge) (*App, error) {
	if m == nil || b == nil {
		return nil, fmt.Errorf("host: NewApp takes a manifest and a bridge")
	}
	a := &App{Manifest: m, Bridge: b, comps: map[string]*Component{}}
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
		a.routes = append(a.routes, appRoute{Route: r, pat: pat})
	}
	return a, nil
}

// Component is the component of that name; nil when there is none.
func (a *App) Component(name string) *Component { return a.comps[name] }

// Match is the component the route matching path renders, with the
// route's path parameters; false when no route matches.
func (a *App) Match(path string) (*Component, map[string]string, bool) {
	for _, r := range a.routes {
		if params, ok := r.pat.match(path); ok {
			return a.comps[r.Component], params, true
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
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, err
	}
	c, params, ok := a.Match(u.Path)
	if !ok {
		return nil, nil, &NoRouteError{Path: u.Path}
	}
	ctx = ui.WithPageURL(ctx, u, func(name string) string { return params[name] })
	tag := &ui.ComponentNode{Site: "host:" + a.Manifest.Name + "." + c.Name, Props: New(c, a.Bridge), Routed: true}
	return ctx, func(context.Context) ui.Node { return tag }, nil
}

// NewSession is a live session of the page at rawURL, not rendered yet:
// its first Render (or a client joining) mounts the component, the
// error of a failed mount being the page's.
func (a *App) NewSession(ctx context.Context, rawURL string) (*live.Session, error) {
	ctx, render, err := a.Page(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	return live.NewSession(ctx, render), nil
}
