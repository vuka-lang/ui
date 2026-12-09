package live_test

import (
	"context"
	"github.com/vuka-lang/ui/v2"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

const sharedHostApp = `{
  "v": 0,
  "name": "app",
  "routes": [{"path": "/", "component": "Page"}],
  "components": [{
    "name": "Page",
    "ir": {"s": ["<main><h1>", "</h1>", "</main>"], "d": [
      {"t": "v", "p": ["title"], "esc": "text"},
      {"t": "call", "component": "Ticker", "args": {}, "children": null}]},
    "state": {"title": {"kind": "string"}},
    "events": []
  }, {
    "name": "Ticker",
    "embedded": true,
    "shared": true,
    "ir": {"s": ["<b class=\"price\">", "</b>"], "d": [{"t": "v", "p": ["price"], "esc": "text"}]},
    "state": {"price": {"kind": "int"}},
    "events": []
  }]
}`

func sharedHostFake() *hosttest.Fake {
	return hosttest.NewFake(map[string]hosttest.Behavior{
		"Page": {Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			return map[string]any{"title": "Prices"}, nil, nil
		}},
		"Ticker": {
			Mount: func(map[string]any, string) (map[string]any, []string, error) {
				return map[string]any{"price": 1}, nil, nil
			},
			Info: func(st map[string]any, _ string, data any) (map[string]any, error) {
				st["price"] = data
				return st, nil
			},
		},
	})
}

type sharedHostPages struct {
	app   *host.App
	f     *hosttest.Fake
	set   *live.SharedSet
	pages []*live.Session
	links []*links
}

