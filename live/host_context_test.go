package live_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// Template variables of host pages: a tree reads them by a bare path, the
// render's variable source (package web's store, here a fake) runs their
// processors when a render first reads them, and a result's "refresh"
// runs them again for the render after the call.

// procs is a fake of web's store: each variable's processor runs on its
// first read and keeps its value until refreshed, as web's store keeps it
// while its inputs hold.
type procs struct {
	mu    sync.Mutex
	fns   map[string]func() any
	runs  map[string]int
	cache map[string]any
}

func newProcs(fns map[string]func() any) *procs {
	return &procs{fns: fns, runs: map[string]int{}, cache: map[string]any{}}
}

func (p *procs) VarVersion(context.Context, string) uint64 { return 0 }

func (p *procs) VarValue(_ context.Context, name string) (any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if v, ok := p.cache[name]; ok {
		return v, nil
	}
	fn := p.fns[name]
	if fn == nil {
		return nil, fmt.Errorf("no variable %q", name)
	}
	p.runs[name]++
	v := fn()
	p.cache[name] = v
	return v, nil
}

func (p *procs) RefreshVars(_ context.Context, names ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, n := range names {
		delete(p.cache, n)
	}
}

func (p *procs) count(name string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.runs[name]
}

// refreshing is a host whose event results refresh what refresh names.
type refreshing struct {
	*hosttest.Fake
	refresh []string
}

func (r *refreshing) Event(ctx context.Context, req host.EventRequest) (host.StateResult, error) {
	res, err := r.Fake.Event(ctx, req)
	res.Refresh = r.refresh
	return res, err
}

const contextManifest = `{"v":0,"name":"app",
  "routes":[{"path":"/","component":"C","layouts":["site"],"title":"Home"}],
  "context":[{"name":"site","fields":["title","year"]},{"name":"cart","fields":["count"],"personal":true},{"name":"unread"}],
  "layouts":[{"name":"site","ir":{"s":["<div><header>","</header>","<footer>","</footer></div>"],"d":[
    {"t":"v","p":["site","title"],"esc":"text"},{"t":"slot"},{"t":"v","p":["site","year"],"esc":"text"}]}}],
  "components":[{"name":"C","ir":{"s":["<main><h1>","</h1><p class=\"n\">","</p><p class=\"cart\">","</p><button","></button></main>"],"d":[
    {"t":"v","p":["site","title"],"esc":"text"},{"t":"v","p":["n"],"esc":"text"},{"t":"v","p":["cart","count"],"esc":"text"},{"t":"send","event":"Add"}]},
  "state":{"n":{"kind":"int"}},"events":["Add"],"key":{"const":""}}]}`

func contextApp(t *testing.T, manifest string, refresh []string) (*host.App, *refreshing) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	fake := hosttest.NewFake(map[string]hosttest.Behavior{"C": {
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Add": func(st map[string]any, _ []any) (map[string]any, error) {
				return map[string]any{"n": hosttest.Num(st["n"]) + 1}, nil
			},
		},
		Info: func(st map[string]any, _ string, _ any) (map[string]any, error) {
			return map[string]any{"n": hosttest.Num(st["n"]) + 10}, nil
		},
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) { return st, []string{"x"}, nil },
	}})
	b := &refreshing{Fake: fake, refresh: refresh}
	app, err := host.NewApp(m, b)
	if err != nil {
		t.Fatal(err)
	}
	return app, b
}

