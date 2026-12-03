package live_test

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// Deferred groups of host components (vuka-lang/web#185): the manifest's
// "deferred" groups load after the first render through the load call,
// each on its own, and the page's await sections show them as a Go
// page's <ui.Await> and live <ui.Suspense> do.

const dashManifest = `{
  "v": 0, "name": "dash",
  "routes": [{"path": "/", "component": "Dash"}],
  "components": [{
    "name": "Dash",
    "events": ["Rename"],
    "state": {"title": {"kind": "string"}, "orders": {"kind": "any"}, "total": {"kind": "int"},
              "comments": {"kind": "any"}, "notes": {"kind": "string"}},
    "deferred": {"orders": {"fields": ["orders", "total"]},
                 "comments": {"fields": ["comments"], "when": "visible"},
                 "notes": {"fields": ["notes"], "when": "mount"}},
    "ir": {"s": ["<main><h1>", "</h1><button class=\"rename\"", ">rename</button>", "", "", "</main>"], "d": [
      {"t": "v", "p": ["title"], "esc": "text"},
      {"t": "send", "event": "Rename", "args": [{"lit": "new"}]},
      {"t": "await", "groups": ["orders"], "delay": 0,
       "fallback": {"s": ["<p class=\"wait\">loading orders</p>"], "d": []},
       "error": {"s": ["<p role=\"alert\">", "</p>"], "d": [{"t": "v", "p": ["err"], "esc": "text"}]}, "let": "err",
       "then": {"s": ["<ul>", "</ul><p class=\"total\">", "</p>"], "d": [
         {"t": "for", "over": ["orders"], "as": "o", "key": null, "tree": {"s": ["<li>", "</li>"], "d": [{"t": "v", "p": ["o"], "esc": "text"}]}},
         {"t": "v", "p": ["total"], "esc": "text"}]}},
      {"t": "await", "groups": ["comments"], "delay": 0,
       "fallback": {"s": ["<div class=\"c-wait\">comments…</div>"], "d": []},
       "then": {"s": ["<p class=\"comments\">", "</p>"], "d": [{"t": "v", "p": ["comments"], "esc": "text"}]}},
      {"t": "await",
       "then": {"s": ["<p class=\"notes\">", "</p>"], "d": [{"t": "v", "p": ["notes"], "esc": "text"}]}}
    ]}
  }]
}`

// loadHost is a fake host that also answers load, each group by a func,
// recording the loads it ran.
type loadHost struct {
	*hosttest.Fake
	loads map[string]func(ctx context.Context, st map[string]any) (map[string]any, error)

	mu    sync.Mutex
	calls []host.LoadRequest
}

var _ host.LoadBridge = (*loadHost)(nil)

func (h *loadHost) Load(ctx context.Context, req host.LoadRequest) (host.StateResult, error) {
	h.mu.Lock()
	h.calls = append(h.calls, req)
	h.mu.Unlock()
	f := h.loads[req.Group]
	if f == nil {
		return host.StateResult{}, &host.Error{Code: "unknown_group", Message: "no group " + req.Group}
	}
	st, err := f(ctx, maps.Clone(req.State))
	return host.StateResult{State: st}, err
}

func (h *loadHost) loadCalls() []host.LoadRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]host.LoadRequest(nil), h.calls...)
}

func groupsOf(ds []*ui.DeferredLoad) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Group)
	}
	return out
}

func dashHost(t *testing.T, manifest string) (*host.App, *loadHost) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	f := &loadHost{Fake: hosttest.NewFake(map[string]hosttest.Behavior{"Dash": {
		Mount: func(st map[string]any, url string) (map[string]any, []string, error) {
			st["title"] = "Orders"
			return st, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Rename": func(st map[string]any, args []any) (map[string]any, error) {
				st["title"] = args[0]
				return st, nil
			},
		},
	}})}
	f.loads = map[string]func(context.Context, map[string]any) (map[string]any, error){
		"orders": func(ctx context.Context, st map[string]any) (map[string]any, error) {
			st["orders"] = []any{"A-1", "A-2"}
			st["total"] = 2
			st["title"] = "set by the loader" // not the group's: dropped
			return st, nil
		},
		"comments": func(ctx context.Context, st map[string]any) (map[string]any, error) {
			st["comments"] = "nice"
			return st, nil
		},
		"notes": func(ctx context.Context, st map[string]any) (map[string]any, error) {
			st["notes"] = "n1"
			return st, nil
		},
	}
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	return app, f
}

