package live_test

import (
	"context"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

type partHost struct {
	*hosttest.Fake
	calls []string
	fail  bool
}

func (p *partHost) Call(ctx context.Context, req host.CallRequest) (host.CallResult, error) {
	p.calls = append(p.calls, req.Name)
	if p.fail {
		return host.CallResult{}, context.DeadlineExceeded
	}
	return host.CallResult{Value: map[string]any{"Open": 7}}, nil
}

const partApp = `{
  "v": 0, "name": "app",
  "routes": [{"path": "/", "component": "Report"}],
  "components": [{
    "name": "Report", "live": false,
    "ir": {"s": ["<h1>Report</h1>", ""], "d": [{"t": "part", "method": "Stats", "as": "stats",
      "then": {"s": ["<p>", " open</p>"], "d": [{"t": "v", "p": ["stats", "Open"], "esc": "text"}]},
      "fallback": {"s": ["<i>loading</i>"], "d": []},
      "error": {"s": ["<b>unavailable</b>"], "d": []}}]},
    "state": {}, "events": []
  }]
}`

// A part outside a streaming render runs its host method in place and shows
// the value; when the method fails, its error tree.
func TestHostPartRunsInPlaceWithoutParts(t *testing.T) {
	m, err := host.DecodeManifest([]byte(partApp))
	if err != nil {
		t.Fatal(err)
	}
	for name, fail := range map[string]bool{"value": false, "error": true} {
		t.Run(name, func(t *testing.T) {
			f := &partHost{Fake: hosttest.NewFake(map[string]hosttest.Behavior{"Report": {}}), fail: fail}
			app, err := host.NewApp(m, f)
			if err != nil {
				t.Fatal(err)
			}
			var b strings.Builder
			if err := app.Tag("/").Static().Render(context.Background(), &b); err != nil {
				t.Fatal(err)
			}
			want := "<p>7 open</p>"
			if fail {
				want = "<b>unavailable</b>"
			}
			if got := b.String(); !strings.Contains(got, "<h1>Report</h1>") || !strings.Contains(got, want) {
				t.Fatalf("%q, want %q", got, want)
			}
			if len(f.calls) != 1 || f.calls[0] != "Stats" {
				t.Fatalf("calls %v", f.calls)
			}
		})
	}
}

func TestHostPartIsCheckedWhereItStands(t *testing.T) {
	for name, tc := range map[string]struct{ from, to, want string }{
		"bad name": {`"as": "stats"`, `"as": "9"`, "isn't a name"},
		"no then":  {`"then": {"s": ["<p>", " open</p>"], "d": [{"t": "v", "p": ["stats", "Open"], "esc": "text"}]},`, ``, "then"},
	} {
		t.Run(name, func(t *testing.T) {
			bad := strings.Replace(partApp, tc.from, tc.to, 1)
			if _, err := host.DecodeManifest([]byte(bad)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
		})
	}
}

const livePartApp = `{
  "v": 0, "name": "app",
  "routes": [{"path": "/", "component": "Board"}],
  "components": [{
    "name": "Board",
    "ir": {"s": ["<h1>Board</h1><button class=\"go\"", ">go</button>", ""], "d": [{"t": "send", "event": "Go"}, {"t": "part", "method": "Stats", "as": "stats",
      "then": {"s": ["<p>", " open</p>"], "d": [{"t": "v", "p": ["stats", "Open"], "esc": "text"}]},
      "fallback": {"s": ["<i>loading</i>"], "d": []},
      "error": {"s": ["<b>unavailable</b>"], "d": []}}]},
    "state": {}, "events": ["Go"]
  }]
}`

// On a live page a part's method is a deferred group: the first render holds
// its fallback and the host is asked nothing; once the page has joined the
// method runs, and its value takes the fallback's place.
func TestHostPartLoadsAfterTheJoinOnALivePage(t *testing.T) {
	m, err := host.DecodeManifest([]byte(livePartApp))
	if err != nil {
		t.Fatal(err)
	}
	f := &partHost{Fake: hosttest.NewFake(map[string]hosttest.Behavior{"Board": {
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Go": func(st map[string]any, _ []any) (map[string]any, error) { return st, nil },
		},
	}})}
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/")
	html := c.HTML()
	if !strings.Contains(html, "<i>loading</i>") || strings.Contains(html, "7 open") {
		t.Fatalf("the first render holds the fallback:\n%s", html)
	}
	if len(f.calls) != 0 {
		t.Fatalf("the method ran before the page joined: %v", f.calls)
	}
	ds := c.S.Deferred()
	if len(ds) != 1 {
		t.Fatalf("started %d groups", len(ds))
	}
	ds[0].Run(context.Background())
	p, err := c.S.Loaded(ds[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Apply(live.Marshal(live.PatchMessage(0, p))); err != nil {
		t.Fatal(err)
	}
	if html := c.HTML(); !strings.Contains(html, "<p>7 open</p>") || strings.Contains(html, "loading") {
		t.Fatalf("after the load:\n%s", html)
	}
	if len(f.calls) != 1 || f.calls[0] != "Stats" {
		t.Fatalf("calls %v", f.calls)
	}
}

func livePartClient(t *testing.T, fail bool) (*partHost, *livetest.Client) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(livePartApp))
	if err != nil {
		t.Fatal(err)
	}
	f := &partHost{Fake: hosttest.NewFake(map[string]hosttest.Behavior{"Board": {
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Go": func(st map[string]any, _ []any) (map[string]any, error) { return st, nil },
		},
	}}), fail: fail}
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	return f, hostClient(t, app, "/")
}

func loadParts(t *testing.T, c *livetest.Client) {
	t.Helper()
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
}

// A method that fails shows the part's error tree on a live page, as it does
// in a document; the rest of the page stands.
func TestHostPartErrorTreeOnALivePage(t *testing.T) {
	f, c := livePartClient(t, true)
	loadParts(t, c)
	html := c.HTML()
	if !strings.Contains(html, "<b>unavailable</b>") || !strings.Contains(html, "<h1>Board</h1>") || strings.Contains(html, "loading") || strings.Contains(html, "open") {
		t.Fatalf("after the failed load:\n%s", html)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls %v", f.calls)
	}
}

// As full vuka's deferred loaders (stateful.md, "When"): a part's method
// starts once per instance. A later event doesn't run it again, and the value
// it returned stays.
func TestHostPartLoadsOncePerInstance(t *testing.T) {
	f, c := livePartClient(t, false)
	loadParts(t, c)
	if err := c.Click(".go"); err != nil {
		t.Fatal(err)
	}
	if more := c.S.Deferred(); len(more) != 0 {
		t.Fatalf("started again after an event: %v", groupsOf(more))
	}
	if html := c.HTML(); !strings.Contains(html, "<p>7 open</p>") {
		t.Fatalf("the value stays after an event:\n%s", html)
	}
	if len(f.calls) != 1 {
		t.Fatalf("the method ran %d times: %v", len(f.calls), f.calls)
	}
}