func contextClient(t *testing.T, app *host.App, p *procs) *livetest.Client {
	t.Helper()
	s, err := app.NewSession(ui.WithVarSource(context.Background(), p), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return joinHost(t, s)
}

// A processor runs only when a render reads its variable, once for the
// render though the page and its layout read it three times; one no tree
// reads never runs. The values are never the page's state.
func TestHostContextLazy(t *testing.T) {
	app, b := contextApp(t, contextManifest, nil)
	cart := 0
	p := newProcs(map[string]func() any{
		"site":   func() any { return map[string]any{"title": "Shop", "year": 2026} },
		"cart":   func() any { cart++; return map[string]any{"count": cart} },
		"unread": func() any { t.Error("unread ran"); return nil },
	})
	c := contextClient(t, app, p)
	html := c.HTML()
	for _, want := range []string{"<header>Shop</header>", "<h1>Shop</h1>", `<p class="cart">1</p>`, "<footer>2026</footer>"} {
		if !strings.Contains(html, want) {
			t.Fatalf("no %s in %s", want, html)
		}
	}
	if p.count("site") != 1 || p.count("cart") != 1 || p.count("unread") != 0 {
		t.Fatalf("runs: %v", p.runs)
	}
	for _, call := range b.Calls() {
		if strings.Contains(js(call.State), "Shop") || strings.Contains(js(call.State), "count") {
			t.Fatalf("a variable reached the host's state: %+v", call)
		}
	}
	// an event that refreshes nothing reads the kept values: no run
	if msg, err := c.Event(ui.Event{Target: "c1:Add", Type: "click"}); err != nil || msg.Error != "" {
		t.Fatalf("Add: %+v %v", msg, err)
	}
	if p.count("site") != 1 || p.count("cart") != 1 || !strings.Contains(c.HTML(), `<p class="n">1</p>`) {
		t.Fatalf("after Add: runs %v, %s", p.runs, c.HTML())
	}
}

// A result's refresh runs the variable's processor again in the render
// after the event: its spots change in that event's reply, and the reply
// carries nothing of the others.
func TestHostContextRefresh(t *testing.T) {
	app, b := contextApp(t, contextManifest, []string{"cart"})
	cart := 0
	p := newProcs(map[string]func() any{
		"site": func() any { return map[string]any{"title": "Shop", "year": 2026} },
		"cart": func() any { cart += 5; return map[string]any{"count": cart} },
	})
	c := contextClient(t, app, p)
	msg, err := c.Event(ui.Event{Target: "c1:Add", Type: "click"})
	if err != nil || msg.Error != "" {
		t.Fatalf("Add: %+v %v", msg, err)
	}
	if p.count("cart") != 2 || p.count("site") != 1 {
		t.Fatalf("runs %v", p.runs)
	}
	if html := c.HTML(); !strings.Contains(html, `<p class="cart">10</p>`) || !strings.Contains(html, `<p class="n">1</p>`) {
		t.Fatalf("after Add: %s", html)
	}
	patch := string(live.Marshal(msg))
	if strings.Contains(patch, "Shop") || strings.Contains(patch, "2026") || strings.Contains(patch, "header") {
		t.Fatalf("the reply resends what didn't change: %s", patch)
	}

	// a name the manifest doesn't declare fails the event
	b.refresh = []string{"cat"}
	msg, _ = c.Event(ui.Event{Target: "c1:Add", Type: "click"})
	if !strings.Contains(msg.Error, `refreshes "cat"`) && !strings.Contains(msg.Error, "cart") {
		t.Fatalf("refresh cat: %+v", msg)
	}

	// so does a refresh where nothing keeps variables
	b.refresh = []string{"cart"}
	s, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c2 := joinHost(t, s)
	if msg, _ := c2.Event(ui.Event{Target: "c1:Add", Type: "click"}); msg.Error == "" {
		t.Fatalf("a refresh with no store: %+v", msg)
	}
}

// A page reading a personal variable shares no broadcast render: its
// sessions, of one key and one state, render on their own (Verify would
// fail a shared render that showed one visitor's cart to another), each
// its own cart. Without the personal read they share as before.
func TestHostContextPersonalNotShared(t *testing.T) {
	sharing(t)
	if !live.Verify {
		t.Skip("checks that Verify finds no shared render")
	}
	app, _ := contextApp(t, contextManifest, nil)
	var cs []*livetest.Client
	for i := range 3 {
		p := newProcs(map[string]func() any{
			"site": func() any { return map[string]any{"title": "Shop", "year": nil} },
			"cart": func() any { return map[string]any{"count": 100 + i} },
		})
		cs = append(cs, contextClient(t, app, p))
	}
	for _, c := range cs {
		if _, _, ok := live.BroadcastKeyOf(c.S); ok {
			t.Fatalf("a page reading a personal variable has a broadcast key")
		}
	}
	hostShare(t, "x", 1, cs...)
	for i, c := range cs {
		if html := c.HTML(); !strings.Contains(html, fmt.Sprintf(`<p class="cart">%d</p>`, 100+i)) || !strings.Contains(html, `<p class="n">10</p>`) {
			t.Fatalf("session %d: %s", i, html)
		}
	}

	shared := strings.Replace(contextManifest, `"personal":true`, `"personal":false`, 1)
	app2, _ := contextApp(t, shared, nil)
	a := contextClient(t, app2, newProcs(map[string]func() any{"site": func() any { return map[string]any{"title": "Shop", "year": nil} }, "cart": func() any { return map[string]any{"count": 1} }}))
	b := contextClient(t, app2, newProcs(map[string]func() any{"site": func() any { return map[string]any{"title": "Shop", "year": nil} }, "cart": func() any { return map[string]any{"count": 1} }}))
	ga, _, oka := live.BroadcastKeyOf(a.S)
	gb, _, okb := live.BroadcastKeyOf(b.S)
	if !oka || !okb || ga != gb {
		t.Fatalf("without a personal read: groups %q (%v), %q (%v)", ga, oka, gb, okb)
	}
}

// The manifest's context is checked, and every tree's reads against it:
// a variable read by a member it doesn't give, a name that is no field
// and no variable (the nearest named), a variable named twice or like a
// built-in. A field named like a variable wins the page's read; a layout
// and a template read variables without the page declaring them.
func TestHostContextManifest(t *testing.T) {
	page := func(ctx, ir string, state string) string {
		return `{"v":0,"name":"app","routes":[{"path":"/","component":"C"}],"context":` + ctx +
			`,"components":[{"name":"C","ir":` + ir + `,"state":` + state + `,"events":[]}]}`
	}
	v := func(p string) string {
		return `{"s":["<p>","</p>"],"d":[{"t":"v","p":` + p + `,"esc":"text"}]}`
	}
	site := `[{"name":"site","fields":["title"]}]`
	for _, c := range []struct{ m, want string }{
		{page(site, v(`["site","titel"]`), `{}`), `has no field "titel" (its fields: title), did you mean title?`},
		{page(site, v(`["sit","title"]`), `{}`), `no template variable is named so, did you mean site?`},
		{page(site, v(`["csrfToken","x"]`), `{}`), `csrfToken has no members`},
		{page(site, v(`["request","pth"]`), `{}`), `did you mean path?`},
		{page(`[{"name":"page"}]`, v(`["page"]`), `{}`), `page is a built-in variable`},
		{page(`[{"name":"site"},{"name":"site"}]`, v(`["site"]`), `{}`), `a second variable named site`},
		{page(`[{"name":"9x"}]`, v(`["site"]`), `{}`), `isn't a template variable's name`},
		{page(`[{"name":"site","fields":["a","a"]}]`, v(`["site"]`), `{}`), `a twice`},
		{page(`[{"name":"site","extra":1}]`, v(`["site"]`), `{}`), `unknown field "extra"`},
	} {
		_, err := host.DecodeManifest([]byte(c.m))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s:\ngot %v\nwant …%s", c.m, err, c.want)
		}
	}
	for _, ok := range []string{
		page(site, v(`["page","number"]`), `{"page":{"kind":"any"}}`),
		page(site, v(`["site","title"]`), `{}`),
		page(`[{"name":"prefs"}]`, v(`["prefs","any","depth"]`), `{}`),
		page(site, `{"s":["",""],"d":[{"t":"for","over":["request","params"],"as":"site","tree":{"s":["<i>","</i>"],"d":[{"t":"v","p":["site","nope"],"esc":"text"}]}}]}`, `{}`),
		`{"v":0,"name":"app","routes":[{"path":"/","component":"C","layouts":["l"]}],"context":[{"name":"site"}],
		  "layouts":[{"name":"l","ir":{"s":["<div>","","</div>"],"d":[{"t":"v","p":["site","title"],"esc":"text"},{"t":"slot"}]}}],
		  "templates":[{"name":"components.Card","params":[],"children":false,"ir":{"s":["<b>","</b>"],"d":[{"t":"v","p":["site","title"],"esc":"text"}]}}],
		  "components":[{"name":"C","ir":{"s":["",""],"d":[{"t":"call","component":"components.Card","args":{},"children":null}]},"state":{},"events":[]}]}`,
	} {
		if _, err := host.DecodeManifest([]byte(ok)); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
}

// A context call's result as the variable's value: declared fields only,
// a missing one null; any member for a variable whose fields aren't known.
func TestHostContextValue(t *testing.T) {
	m, err := host.DecodeManifest([]byte(contextManifest))
	if err != nil {
		t.Fatal(err)
	}
	site, unread := m.Vars()["site"], m.Vars()["unread"]
	got, err := site.Value(host.ContextResult{Values: map[string]any{"title": "Shop"}})
	if err != nil || js(got) != `{"title":"Shop","year":null}` {
		t.Fatalf("site: %s %v", js(got), err)
	}
	if _, err := site.Value(host.ContextResult{Values: map[string]any{"owner": 1}}); err == nil || !strings.Contains(err.Error(), `"owner"`) {
		t.Fatalf("an undeclared field: %v", err)
	}
	if _, err := site.Value(host.ContextResult{}); err == nil {
		t.Fatal("no values")
	}
	if got, err := unread.Value(host.ContextResult{Values: map[string]any{"a": []int{1}}}); err != nil || js(got) != `{"a":[1]}` {
		t.Fatalf("unread: %s %v", js(got), err)
	}
	if m.Routes[0].Title != "Home" || !m.Vars()["csrfToken"].Personal || !m.Vars()["cart"].Personal {
		t.Fatalf("title %q, vars %v", m.Routes[0].Title, m.Vars())
	}
}

// joinHost joins s as a client.
func joinHost(t *testing.T, s *live.Session) *livetest.Client {
	t.Helper()
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// failingSource is a variable source whose context calls fail: what web's
// store answers when the host's processor raised.
type failingSource struct{ err error }

func (f *failingSource) VarVersion(context.Context, string) uint64 { return 0 }
func (f *failingSource) VarValue(context.Context, string) (any, error) {
	return nil, f.err
}
func (f *failingSource) RefreshVars(context.Context, ...string) {}

// A failed context call is loud in development: the render fails with the
// host's (located) message instead of showing the variable empty
// (vuka-lang/web#218). In production the variable stays empty, as before.
func TestHostContextFailureLoud(t *testing.T) {
	app, _ := contextApp(t, contextManifest, nil)
	src := &failingSource{err: fmt.Errorf("host: internal: app.py:4: the context processor site raised")}

	t.Setenv("VUKA_ENV", "development")
	s, err := app.NewSession(ui.WithVarSource(context.Background(), src), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if _, err := livetest.Join(s, 2); err == nil || !strings.Contains(err.Error(), "the template variable site") || !strings.Contains(err.Error(), "app.py:4") {
		t.Fatalf("development: %v", err)
	}

	t.Setenv("VUKA_ENV", "")
	s2, err := app.NewSession(ui.WithVarSource(context.Background(), src), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s2.Close)
	c, err := livetest.Join(s2, 2)
	if err != nil {
		t.Fatalf("production: %v", err)
	}
	if html := c.HTML(); !strings.Contains(html, "<header></header>") {
		t.Fatalf("production renders the variable empty: %s", html)
	}
}