// The first render shows each section's fallback; the session starts the
// groups loading at mount once the page joined (not the one loading when
// seen), each load gets the state as it was and a copy of it, and its
// result gives the page its group's fields alone.
func TestHostDeferredLoads(t *testing.T) {
	app, f := dashHost(t, dashManifest)
	c := hostClient(t, app, "/")
	html := c.HTML()
	for _, want := range []string{`<h1>Orders</h1>`, `<p class="wait">loading orders</p>`, `<div data-vk-seen="comments" class="c-wait">comments…</div>`, `data-vk-await="pending"`} {
		if !strings.Contains(html, want) {
			t.Fatalf("first render lacks %s:\n%s", want, html)
		}
	}
	// orders and comments show theirs at once (delay 0); notes, its
	// fallback the default busy span, hides it for the default 150ms
	if strings.Count(html, "visibility: hidden") != 1 || !strings.Contains(html, `data-vk-delay="150" style="display: contents; visibility: hidden;"><span aria-busy="true"></span></vk-await>`) {
		t.Fatalf("delays: %s", html)
	}
	if len(f.loadCalls()) != 0 {
		t.Fatalf("loads before the page joined: %+v", f.loadCalls())
	}

	ds := c.S.Deferred()
	if len(ds) != 2 || ds[0].Group != "Notes" && ds[0].Group != "Orders" {
		t.Fatalf("started %d: %v", len(ds), groupsOf(ds))
	}
	if more := c.S.Deferred(); len(more) != 0 {
		t.Fatalf("started again: %v", groupsOf(more))
	}
	// an event while the groups load runs at once and isn't lost; the
	// loads have the state as it was when they started
	if err := c.Click(".rename"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, d := range ds {
		wg.Go(func() { d.Run(context.Background()) })
	}
	wg.Wait()
	calls := f.loadCalls()
	if len(calls) != 2 || calls[0].Component != "Dash" || calls[0].Session == "" || calls[0].State["title"] != "Orders" {
		t.Fatalf("load calls: %+v", calls)
	}
	for _, d := range ds {
		p, err := c.S.Loaded(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(live.Marshal(live.PatchMessage(0, p))); err != nil {
			t.Fatal(err)
		}
	}
	html = c.HTML()
	for _, want := range []string{`<h1>new</h1>`, `<li>A-1</li><li>A-2</li>`, `<p class="total">2</p>`, `<p class="notes">n1</p>`, `comments…`} {
		if !strings.Contains(html, want) {
			t.Fatalf("after the loads, no %s:\n%s", want, html)
		}
	}
	if strings.Contains(html, "set by the loader") {
		t.Fatalf("a field outside the group was taken: %s", html)
	}

	// the group loading when seen starts when the browser names it
	seen := c.S.DeferredSeen([]string{"comments"})
	if len(seen) != 1 || len(c.S.DeferredSeen([]string{"comments"})) != 0 {
		t.Fatalf("seen: %v", groupsOf(seen))
	}
	seen[0].Run(context.Background())
	p, err := c.S.Loaded(seen[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Apply(live.Marshal(live.PatchMessage(0, p))); err != nil {
		t.Fatal(err)
	}
	if html := c.HTML(); !strings.Contains(html, `<p class="comments">nice</p>`) {
		t.Fatalf("comments: %s", html)
	}
}

// Two groups load at once: the slower doesn't hold the faster, and both
// run concurrently on their own goroutines.
func TestHostDeferredConcurrent(t *testing.T) {
	app, f := dashHost(t, dashManifest)
	slow := func(d time.Duration, set func(map[string]any)) func(context.Context, map[string]any) (map[string]any, error) {
		return func(ctx context.Context, st map[string]any) (map[string]any, error) {
			time.Sleep(d)
			set(st)
			return st, nil
		}
	}
	f.loads["orders"] = slow(300*time.Millisecond, func(st map[string]any) { st["orders"], st["total"] = []any{"X"}, 1 })
	f.loads["notes"] = slow(300*time.Millisecond, func(st map[string]any) { st["notes"] = "late" })
	c := hostClient(t, app, "/")
	ds := c.S.Deferred()
	start := time.Now()
	var wg sync.WaitGroup
	for _, d := range ds {
		wg.Go(func() { d.Run(context.Background()) })
	}
	wg.Wait()
	if el := time.Since(start); el > 550*time.Millisecond {
		t.Fatalf("two 300ms loads took %v: not concurrent", el)
	}
	for _, d := range ds {
		if _, err := c.S.Loaded(d); err != nil {
			t.Fatal(err)
		}
	}
}

// A failed load is its group's error: the section's error tree shows its
// message by the let's name, and the rest of the page goes on.
func TestHostDeferredError(t *testing.T) {
	app, f := dashHost(t, dashManifest)
	f.loads["orders"] = func(ctx context.Context, st map[string]any) (map[string]any, error) {
		return nil, &host.Error{Code: "unavailable", Message: "orders are down"}
	}
	c := hostClient(t, app, "/")
	for _, d := range c.S.Deferred() {
		d.Run(context.Background())
		p, err := c.S.Loaded(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(live.Marshal(live.PatchMessage(0, p))); err != nil {
			t.Fatal(err)
		}
	}
	html := c.HTML()
	if !strings.Contains(html, `<p role="alert">orders are down</p>`) || !strings.Contains(html, `<p class="notes">n1</p>`) {
		t.Fatalf("after a failed load:\n%s", html)
	}
	if err := c.Click(".rename"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.HTML(), "<h1>new</h1>") {
		t.Fatalf("an event after a failed load: %s", c.HTML())
	}
}

// Without an error tree a failed group shows Go's default: a short
// role="alert" message; without a fallback, an empty busy span — marked
// for a group loading when seen.
func TestHostDeferredDefaults(t *testing.T) {
	m := strings.NewReplacer(
		`"fallback": {"s": ["<p class=\"wait\">loading orders</p>"], "d": []},`, ``,
		`"error": {"s": ["<p role=\"alert\">", "</p>"], "d": [{"t": "v", "p": ["err"], "esc": "text"}]}, "let": "err",`, ``,
		`"fallback": {"s": ["<div class=\"c-wait\">comments…</div>"], "d": []},`, ``,
	).Replace(dashManifest)
	app, f := dashHost(t, m)
	f.loads["orders"] = func(ctx context.Context, st map[string]any) (map[string]any, error) {
		return nil, errors.New("boom")
	}
	c := hostClient(t, app, "/")
	html := c.HTML()
	if !strings.Contains(html, `<span aria-busy="true"></span>`) || !strings.Contains(html, `<span aria-busy="true" data-vk-seen="comments"></span>`) {
		t.Fatalf("default fallbacks: %s", html)
	}
	for _, d := range c.S.Deferred() {
		d.Run(context.Background())
		p, err := c.S.Loaded(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Apply(live.Marshal(live.PatchMessage(0, p))); err != nil {
			t.Fatal(err)
		}
	}
	if html := c.HTML(); !strings.Contains(html, `<span role="alert">`) {
		t.Fatalf("default error: %s", html)
	}
}

// Timings: with the default delay the pending section is hidden for
// 150ms (the runtime's data-vk-delay); minShow is passed on; wait holds
// the first render for a quick load, which then ships in it.
func TestHostDeferredTimings(t *testing.T) {
	m := strings.Replace(dashManifest, `{"t": "await", "groups": ["orders"], "delay": 0,`, `{"t": "await", "groups": ["orders"], "minShow": 400,`, 1)
	app, _ := dashHost(t, m)
	c := hostClient(t, app, "/")
	html := c.HTML()
	for _, want := range []string{`data-vk-delay="150"`, `data-vk-min="400"`, `visibility: hidden`} {
		if !strings.Contains(html, want) {
			t.Fatalf("no %s: %s", want, html)
		}
	}

	m = strings.Replace(dashManifest, `{"t": "await", "groups": ["orders"], "delay": 0,`, `{"t": "await", "groups": ["orders"], "wait": 500,`, 1)
	app, f := dashHost(t, m)
	s, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first, err := s.Render()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first, `<li>A-1</li>`) || strings.Contains(first, "loading orders") {
		t.Fatalf("wait: the quick load isn't in the first render:\n%s", first)
	}
	if n := len(f.loadCalls()); n != 1 {
		t.Fatalf("wait ran %d loads", n)
	}

	// a load slower than the wait: the fallback goes out, the load goes on
	m = strings.Replace(dashManifest, `{"t": "await", "groups": ["orders"], "delay": 0,`, `{"t": "await", "groups": ["orders"], "wait": 50,`, 1)
	app, f = dashHost(t, m)
	f.loads["orders"] = func(ctx context.Context, st map[string]any) (map[string]any, error) {
		time.Sleep(300 * time.Millisecond)
		st["orders"] = []any{"late"}
		return st, nil
	}
	s, err = app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := time.Now()
	first, err = s.Render()
	if err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el > 250*time.Millisecond || !strings.Contains(first, "loading orders") {
		t.Fatalf("a slow load held the render %v:\n%s", el, first)
	}
}

// <ui.Suspense> without for waits for the groups of the deferred fields
// its body reads; with fields, for theirs.
func TestHostDeferredSuspenseReads(t *testing.T) {
	m := strings.Replace(dashManifest, `{"t": "await", "groups": ["comments"], "delay": 0,`, `{"t": "await", "fields": ["comments"], "delay": 0,`, 1)
	app, _ := dashHost(t, m)
	c := hostClient(t, app, "/")
	html := c.HTML()
	if !strings.Contains(html, `comments…`) || strings.Contains(html, `class="notes"`) {
		t.Fatalf("fields and reads: %s", html)
	}
}

func TestHostDeferredManifestErrors(t *testing.T) {
	for _, tc := range []struct{ name, from, to, want string }{
		{"unknown group", `"groups": ["orders"], "delay": 0`, `"groups": ["ordrs"], "delay": 0`, `defers no group "ordrs", did you mean orders?`},
		{"not deferred", `"groups": ["comments"], "delay": 0`, `"fields": ["title"], "delay": 0`, `title isn't deferred`},
		{"undeclared field", `"fields": ["comments"], "when": "visible"`, `"fields": ["coments"], "when": "visible"`, `no field "coments"`},
		{"bad when", `"when": "visible"`, `"when": "seen"`, `"seen", not "mount" or "visible"`},
		{"two groups", `"fields": ["notes"], "when": "mount"`, `"fields": ["notes", "total"], "when": "mount"`, `deferred in`},
		{"url field", `"title": {"kind": "string"}`, `"title": {"kind": "string"}, "q": {"kind": "string", "url": "q"}`, ``},
		{"both", `"groups": ["orders"], "delay": 0`, `"groups": ["orders"], "fields": ["orders"], "delay": 0`, `groups or fields, one of them`},
		{"let without error", `"groups": ["comments"], "delay": 0,`, `"groups": ["comments"], "delay": 0, "let": "e",`, `no error tree`},
		{"bad timing", `"groups": ["orders"], "delay": 0`, `"groups": ["orders"], "delay": -1`, `whole number of milliseconds`},
	} {
		m := strings.Replace(dashManifest, tc.from, tc.to, 1)
		if m == dashManifest {
			t.Fatalf("%s: the replacement didn't apply", tc.name)
		}
		_, err := host.DecodeManifest([]byte(m))
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	m := strings.Replace(dashManifest, `"notes": {"fields": ["notes"], "when": "mount"}`, `"notes": {"fields": ["notes"], "when": "mount"}, "q": {"fields": ["q"]}`, 1)
	m = strings.Replace(m, `"title": {"kind": "string"}`, `"title": {"kind": "string"}, "q": {"kind": "string", "url": "q"}`, 1)
	if _, err := host.DecodeManifest([]byte(m)); err == nil || !strings.Contains(err.Error(), "binds from the URL") {
		t.Errorf("a url-bound deferred field: %v", err)
	}
}
