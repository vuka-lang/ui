package live_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// Layouts and guards of host pages: a route's layout chain renders around
// its page as nested trees of the page's instance, reading its state; a
// route's guards run before it mounts.

func layoutApp(t *testing.T) (*host.App, *hosttest.Guarded) {
	t.Helper()
	g := hosttest.NewGuarded(hosttest.LayoutBehaviors(), hosttest.LayoutGuards())
	app, err := host.NewApp(hosttest.LayoutApp(), g)
	if err != nil {
		t.Fatal(err)
	}
	return app, g
}

func guardMethods(g *hosttest.Guarded) string {
	var ms []string
	for _, c := range g.Calls() {
		m := c.Method
		if m == "guard" {
			m += " " + c.Event
		}
		ms = append(ms, m)
	}
	return strings.Join(ms, ",")
}

const dashPage = `<div data-vk-id="c1" class="site"><header><h1>Dashboard</h1></header><main>` +
	`<section class="panel"><p class="dash">%N%<button class="inc" data-vk-on-click="c1:Inc">+</button></p></section>` +
	`</main>%FOOT%</div>`

// The page renders in its chain, outermost first; an event renders the
// whole chain again against the new state — the footer the site layout
// reads the count for appears — and the patch carries what changed, never
// the layouts' statics again.
func TestHostLayoutRender(t *testing.T) {
	app, g := layoutApp(t)
	c := hostClient(t, app, "/")
	if got, want := c.HTML(), strings.NewReplacer("%N%", "0", "%FOOT%", "").Replace(dashPage); got != want {
		t.Fatalf("first render\ngot  %s\nwant %s", got, want)
	}
	if got := guardMethods(g); got != "mount" {
		t.Fatalf("calls %s", got)
	}
	m, err := c.Event(ui.Event{Target: "c1:Inc", Type: "click"})
	if err != nil || m.Type == live.Error || m.Error != "" {
		t.Fatalf("Inc: %+v %v", m, err)
	}
	if got, want := c.HTML(), strings.NewReplacer("%N%", "1", "%FOOT%", "<footer>count 1</footer>").Replace(dashPage); got != want {
		t.Fatalf("after Inc\ngot  %s\nwant %s", got, want)
	}
	patch := js(m)
	for _, static := range []string{"site", "panel", "<header", "<main", "Dashboard", "dash"} {
		if strings.Contains(patch, static) {
			t.Fatalf("the patch sends %q again: %s", static, patch)
		}
	}
	if _, err := c.Event(ui.Event{Target: "c1:Inc", Type: "click"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.HTML(), "<footer>count 2</footer>") {
		t.Fatalf("got %s", c.HTML())
	}
	if h := c.S.HTML(); h != c.HTML() {
		t.Fatalf("the client holds\n%s\nthe session renders\n%s", c.HTML(), h)
	}

	// the same component at a route with no chain renders alone
	bare := hostClient(t, app, "/bare")
	if got := bare.HTML(); got != `<p data-vk-id="c1" class="dash">0<button class="inc" data-vk-on-click="c1:Inc">+</button></p>` {
		t.Fatalf("bare: %s", got)
	}
	if ls := app.LayoutsOf("/"); len(ls) != 2 || ls[0].Name != "site" || !reflect.DeepEqual(ls[0].Reads(), []string{"count", "title"}) || len(ls[1].Reads()) != 0 {
		t.Fatalf("layouts of /: %+v", ls)
	}
}

// Navigating between pages of one chain mounts the next page in it; to a
// page of another chain, in that one.
func TestHostLayoutNavigate(t *testing.T) {
	app, g := layoutApp(t)
	c := hostClient(t, app, "/login")
	if got := c.HTML(); got != `<div data-vk-id="c1" class="site"><header><h1>Sign in</h1></header><main><p class="login">sign in</p></main></div>` {
		t.Fatalf("login: %s", got)
	}
	g.Reset()
	if _, err := c.Navigate("/"); err != nil {
		t.Fatal(err)
	}
	if got := guardMethods(g); got != "unmount,mount" {
		t.Fatalf("calls %s", got)
	}
	if got := c.HTML(); !strings.Contains(got, `<h1>Dashboard</h1></header><main><section class="panel"><p class="dash">0`) {
		t.Fatalf("dash: %s", got)
	}
}

// Guards run in order before the page mounts, each given the route, its
// component, the URL, its path parameters and the state the URL binds;
// the first that doesn't pass answers instead, and nothing mounts.
func TestHostGuards(t *testing.T) {
	app, g := layoutApp(t)
	ctx := context.Background()

	c := hostClient(t, app, "/accounts/7?user=ann")
	if got := guardMethods(g); got != "guard signed_in,guard owner,mount" {
		t.Fatalf("calls %s", got)
	}
	gc := g.CallsOf("guard")[1]
	if gc.Component != "Account" || gc.URL != "/accounts/7?user=ann" || js(gc.State) != `{"id":7}` || !reflect.DeepEqual(gc.Params, map[string]string{"id": "7"}) {
		t.Fatalf("guard: %+v", gc)
	}
	if got := c.HTML(); !strings.Contains(got, `<h1>Account</h1></header><main><p class="account">account 7</p></main>`) {
		t.Fatalf("account: %s", got)
	}

	for _, tc := range []struct {
		url, calls string
		check      func(error) bool
	}{
		{"/accounts/7", "guard signed_in", func(err error) bool {
			to, ok := ui.RedirectOf(err)
			return ok && to == "/login?next=%2Faccounts%2F7"
		}},
		{"/accounts/8?user=ann", "guard signed_in,guard owner", func(err error) bool {
			var r *host.GuardRefusal
			return errors.As(err, &r) && r.StatusCode() == http.StatusForbidden && r.PublicMessage() == "not your account" && r.Guard == "owner"
		}},
		{"/accounts/404?user=ann", "guard signed_in,guard owner", func(err error) bool {
			var r *host.GuardRefusal
			return errors.As(err, &r) && r.StatusCode() == http.StatusNotFound
		}},
		{"/admin", "guard admin", func(err error) bool {
			var r *host.GuardRefusal
			return errors.As(err, &r) && r.StatusCode() == http.StatusForbidden && r.PublicMessage() == "Forbidden"
		}},
		// a path parameter that doesn't convert is the mount's 404, no
		// guard asked
		{"/accounts/x?user=ann", "", func(err error) bool {
			var u *host.URLError
			return errors.As(err, &u) && u.StatusCode() == http.StatusNotFound
		}},
	} {
		g.Reset()
		_, err := app.NewSession(ctx, tc.url)
		if err == nil || !tc.check(err) {
			t.Errorf("%s: got %v", tc.url, err)
		}
		if got := guardMethods(g); got != tc.calls {
			t.Errorf("%s: calls %s, want %s", tc.url, got, tc.calls)
		}
	}

	// a guard's err frame is the page's error; a result that is none of
	// ok, redirect and error, or a redirect a browser mustn't follow, an
	// error of the engine's
	gs := hosttest.LayoutGuards()
	g.Guards["admin"] = func(host.GuardRequest) (host.GuardResult, error) {
		return host.GuardResult{}, &host.Error{Code: "boom", Message: "the guard raised"}
	}
	if _, err := app.NewSession(ctx, "/admin"); err == nil || err.Error() != "host: boom: the guard raised" {
		t.Errorf("err frame: %v", err)
	}
	for _, res := range []host.GuardResult{{}, {OK: true, Redirect: "/x"}, {Redirect: "javascript:alert(1)"}} {
		g.Guards["admin"] = func(host.GuardRequest) (host.GuardResult, error) { return res, nil }
		_, err := app.NewSession(ctx, "/admin")
		if err == nil || !strings.Contains(err.Error(), "guard admin") {
			t.Errorf("%+v: %v", res, err)
		}
		if _, ok := ui.RedirectOf(err); ok {
			t.Errorf("%+v redirects", res)
		}
	}
	g.Guards = gs
	if _, err := app.NewSession(ctx, "/admin?user=admin"); err != nil {
		t.Fatal(err)
	}
}

// A live navigation to a guarded page runs its guards: a redirect moves
// the page where the guard sends it, a refusal leaves the URL to the
// browser, which loads it and gets the refusal; a pass mounts the page.
func TestHostGuardsNavigate(t *testing.T) {
	app, g := layoutApp(t)
	c := hostClient(t, app, "/login")
	g.Reset()
	m, err := c.Navigate("/accounts/7")
	if err != nil || m.Type != live.Redirect || m.URL != "/login?next=%2Faccounts%2F7" {
		t.Fatalf("redirect: %+v %v", m, err)
	}
	m, err = c.Navigate("/admin")
	if err != nil || m.Type != live.Redirect || m.URL != "/admin" {
		t.Fatalf("refusal: %+v %v", m, err)
	}
	if got := guardMethods(g); got != "guard signed_in,guard admin" {
		t.Fatalf("calls %s", got)
	}
	g.Reset()
	if _, err := c.Navigate("/admin?user=admin"); err != nil {
		t.Fatal(err)
	}
	if got := guardMethods(g); got != "guard admin,unmount,mount" {
		t.Fatalf("calls %s", got)
	}
	if got := c.HTML(); !strings.Contains(got, `<h1>Admin</h1></header><main><section class="panel"><p class="admin">admin</p></section></main>`) {
		t.Fatalf("admin: %s", got)
	}
}

// A route naming guards needs a bridge that takes the guard call.
func TestHostGuardsNeedGuardBridge(t *testing.T) {
	app, err := host.NewApp(hosttest.LayoutApp(), hosttest.NewFake(hosttest.LayoutBehaviors()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.NewSession(context.Background(), "/admin"); err == nil || !strings.Contains(err.Error(), "takes no guard call") {
		t.Fatalf("got %v", err)
	}
	if _, err := app.NewSession(context.Background(), "/"); err != nil {
		t.Fatal(err)
	}
}
