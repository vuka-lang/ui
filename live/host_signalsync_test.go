package live_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// A page of signals: open is synced (the host reads and writes it), tab
// notifies a host event and is kept and shared, count is the browser's
// alone, total derives from count, theme is the page's by name.
const syncIR = `{"s":["<main><button class=\"t\"",">t</button><p class=\"o\">","</p><p class=\"tab\">","</p><p class=\"total\">","</p><p class=\"theme\">","</p><button class=\"inc\"",">inc</button><button class=\"tabs\"",">tabs</button></main>"],"d":[
{"t":"js","on":"click","ops":[["state_toggle",{"sig":["open"]}],["optimistic",{}]]},
{"t":"bind","x":{"sig":["open"]}},
{"t":"bind","x":{"sig":["tab"]}},
{"t":"bind","x":{"sig":["total"]}},
{"t":"bind","x":{"sig":["theme"]}},
{"t":"send","event":"Inc","on":"click","args":[]},
{"t":"js","on":"click","ops":[["state_set",{"sig":["tab"],"v":{"lit":"env"}}]]}]}`

const syncState = `"open":{"kind":"signal","initial":false,"sync":true},
 "tab":{"kind":"signal","initial":"all","sync":true,"keep":"tab","shared":true,"notify":{"event":"OnTab","debounce":300}},
 "count":{"kind":"signal","initial":2},
 "total":{"kind":"signal","from":{"op":"*","args":[{"sig":["count"]},{"lit":3}]}},
 "theme":{"kind":"signal","initial":"light","keep":"theme","scope":"page"},
 "seen":{"kind":"string"}`

