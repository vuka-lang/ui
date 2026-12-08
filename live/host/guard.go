package host

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/vuka-lang/ui/v2"
)

// Guards (vuka-lang/vuka docs/design/host-engine.md, "Clarifications"):
// what a Go app's GuardOf is, for a host's pages. A route names its
// guards ("guards": ["signed_in", "admin"]); before its page mounts —
// the page's request, and every navigation to it — the engine asks the
// host each, in order, with the guard call, and the first that doesn't
// pass answers instead: a redirect moves the visitor (302 over HTTP, a
// live navigation's redirect over the socket), a refusal is the engine's
// error page with the refusal's status. A guard renders nothing and
// changes no state.

// GuardBridge is a bridge whose host answers the guard call: what a
// route naming guards needs (ready's "guards" cap, in a serving engine).
type GuardBridge interface {
	HostBridge
	// Guard asks the host's guard req.Guard whether the page may mount.
	// An error (an err frame) is the page's error response, as a failed
	// mount's is.
	Guard(ctx context.Context, req GuardRequest) (GuardResult, error)
}

// GuardRequest is guard's params: the guard, the route and its
// component, the page's URL, the path parameters the route takes from
// it, and the state its URL binds (the manifest's url fields, converted,
// as mount would get it). There is no instance session: a guard runs
// before an instance exists. Visitor is the browser asking (the "session"
// capability): its session's id and values and its user, for a guard to
// decide by; a guard's result writes no session.
type GuardRequest struct {
	Guard     string            `json:"guard"`
	Component string            `json:"component"`
	Route     string            `json:"route"`
	URL       string            `json:"url"`
	Params    map[string]string `json:"params"`
	State     map[string]any    `json:"state"`
	Visitor   *Visitor          `json:"visitor,omitempty"` // the "session" capability: who asks, read-only
	// Base is the mount prefix of the request the call is made for
	// (routes.go): what a link the host writes carries, as web.Route's
	// does in a Go handler. "" at the root or without a request.
	Base string `json:"base,omitempty"`
}

// GuardResult is guard's result, one of: {"ok": true}, the page may
// mount; {"redirect": url}, the visitor goes there instead; {"error":
// {"code", "message"}}, the page is refused — code not_found answers
// 404, unauthorized 401, bad_request 400, any other 403.
type GuardResult struct {
	OK       bool   `json:"ok,omitempty"`
	Redirect string `json:"redirect,omitempty"`
	Error    *Error `json:"error,omitempty"`

	// Flash are messages for the visitor, whatever the answer: a
	// redirect's land on the page it goes to (messages.go).
	Flash []Flash `json:"flash,omitempty"`
}

// GuardRedirect is a guard's redirect: RedirectLocation, as web.Redirect
// has, is where the visitor goes (ui.RedirectOf).
type GuardRedirect struct {
	Guard string
	URL   string
}

func (r *GuardRedirect) Error() string {
	return fmt.Sprintf("host: guard %s redirects to %s", r.Guard, r.URL)
}

// RedirectLocation is where the visitor goes.
func (r *GuardRedirect) RedirectLocation() string { return r.URL }

// GuardRefusal is a guard's refusal: its code and message, the page's
// error response.
type GuardRefusal struct {
	Guard   string
	Code    string
	Message string
}

func (e *GuardRefusal) Error() string {
	return fmt.Sprintf("host: guard %s refused the page: %s: %s", e.Guard, e.Code, e.Message)
}

// StatusCode is the page's status: not_found 404, unauthorized 401,
// bad_request 400, any other code 403.
func (e *GuardRefusal) StatusCode() int {
	switch e.Code {
	case "not_found":
		return http.StatusNotFound
	case "unauthorized":
		return http.StatusUnauthorized
	case "bad_request":
		return http.StatusBadRequest
	}
	return http.StatusForbidden
}

// PublicMessage is what the visitor reads: the refusal's message, else
// its status's text.
func (e *GuardRefusal) PublicMessage() string {
	if e.Message != "" {
		return e.Message
	}
	return http.StatusText(e.StatusCode())
}

// Guard runs the guards of the route matching rawURL (GuardRoute). A URL
// no route matches is a *NoRouteError.
func (a *App) Guard(ctx context.Context, rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return err
	}
	r, _, ok := a.matchRoute(u.Path)
	if !ok {
		return &NoRouteError{Path: u.Path}
	}
	return a.GuardRoute(ctx, r.Path, rawURL)
}

// GuardRoute runs the guards of the route whose path is routePath for a
// page at rawURL, in order: nil when every one passes (or the route has
// none), else the first's answer — a *GuardRedirect, a *GuardRefusal, or
// the error the bridge returned. A URL whose parameters don't convert
// to the fields they bind is the *URLError a mount would have, before
// any guard is asked; a redirect to a URL a browser mustn't be sent to
// by script (ui.LoadableURL: javascript:, data:, …) is an error.
func (a *App) GuardRoute(ctx context.Context, routePath, rawURL string) error {
	r := a.route(routePath)
	if r == nil {
		return fmt.Errorf("host: no route %s", routePath)
	}
	if len(r.Guards) == 0 {
		return nil
	}
	gb, ok := a.Bridge.(GuardBridge)
	if !ok {
		return fmt.Errorf("host: route %s names guards, and its host takes no guard call", r.Path)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return err
	}
	params, ok := r.pat.match(u.Path)
	if !ok {
		return &NoRouteError{Path: u.Path}
	}
	c := a.comps[r.Component]
	h := New(c, a.Bridge)
	pctx := ui.WithPageURL(ctx, u, func(name string) string { return params[name] })
	h.FillURL(pctx, u.Query())
	if h.rr().urlErr != nil {
		return h.rr().urlErr
	}
	st := h.state
	if st == nil {
		st = map[string]any{}
	}
	for _, g := range r.Guards {
		res, err := gb.Guard(ctx, GuardRequest{Guard: g, Component: c.Name, Route: r.Path, URL: u.RequestURI(), Params: params, State: st, Base: base(ctx)})
		if err != nil {
			return err
		}
		if err := AddFlash(ctx, res.Flash); err != nil {
			return fmt.Errorf("host: guard %s: %w", g, err)
		}
		switch {
		case res.OK && res.Redirect == "" && res.Error == nil:
			continue
		case !res.OK && res.Redirect != "" && res.Error == nil:
			if !ui.LoadableURL(res.Redirect) {
				return fmt.Errorf("host: guard %s redirects to %q, a URL the browser doesn't load", g, res.Redirect)
			}
			return &GuardRedirect{Guard: g, URL: res.Redirect}
		case !res.OK && res.Redirect == "" && res.Error != nil:
			return &GuardRefusal{Guard: g, Code: res.Error.Code, Message: res.Error.Message}
		}
		return fmt.Errorf("host: guard %s answered %+v: a guard's result is {\"ok\": true}, {\"redirect\": url} or {\"error\": {…}}, one of them", g, res)
	}
	return nil
}