func newSharedHost(t testing.TB, manifest string) *sharedHostPages {
	t.Helper()
	m, err := host.DecodeManifest([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	f := sharedHostFake()
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	set := newSet(true)
	for k, mk := range app.SharedMakers() {
		set.Register(k, mk)
	}
	return &sharedHostPages{app: app, f: f, set: set}
}

func (h *sharedHostPages) useBridge(t testing.TB, b host.HostBridge) {
	t.Helper()
	app, err := host.NewApp(h.app.Manifest, b)
	if err != nil {
		t.Fatal(err)
	}
	h.app, h.set = app, newSet(true)
	for k, mk := range app.SharedMakers() {
		h.set.Register(k, mk)
	}
}

func (h *sharedHostPages) join(t testing.TB) *links {
	t.Helper()
	ctx, render, err := h.app.Page(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	l := &links{}
	s := live.NewSession(ctx, render)
	s.SetShared(h.set, l)
	if m := s.Handle(live.ClientMessage{Type: live.Join, V: 2}); m.Type != live.Render {
		t.Fatalf("join: %+v", m)
	}
	h.pages, h.links = append(h.pages, s), append(h.links, l)
	return l
}

// A shared host component on many pages is mounted by the host once, and a
// broadcast to it is one info call and one frame for every page.
func TestHostSharedOneInfoPerBroadcast(t *testing.T) {
	h := newSharedHost(t, sharedHostApp)
	for range 100 {
		h.join(t)
	}
	if n := len(h.f.CallsOf("mount")); n != 101 {
		t.Fatalf("%d mounts for 100 pages and one shared instance, want 101", n)
	}
	sh, err := h.set.ForKey("host:Ticker")
	if err != nil {
		t.Fatal(err)
	}
	if got := sh.HTML(); !strings.Contains(got, `class="price">1</b>`) {
		t.Fatalf("%s", got)
	}
	h.f.Reset()
	var frames []live.SharedFrame
	err = sh.Publish([]live.Delivery{live.Message(7)}, func(f live.SharedFrame) { frames = append(frames, f) })
	if err != nil {
		t.Fatal(err)
	}
	calls := h.f.CallsOf("info")
	if len(calls) != 1 || len(h.f.Calls()) != 1 {
		t.Fatalf("calls: %+v", h.f.Calls())
	}
	if c := calls[0]; c.Component != "Ticker" || c.Topic != "Ticker" || c.Data != float64(7) || c.State["price"] != float64(1) {
		t.Fatalf("info: %+v", c)
	}
	if len(frames) != 1 || !strings.Contains(string(frames[0].Msg), "7") || strings.Contains(string(frames[0].Msg), `"s":[`) {
		t.Fatalf("frames: %+v", frames)
	}
	// a batch is still one render, one info call per delivery to the one instance
	h.f.Reset()
	frames = nil
	if err := sh.Publish([]live.Delivery{live.Message(8), live.Message(9)}, func(f live.SharedFrame) { frames = append(frames, f) }); err != nil {
		t.Fatal(err)
	}
	if n := len(h.f.CallsOf("info")); n != 2 || len(frames) != 1 {
		t.Fatalf("%d info calls, %d frames", n, len(frames))
	}
}

func TestHostSharedLateJoinerGetsSnapshot(t *testing.T) {
	h := newSharedHost(t, sharedHostApp)
	h.join(t)
	sh, err := h.set.ForKey("host:Ticker")
	if err != nil {
		t.Fatal(err)
	}
	if err := sh.Publish([]live.Delivery{live.Message(42)}, func(live.SharedFrame) {}); err != nil {
		t.Fatal(err)
	}
	l := h.join(t)
	snap := l.got["Ticker"]
	if snap == nil || snap.Ver != 2 || !strings.Contains(string(snap.Msg), "42") || !strings.Contains(string(snap.Msg), `"s":[`) {
		t.Fatalf("snapshot: %+v", snap)
	}
}

func TestHostSharedMountsOnBroadcast(t *testing.T) {
	h := newSharedHost(t, sharedHostApp)
	sh, err := h.set.ForKey("host:Ticker")
	if err != nil {
		t.Fatal(err)
	}
	if err := sh.Publish([]live.Delivery{live.Message(5)}, func(live.SharedFrame) {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sh.HTML(), `>5<`) {
		t.Fatalf("%s", sh.HTML())
	}
}

func TestHostSharedBroadcastNeedsAShared(t *testing.T) {
	h := newSharedHost(t, sharedHostApp)
	if err := h.app.BroadcastShared(context.Background(), "Page", 1); err == nil || !strings.Contains(err.Error(), "no shared component") {
		t.Fatalf("%v", err)
	}
	var topic string
	var sent any
	h.app.Publish = func(_ context.Context, tp string, msg any) error { topic, sent = tp, msg; return nil }
	if err := h.app.BroadcastShared(context.Background(), "Ticker", 3); err != nil || topic != host.SharedTopic("Ticker") || sent != 3 {
		t.Fatalf("%v %q %v", err, topic, sent)
	}
}

func TestHostSharedRefusals(t *testing.T) {
	cases := []struct{ name, manifest, want string }{
		{"event", strings.Replace(sharedHostApp, `"state": {"price": {"kind": "int"}},
    "events": []`, `"state": {"price": {"kind": "int"}},
    "events": ["Buy"]`, 1), "answers no events"},
		{"prop", strings.Replace(sharedHostApp, `"price": {"kind": "int"}`, `"price": {"kind": "int", "prop": true}`, 1), "takes no props"},
		{"url", strings.Replace(sharedHostApp, `"price": {"kind": "int"}`, `"price": {"kind": "int", "url": "p"}`, 1), "binds no URL"},
		{"stream", strings.Replace(sharedHostApp, `"price": {"kind": "int"}`, `"price": {"kind": "stream", "key": ["id"]}`, 1), "holds nothing per viewer"},
		{"not embedded", strings.Replace(sharedHostApp, `"embedded": true,`, ``, 1), "embedded"},
		{"a tag with args", strings.Replace(sharedHostApp, `"args": {}`, `"args": {"price": {"lit": 1}}`, 1), "takes no props"},
		{"a viewer read", strings.Replace(sharedHostApp, `{"t": "v", "p": ["price"], "esc": "text"}`, `{"t": "v", "p": ["ctx", "user"], "esc": "text"}`, 1), "reads nothing of a viewer"},
	}
	for _, c := range cases {
		if c.manifest == sharedHostApp {
			t.Fatalf("%s: the manifest was not edited", c.name)
		}
		_, err := host.DecodeManifest([]byte(c.manifest))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

func TestHostSharedDoesNotNest(t *testing.T) {
	m := strings.Replace(sharedHostApp, `"ir": {"s": ["<b class=\"price\">", "</b>"], "d": [{"t": "v", "p": ["price"], "esc": "text"}]}`,
		`"ir": {"s": ["<b>", "</b>"], "d": [{"t": "call", "component": "Inner", "args": {}, "children": null}]}`, 1)
	m = strings.Replace(m, `}]
}`, `}, {"name": "Inner", "embedded": true, "shared": true, "ir": {"s": ["<i></i>"], "d": []}, "state": {}, "events": []}]
}`, 1)
	if _, err := host.DecodeManifest([]byte(m)); err == nil || !strings.Contains(err.Error(), "don't nest") {
		t.Fatalf("%v", err)
	}
}

// A page's HTML holds the shared component's, as a Go page's holds a
// ui.SharedLive's: the first response shows it before the socket joins.
func TestHostSharedInThePageHTML(t *testing.T) {
	h := newSharedHost(t, sharedHostApp)
	ctx, render, err := h.app.Page(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	s := live.NewSession(ctx, render)
	s.SetShared(h.set, nil)
	out, err := s.Render()
	if err != nil {
		t.Fatal(err)
	}
	sh, err := h.set.ForKey("host:Ticker")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, sh.HTML()) || !strings.Contains(out, `<b data-vk-id="s1.c1" class="price">1</b>`) {
		t.Fatalf("%s", out)
	}
}

// An app stopping unmounts the shared instance in its host, as it does a
// page's.
func TestHostSharedCloseUnmounts(t *testing.T) {
	h := newSharedHost(t, sharedHostApp)
	h.join(t)
	h.f.Reset()
	h.set.Close()
	if n := len(h.f.CallsOf("unmount")); n != 1 {
		t.Fatalf("%d unmounts: %+v", n, h.f.Calls())
	}
	if len(h.set.Fragments()) != 0 {
		t.Fatal("the fragment is still kept")
	}
}

// A shared instance's calls carry no mount prefix: the hook reading it reads
// a request, which a strict fragment (development) refuses.
func TestHostSharedCallsCarryNoBase(t *testing.T) {
	prev := host.MountPrefix
	t.Cleanup(func() { host.MountPrefix = prev })
	host.MountPrefix = func(ctx context.Context) string {
		ui.ViewerRead(ctx, "the request")
		return "/app"
	}
	h := newSharedHost(t, sharedHostApp)
	h.join(t)
	sh, err := h.set.ForKey("host:Ticker")
	if err != nil {
		t.Fatal(err)
	}
	if err := sh.Publish([]live.Delivery{live.Message(3)}, func(live.SharedFrame) {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sh.HTML(), ">3<") {
		t.Fatalf("%s", sh.HTML())
	}
}