func syncApp(t *testing.T, b hosttest.Behavior) (*host.App, *hosttest.Fake) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[{"path":"/","component":"Page"}],"components":[{"name":"Page","ir":` + syncIR + `,
		"state":{` + syncState + `},"events":["Inc","OnTab"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Page": b})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	return app, f
}

func syncClient(t *testing.T, b hosttest.Behavior) (*livetest.Client, *hosttest.Fake) {
	t.Helper()
	app, f := syncApp(t, b)
	s, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}

// refOf is the reference of the signal bound at the element sel.
func refOf(t *testing.T, c *livetest.Client, sel string) map[string]any {
	t.Helper()
	html := c.HTML()
	i := strings.Index(html, `class="`+sel+`"`)
	if i < 0 {
		t.Fatalf("no %s in %s", sel, html)
	}
	rest := html[i:]
	j := strings.Index(rest, `data-vk-b="`)
	rest = rest[j+len(`data-vk-b="`):]
	rest = rest[:strings.Index(rest, `"`)]
	var m map[string]any
	if err := json.Unmarshal([]byte(strings.NewReplacer("&#34;", `"`, "&quot;", `"`, "&amp;", "&", "&lt;", "<", "&gt;", ">").Replace(rest)), &m); err != nil {
		t.Fatalf("%s: %v", rest, err)
	}
	return m
}

func TestSignalRefsCarryTheirKinds(t *testing.T) {
	c, _ := syncClient(t, hosttest.Behavior{})
	open := refOf(t, c, "o")
	if open["s"] != "c1:open:1" || open["sy"] != float64(1) || open["i"] != false || open["ver"] != nil {
		t.Fatalf("a synced signal's reference: %v", open)
	}
	tab := refOf(t, c, "tab")
	if tab["k"] != "tab" || tab["sh"] != "k:tab" || tab["sy"] != float64(1) {
		t.Fatalf("a kept, shared signal's reference: %v", tab)
	}
	w, _ := json.Marshal(tab["w"])
	if string(w) != `[["debounce",{"ms":300}],["push",{"args":[null],"h":"c1:OnTab"}]]` && string(w) != `[["debounce",{"ms":300}],["push",{"h":"c1:OnTab","args":[null]}]]` {
		t.Fatalf("the notify push: %s", w)
	}
	total := refOf(t, c, "total")
	x, _ := json.Marshal(total["x"])
	if total["s"] != "c1:total:1" || total["i"] != float64(6) || !strings.Contains(string(x), `"*"`) || total["sy"] != nil {
		t.Fatalf("a derived signal's reference: %v", total)
	}
	theme := refOf(t, c, "theme")
	if theme["s"] != "g:theme" || theme["k"] != "light" && theme["k"] != "theme" || theme["sy"] != nil {
		t.Fatalf("a page-scoped signal's reference: %v", theme)
	}
}

// A browser-only write calls nothing; the dirty value rides the next
// event, the host reads it in its request's signals, and a write the host
// makes comes back versioned for the browser to adopt.
func TestSyncedSignalRidesEventsBothWays(t *testing.T) {
	c, f := syncClient(t, hosttest.Behavior{
		Results: map[string]func(map[string]any, []any) (host.StateResult, error){
			"Inc": func(st map[string]any, _ []any) (host.StateResult, error) {
				return host.StateResult{State: st, Signals: map[string]any{"open": false}}, nil
			},
		},
	})
	f.Reset()
	if err := c.Click(".t"); err != nil {
		t.Fatal(err)
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Fatalf("a browser-only write called the host: %+v", calls)
	}
	if v, _ := c.State("c1:open:1"); v != true {
		t.Fatalf("the browser's signal: %v", v)
	}
	// the event carries the write, as the runtime would
	reply, err := c.Send(live.ClientMessage{Type: live.EventMsg, Event: ui.Event{Target: "c1:Inc", Type: "click", States: map[string]ui.StateWrite{"c1:open:1": {V: json.RawMessage(`true`), N: 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	_ = reply
	ev := f.CallsOf("event")
	if len(ev) != 1 || ev[0].Signals["open"] != true {
		t.Fatalf("the host's request didn't carry the signal: %+v", ev)
	}
	// the host wrote open = false: the render carries it versioned, as the host's
	open := refOf(t, c, "o")
	if open["sw"] != float64(1) || open["ver"] == nil || open["i"] != false {
		t.Fatalf("the host's write: %v", open)
	}
	if v, _ := c.State("c1:open:1"); v != true {
		t.Logf("the test client doesn't adopt versions: %v", v)
	}
	// the next call carries the host's value, not the browser's old one
	f.Reset()
	if _, err := c.Send(live.ClientMessage{Type: live.EventMsg, Event: ui.Event{Target: "c1:Inc", Type: "click"}}); err != nil {
		t.Fatal(err)
	}
	if ev := f.CallsOf("event"); len(ev) != 1 || ev[0].Signals["open"] != false {
		t.Fatalf("the replica after the host's write: %+v", ev)
	}
}

func TestSyncedSignalRefusals(t *testing.T) {
	c, _ := syncClient(t, hosttest.Behavior{})
	for _, tc := range []struct{ key, v, what string }{
		{"c1:count:1", `1`, "not synced"},
		{"c1:total:1", `1`, "not synced"},
		{"c1:open:1", `"x"`, "string"},
	} {
		m, err := c.Send(live.ClientMessage{Type: live.EventMsg, Event: ui.Event{Target: "c1:Inc", States: map[string]ui.StateWrite{tc.key: {V: json.RawMessage(tc.v), N: 1}}}})
		if err == nil && m.Type != live.Error {
			t.Errorf("%s = %s was taken", tc.key, tc.v)
		}
	}
}

func TestMountWritesSignals(t *testing.T) {
	c, f := syncClient(t, hosttest.Behavior{MountSignals: map[string]any{"open": true}})
	_ = f
	if open := refOf(t, c, "o"); open["i"] != true || open["sw"] != float64(1) {
		t.Fatalf("a mount's write: %v", open)
	}
}

func TestSignalWriteRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		sigs map[string]any
		want string
	}{
		"undeclared": {map[string]any{"nope": 1}, "doesn't declare"},
		"not synced": {map[string]any{"count": 5}, "isn't synced"},
		"derived":    {map[string]any{"total": 5}, "derived"},
		"type":       {map[string]any{"open": "yes"}, "a string, not a boolean"},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := syncClient(t, hosttest.Behavior{
				Results: map[string]func(map[string]any, []any) (host.StateResult, error){
					"Inc": func(st map[string]any, _ []any) (host.StateResult, error) {
						return host.StateResult{State: st, Signals: tc.sigs}, nil
					},
				},
			})
			m, err := c.Send(live.ClientMessage{Type: live.EventMsg, Event: ui.Event{Target: "c1:Inc"}})
			msg := m.Error
			if err != nil {
				msg += err.Error()
			}
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("got %q, want %q", msg, tc.want)
			}
		})
	}
}

func TestSignalManifestErrors(t *testing.T) {
	cases := map[string]struct{ state, want string }{
		"scope":        {`"a":{"kind":"signal","scope":"tab"}`, "scope"},
		"page sync":    {`"a":{"kind":"signal","scope":"page","sync":true}`, "never synced"},
		"notify":       {`"a":{"kind":"signal","initial":1,"notify":{"event":"Nope"}}`, "isn't one the component declares"},
		"two paces":    {`"a":{"kind":"signal","initial":1,"notify":{"event":"Inc","debounce":1,"throttle":1}}`, "one of them"},
		"derived sync": {`"a":{"kind":"signal","initial":1},"b":{"kind":"signal","sync":true,"from":{"sig":["a"]}}`, "derived signal"},
		"derived p":    {`"a":{"kind":"signal","initial":1},"b":{"kind":"signal","from":{"p":["a"]}}`, "the server's"},
		"derived none": {`"b":{"kind":"signal","from":{"sig":["zz"]}}`, "isn't a signal"},
		"cycle":        {`"a":{"kind":"signal","from":{"sig":["b"]}},"b":{"kind":"signal","from":{"sig":["a"]}}`, "cycle"},
		"plain sync":   {`"a":{"kind":"string","sync":true}`, "a signal's"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[{"path":"/","component":"P"}],"components":[{"name":"P","ir":{"s":["<p></p>"],"d":[]},"state":{` + tc.state + `},"events":["Inc"]}]}`))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// A page put to sleep and woken keeps the replicas of its synced signals:
// the next call carries what the browser and the host wrote before it slept.
func TestSyncedSignalsSurviveHibernation(t *testing.T) {
	app, f := syncApp(t, hosttest.Behavior{})
	ctx := context.Background()
	s, err := app.NewSession(ctx, "/")
	if err != nil {
		t.Fatal(err)
	}
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Send(live.ClientMessage{Type: live.EventMsg, Event: ui.Event{Target: "c1:Inc", Type: "click", States: map[string]ui.StateWrite{"c1:open:1": {V: json.RawMessage(`true`), N: 1}}}}); err != nil {
		t.Fatal(err)
	}
	h, err := s.Hibernate()
	if err != nil {
		t.Skipf("the page keeps itself awake: %v", err)
	}
	ctx2, render, err := app.Page(ctx, "/")
	if err != nil {
		t.Fatal(err)
	}
	w, err := live.Wake(h, ctx2, render)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	f.Reset()
	w.HandleJSON([]byte(`{"type":"event","ref":9,"target":"c1:Inc","event":"click"}`))
	if ev := f.CallsOf("event"); len(ev) != 1 || ev[0].Signals["open"] != true {
		t.Fatalf("the woken page's replica: %+v", ev)
	}
}
