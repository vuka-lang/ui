package live_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// Host components (live/host) in the engine: the conformance seed of
// host protocol v0 — what any host, over any transport, must see the
// engine do — driven through the reference client, whose JS commands run
// what the browser runtime runs.

func hostApp(t *testing.T) (*host.App, *hosttest.Fake) {
	t.Helper()
	f := hosttest.NewFake(hosttest.Behaviors())
	app, err := host.NewApp(hosttest.App(), f)
	if err != nil {
		t.Fatal(err)
	}
	return app, f
}

func hostClient(t *testing.T, app *host.App, rawURL string) *livetest.Client {
	t.Helper()
	s, err := app.NewSession(context.Background(), rawURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func js(v any) string {
	j, _ := json.Marshal(v)
	return string(j)
}

const counterHTML = `<main data-vk-id="c1" class="counter %TONE%"><p class="count">%N%</p>` +
	`<button class="add" data-vk-js-click="[[&#34;push&#34;,{&#34;h&#34;:&#34;c1:Add&#34;,&#34;args&#34;:[2]}]]">+2</button>` +
	`<button class="inc" data-vk-on-click="c1:Inc">inc</button>` +
	`<button class="fail" data-vk-on-click="c1:Fail">fail</button>` +
	`<button class="tone" data-vk-js-click="[[&#34;push&#34;,{&#34;h&#34;:&#34;c1:SetTone&#34;,&#34;args&#34;:[&#34;warm&#34;]}]]">warm</button>` +
	`<form class="save" data-vk-on-submit="c1:Save"><input name="label"><button>save</button></form>%LABEL%</main>`

func counterPage(tone, n, label string) string {
	if label != "" {
		label = `<p class="label">` + label + `</p>`
	}
	return strings.NewReplacer("%TONE%", tone, "%N%", n, "%LABEL%", label).Replace(counterHTML)
}

// mount → first render → an event from the runtime → the host given the
// state and the arguments → its new state rendered → a patch of what
// changed, the statics never sent again.
func TestHostLifecycle(t *testing.T) {
	app, f := hostApp(t)
	c := hostClient(t, app, "/?ref=x")

	mounts := f.CallsOf("mount")
	if len(mounts) != 1 || mounts[0].Component != "Counter" || mounts[0].URL != "/?ref=x" || js(mounts[0].State) != `{}` || mounts[0].Session == "" {
		t.Fatalf("mount: %+v", mounts)
	}
	session := mounts[0].Session
	if got, want := c.HTML(), counterPage("", "0", ""); got != want {
		t.Fatalf("first render\ngot  %s\nwant %s", got, want)
	}
	if got := c.S.Topics(); !reflect.DeepEqual(got, []string{"counts"}) {
		t.Fatalf("subscribed to %v", got)
	}

	// a send with a literal argument: a Push step the runtime runs
	if err := c.Click(".add"); err != nil {
		t.Fatal(err)
	}
	evs := f.CallsOf("event")
	if len(evs) != 1 || evs[0].Event != "Add" || evs[0].Session != session || js(evs[0].Args) != `[2]` || js(evs[0].State) != `{"count":0}` {
		t.Fatalf("event: %+v", evs)
	}
	if got, want := c.HTML(), counterPage("", "2", ""); got != want {
		t.Fatalf("after Add\ngot  %s\nwant %s", got, want)
	}

	// a send without arguments: data-vk-on-click names the handler; the
	// reply is the count alone
	before := c.Bytes
	m, err := c.Event(ui.Event{Target: "c1:Inc", Type: "click"})
	if err != nil || m.Type == live.Error || m.Error != "" {
		t.Fatalf("Inc: %+v %v", m, err)
	}
	if evs := f.CallsOf("event"); js(evs[1].Args) != `[]` || js(evs[1].State) != `{"count":2}` {
		t.Fatalf("Inc: %+v", evs[1])
	}
	if len(m.Trees) != 1 || m.Trees[0].ID != "c1" || m.Trees[0].Full {
		t.Fatalf("Inc: trees %+v", m.Trees)
	}
	patch := js(m)
	for _, static := range []string{"<main", "<button", "counter", "push"} {
		if strings.Contains(patch, static) {
			t.Fatalf("the patch sends %q again: %s", static, patch)
		}
	}
	if !strings.Contains(patch, `"3"`) || c.Bytes-before > 80 {
		t.Fatalf("the patch (%d bytes): %s", c.Bytes-before, patch)
	}
	if got, want := c.HTML(), counterPage("", "3", ""); got != want {
		t.Fatalf("after Inc\ngot  %s\nwant %s", got, want)
	}
	if h := c.S.HTML(); h != c.HTML() {
		t.Fatalf("the client holds\n%s\nthe session renders\n%s", c.HTML(), h)
	}

	// a submit: the form's fields, one object, the runtime's own left out
	if err := c.Fire("form.save", ui.Event{Type: "submit", Form: url.Values{"label": {"hi <you>"}, "_vk_form": {"x"}}}); err != nil {
		t.Fatal(err)
	}
	if evs := f.CallsOf("event"); evs[2].Event != "Save" || !reflect.DeepEqual(evs[2].Args, []any{map[string]any{"label": "hi <you>"}}) {
		t.Fatalf("Save: %+v", evs[2])
	}
	if got, want := c.HTML(), counterPage("", "3", "hi &lt;you&gt;"); got != want {
		t.Fatalf("after Save\ngot  %s\nwant %s", got, want)
	}

	// closing the page unmounts it in the host
	c.S.Close()
	if um := f.CallsOf("unmount"); len(um) != 1 || um[0].Session != session || um[0].Component != "Counter" {
		t.Fatalf("unmount: %+v", um)
	}
}

// An event whose handler raises is the event's error reply; the instance
// keeps its state. An event the manifest doesn't declare names no handler.
func TestHostEventErrors(t *testing.T) {
	app, f := hostApp(t)
	c := hostClient(t, app, "/")
	if err := c.Click(".add"); err != nil {
		t.Fatal(err)
	}
	m, err := c.Event(ui.Event{Target: "c1:Fail", Type: "click"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.Error, "the handler raised") {
		t.Fatalf("Fail: %+v", m)
	}
	if got, want := c.HTML(), counterPage("", "2", ""); got != want {
		t.Fatalf("after Fail\ngot  %s\nwant %s", got, want)
	}
	if err := c.Click(".inc"); err != nil {
		t.Fatal(err)
	}
	if evs := f.CallsOf("event"); js(evs[len(evs)-1].State) != `{"count":2}` {
		t.Fatalf("the state after a failed event: %+v", evs[len(evs)-1])
	}
	for _, target := range []string{"c1:Nope", "c1:Render", "c1:LiveSchema", "c1:EventByName", "c1:add"} {
		m, err := c.Event(ui.Event{Target: target, Type: "click"})
		if err != nil {
			t.Fatal(err)
		}
		if m.Type != live.Error {
			t.Fatalf("%s: %+v", target, m)
		}
	}
	if n := len(f.CallsOf("event")); n != 3 {
		t.Fatalf("%d events reached the host", n)
	}
}

// Fields with url bind from the route's path parameter, else the query,
// converted to their kinds, before mount; a parameter that doesn't
// convert is the page's error — 404 for a path parameter, 422 naming the
// query's — and the host is never called.
func TestHostURLBinding(t *testing.T) {
	app, f := hostApp(t)
	c := hostClient(t, app, "/items/42?category=books&flag=true&price=9.5")
	m := f.CallsOf("mount")
	if len(m) != 1 || js(m[0].State) != `{"category":"books","flag":true,"id":42,"price":9.5}` || m[0].URL != "/items/42?category=books&flag=true&price=9.5" {
		t.Fatalf("mount: %+v", m)
	}
	if got, want := c.HTML(), `<article data-vk-id="c1" data-id="42"><button class="toys" data-vk-js-click="[[&#34;push&#34;,{&#34;h&#34;:&#34;c1:SetCategory&#34;,&#34;args&#34;:[&#34;toys&#34;]}]]">toys</button>books true 9.5 /items/42?category=books&amp;flag=true&amp;price=9.5</article>`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	// parameters the URL leaves out are the host's to default
	hostClient(t, app, "/items/7")
	if m := f.CallsOf("mount"); js(m[1].State) != `{"id":7}` {
		t.Fatalf("mount: %+v", m[1])
	}

	for _, tc := range []struct {
		url    string
		status int
		fields map[string]string
	}{
		{"/items/abc", 404, nil},
		{"/items/4.5?flag=yes", 404, nil},
		{"/items/4?flag=maybe&price=cheap", 422, map[string]string{"flag": `"maybe" isn't true or false`, "price": `"cheap" isn't a number`}},
	} {
		f.Reset()
		s, err := app.NewSession(context.Background(), tc.url)
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Render()
		var ue *host.URLError
		if !errors.As(err, &ue) || ue.StatusCode() != tc.status || !reflect.DeepEqual(ue.FieldErrors(), tc.fields) {
			t.Fatalf("%s: %v (%+v)", tc.url, err, ue)
		}
		if msg, ok := live.PublicMessage(err); !ok || tc.status == 404 && msg != "not found" {
			t.Fatalf("%s: public message %q", tc.url, msg)
		}
		if calls := f.Calls(); len(calls) != 0 {
			t.Fatalf("%s: the host was called: %+v", tc.url, calls)
		}
		if _, err := livetest.Join(s, 2); err == nil {
			t.Fatalf("%s: joined", tc.url)
		}
		s.Close()
	}
}

// A query-bound field joins the page's URL state: an event changing it
// patches the address, the other parameters kept; a path-bound field is
// read only.
func TestHostURLState(t *testing.T) {
	app, f := hostApp(t)
	c := hostClient(t, app, "/items/5?category=books&other=1")
	if got := c.S.URLParams(); !reflect.DeepEqual(got, map[string]bool{"category": true, "flag": true, "price": true}) {
		t.Fatalf("URL params %v", got)
	}
	if err := c.Click(".toys"); err != nil {
		t.Fatal(err)
	}
	if evs := f.CallsOf("event"); len(evs) != 1 || !reflect.DeepEqual(evs[0].State, map[string]any{"category": "books", "id": 5.0, "seen": "/items/5?category=books&other=1"}) {
		t.Fatalf("SetCategory: %+v", evs)
	}
	if got := c.URL(); got != "/items/5?category=toys&other=1" {
		t.Fatalf("URL %q", got)
	}
	if got := c.HTML(); !strings.Contains(got, "</button>toys  ") {
		t.Fatalf("got %s", got)
	}
	// the same value again leaves the address alone
	if err := c.Click(".toys"); err != nil {
		t.Fatal(err)
	}
	if got := c.URL(); got != "/items/5?category=toys&other=1" {
		t.Fatalf("URL %q", got)
	}
}

// A topic's message: one info call, the new state rendered.
func TestHostInfo(t *testing.T) {
	app, f := hostApp(t)
	c := hostClient(t, app, "/")
	if err := c.Info("counts", 5); err != nil {
		t.Fatal(err)
	}
	infos := f.CallsOf("info")
	if len(infos) != 1 || infos[0].Topic != "counts" || js(infos[0].Data) != `5` || js(infos[0].State) != `{"count":0}` {
		t.Fatalf("info: %+v", infos)
	}
	if got, want := c.HTML(), counterPage("", "5", ""); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	// a message as raw JSON, as a transport hands one over
	if err := c.Info("counts", json.RawMessage(`2`)); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, `<p class="count">7</p>`) {
		t.Fatalf("got  %s", got)
	}
	// a topic it doesn't subscribe to reaches nothing
	if err := c.Info("feed", 1); err != nil {
		t.Fatal(err)
	}
	if n := len(f.CallsOf("info")); n != 2 {
		t.Fatalf("%d info calls", n)
	}
}

// hostShare delivers a batch to the clients' sessions as a transport
// sharing its renders does, and returns each patch's JSON.
func hostShare(t *testing.T, topic string, msg any, cs ...*livetest.Client) [][]byte {
	t.Helper()
	g := live.NewBroadcastGroup()
	defer g.Close()
	var out [][]byte
	for _, c := range cs {
		p, err := c.S.InfoBatchShared([]live.Delivery{{Topic: topic, Msg: msg}}, g)
		if err != nil {
			t.Fatal(err)
		}
		b := live.Marshal(live.PatchMessage(0, p))
		if err := c.Apply(b); err != nil {
			t.Fatal(err)
		}
		out = append(out, b)
	}
	return out
}

// Sessions of a component whose key is {"const": ""} on one URL render a
// broadcast once: sessions holding one state make one info call (its
// result every one's state), only the first renders; the others take its
// trees, patch alike, and answer their own events afterwards.
func TestHostSharedRenders(t *testing.T) {
	sharing(t)
	verifyOff(t)
	app, f := hostApp(t)
	var cs, ctls []*livetest.Client
	for range 3 {
		cs = append(cs, hostClient(t, app, "/"))
		ctls = append(ctls, hostClient(t, app, "/"))
	}
	deliver := func(n int, alone ...int) {
		t.Helper()
		for _, c := range ctls {
			if err := c.Info("counts", n); err != nil {
				t.Fatal(err)
			}
		}
		f.Reset()
		before := renders(cs...)
		ps := hostShare(t, "counts", n, cs...)
		after := renders(cs...)
		for i := range cs {
			own := i == 0
			for _, a := range alone {
				own = own || a == i
			}
			if (after[i] != before[i]) != own {
				t.Fatalf("renders %v → %v", before, after)
			}
			if !own && string(ps[i]) != string(ps[0]) {
				t.Fatalf("patches\n%s\n%s", ps[0], ps[i])
			}
			samePages(t, "batch", ctls[i], cs[i])
		}
		// one call per state among the sessions: those alone hold their own
		if n := len(f.CallsOf("info")); n != 1+len(alone) {
			t.Fatalf("%d info calls for %d sessions, %d of them alone", n, len(cs), len(alone))
		}
	}
	deliver(4)
	if !strings.Contains(cs[2].HTML(), `<p class="count">4</p>`) {
		t.Fatalf("%s", cs[2].HTML())
	}
	// a session behind the shared render answers its own event: its host
	// state is its own
	for _, c := range []*livetest.Client{cs[1], ctls[1]} {
		if err := c.Click(".inc"); err != nil {
			t.Fatal(err)
		}
	}
	samePages(t, "inc", ctls[1], cs[1])
	if !strings.Contains(cs[1].HTML(), `<p class="count">5</p>`) || !strings.Contains(cs[2].HTML(), `<p class="count">4</p>`) {
		t.Fatalf("%s\n%s", cs[1].HTML(), cs[2].HTML())
	}
	// session 1's count is its own now: its tree before the batch isn't
	// the rendering session's, so it renders the batch itself
	deliver(10, 1)
	samePages(t, "after", ctls[0], cs[0])
}

// With Verify on (go test's default), each session of a shared batch
// renders on its own and checks the group's render: a key the IR keeps
// its promise for passes.
func TestHostSharedRendersVerified(t *testing.T) {
	sharing(t)
	if !live.Verify {
		t.Skip("verify is off")
	}
	app, _ := hostApp(t)
	a, b := hostClient(t, app, "/feed/r"), hostClient(t, app, "/feed/r")
	hostShare(t, "feed", map[string]any{"op": "add", "id": 1, "text": "x", "tags": []any{"t"}}, a, b)
	samePages(t, "verified", a, b)
}

// The feed: a loop keyed by id — a rotate moves an item, rendering
// nothing of it again — a nested loop, a send whose argument is the
// item's id, and a key read from the state ({"path": ["room"]}): sessions
// of one room share, another room's render on their own.
func TestHostFeed(t *testing.T) {
	sharing(t)
	verifyOff(t)
	app, f := hostApp(t)
	a1, a2 := hostClient(t, app, "/feed/a"), hostClient(t, app, "/feed/a")
	b := hostClient(t, app, "/feed/b")
	add := func(id int, text string, tags ...string) {
		t.Helper()
		before := renders(a1, a2, b)
		hostShare(t, "feed", map[string]any{"op": "add", "id": id, "text": text, "tags": tags}, a1, a2, b)
		after := renders(a1, a2, b)
		if after[0] == before[0] || after[1] != before[1] || after[2] == before[2] {
			t.Fatalf("renders %v → %v: room a shares, room b renders its own", before, after)
		}
		samePages(t, "add", a1, a2)
	}
	add(1, "one", "x", "y")
	add(2, "two")
	add(3, "three", "z")
	want := `<section data-vk-id="c1" class="feed"><h2>a</h2><ul>` +
		`<li class="item"><span>one</span><i>x</i><i>y</i><button class="rm" data-vk-js-click="[[&#34;push&#34;,{&#34;h&#34;:&#34;c1:Remove&#34;,&#34;args&#34;:[1]}]]">x</button></li>` +
		`<li class="item"><span>two</span><button class="rm" data-vk-js-click="[[&#34;push&#34;,{&#34;h&#34;:&#34;c1:Remove&#34;,&#34;args&#34;:[2]}]]">x</button></li>` +
		`<li class="item"><span>three</span><i>z</i><button class="rm" data-vk-js-click="[[&#34;push&#34;,{&#34;h&#34;:&#34;c1:Remove&#34;,&#34;args&#34;:[3]}]]">x</button></li>` +
		`</ul></section>`
	if got := a1.HTML(); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}

	// a rotate moves the first item: a move in the patch, no markup
	ps := hostShare(t, "feed", map[string]any{"op": "rotate"}, a1, a2, b)
	if p := string(ps[0]); !strings.Contains(p, `"m":`) || strings.Contains(p, "<li") || strings.Contains(p, "one") {
		t.Fatalf("rotate: %s", p)
	}
	samePages(t, "rotate", a1, a2)
	if got := a1.HTML(); strings.Index(got, "one") < strings.Index(got, "three") {
		t.Fatalf("rotate: %s", got)
	}

	// the remove button of "two", now first: its id, as the host sees it
	if err := a2.Click(".rm"); err != nil {
		t.Fatal(err)
	}
	evs := f.CallsOf("event")
	if len(evs) != 1 || evs[0].Event != "Remove" || js(evs[0].Args) != `[2]` {
		t.Fatalf("remove: %+v", evs)
	}
	if got := a2.HTML(); strings.Contains(got, "two") || !strings.Contains(got, "three") {
		t.Fatalf("remove: %s", got)
	}
	if strings.Contains(a1.HTML(), "two") == false {
		t.Fatal("an event of one session changed another's page")
	}
}

// A component without a key never shares a render: its sessions' keys
// differ, so each renders its own.
func TestHostUnkeyedNeverShares(t *testing.T) {
	app, _ := hostApp(t)
	sa := hostClient(t, app, "/items/1")
	sb := hostClient(t, app, "/items/1")
	ka := sa.S.Component("c1:x").(live.BroadcastKeyer).BroadcastKey()
	kb := sb.S.Component("c1:x").(live.BroadcastKeyer).BroadcastKey()
	if ka == kb {
		t.Fatalf("unkeyed sessions share key %q", ka)
	}
	ctr := app.Component("Counter")
	if x, y := host.New(ctr, app.Bridge).BroadcastKey(), host.New(ctr, app.Bridge).BroadcastKey(); x != y || x != "Counter\x00" {
		t.Fatalf("const keys %q %q", x, y)
	}
}

// FuzzHostFeed runs a feed through adds (ids repeating: a list whose keys
// aren't unique pairs by position), rotates and removes, the client
// applying each patch: what it holds is always the session's render.
func FuzzHostFeed(f *testing.F) {
	f.Add([]byte{0, 4, 8, 1, 2, 12, 1, 6})
	f.Add([]byte{0, 0, 0, 1, 1, 2, 2})
	f.Fuzz(func(t *testing.T, ops []byte) {
		if len(ops) > 64 {
			ops = ops[:64]
		}
		app, _ := hostApp(t)
		c := hostClient(t, app, "/feed/f")
		for i, b := range ops {
			id := int(b>>2) % 6
			switch b % 3 {
			case 0:
				tags := []any{}
				for j := range int(b>>5) % 3 {
					tags = append(tags, string(rune('a'+j+i%3)))
				}
				if err := c.Info("feed", map[string]any{"op": "add", "id": id, "text": strings.Repeat("x", i%4), "tags": tags}); err != nil {
					t.Fatal(err)
				}
			case 1:
				if err := c.Info("feed", map[string]any{"op": "rotate"}); err != nil {
					t.Fatal(err)
				}
			case 2:
				m, err := c.Event(ui.Event{Target: "c1:Remove", Type: "click", Args: []json.RawMessage{json.RawMessage(js(id))}})
				if err != nil || m.Type == live.Error {
					t.Fatalf("remove %d: %+v %v", id, m, err)
				}
			}
			if h := c.S.HTML(); h != c.HTML() {
				t.Fatalf("op %d (%d): the client holds\n%s\nthe session renders\n%s", i, b, c.HTML(), h)
			}
		}
	})
}
