package live_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// One info call per broadcast group (vuka-lang/web#159): the sessions of
// a keyed host component holding one state make one call for a shared
// batch, and every one of them takes its result.

// groupApp is the test app whose counter fails a message "boom" and
// subscribes, from every result, to "counts" and a topic named after its
// count.
func groupApp(t *testing.T) (*host.App, *hosttest.Fake) {
	t.Helper()
	bs := hosttest.Behaviors()
	c := bs["Counter"]
	info := c.Info
	c.Info = func(st map[string]any, topic string, data any) (map[string]any, error) {
		if data == "boom" {
			return nil, errors.New("the info raised")
		}
		return info(st, topic, data)
	}
	c.Topics = func(st map[string]any) []string {
		return []string{"counts", fmt.Sprintf("n:%d", hosttest.Num(st["count"]))}
	}
	bs["Counter"] = c
	f := hosttest.NewFake(bs)
	app, err := host.NewApp(hosttest.App(), f)
	if err != nil {
		t.Fatal(err)
	}
	return app, f
}

func states(t *testing.T, cs ...*livetest.Client) []string {
	t.Helper()
	var out []string
	for _, c := range cs {
		out = append(out, js(c.S.Component("c1:x").(*host.HostComponent).State()))
	}
	return out
}

// The state is in the group's key: sessions holding one state are one
// group, and a field no render shows (a label saved empty: the IR's if
// is false for it as for none) puts a session in another.
func TestHostStateInGroupKey(t *testing.T) {
	sharing(t)
	app, _ := hostApp(t)
	a, b := hostClient(t, app, "/"), hostClient(t, app, "/")
	ga, ka, oka := live.BroadcastKeyOf(a.S)
	gb, kb, okb := live.BroadcastKeyOf(b.S)
	if !oka || !okb || ga != gb || ka != kb {
		t.Fatalf("one state, groups %q (%v) and %q (%v)", ga, oka, gb, okb)
	}
	if err := b.Fire("form.save", ui.Event{Type: "submit", Form: url.Values{"label": {""}}}); err != nil {
		t.Fatal(err)
	}
	if a.HTML() != b.HTML() {
		t.Fatalf("the label shows:\n%s\n%s", a.HTML(), b.HTML())
	}
	ga, ka, _ = live.BroadcastKeyOf(a.S)
	gb, kb, okb = live.BroadcastKeyOf(b.S)
	if !okb || ga == gb || ka != kb {
		t.Fatalf("an unshown field apart: groups %q and %q, keys %q and %q", ga, gb, ka, kb)
	}
}

// N sessions of one key and one state: one info call per batch, each
// session's state its result, the result's topics every session's.
func TestHostInfoOncePerGroup(t *testing.T) {
	app, f := groupApp(t)
	var cs []*livetest.Client
	for range 4 {
		cs = append(cs, hostClient(t, app, "/"))
	}
	for i, n := range []int{5, 3} {
		f.Reset()
		hostShare(t, "counts", n, cs...)
		infos := f.CallsOf("info")
		if len(infos) != 1 {
			t.Fatalf("batch %d: %d info calls for %d sessions", i, len(infos), len(cs))
		}
		st := states(t, cs...)
		for j, s := range st {
			if s != st[0] {
				t.Fatalf("batch %d: session %d holds %s, session 0 %s", i, j, s, st[0])
			}
			if !strings.Contains(cs[j].HTML(), fmt.Sprintf(`<p class="count">%d</p>`, []int{5, 8}[i])) {
				t.Fatalf("batch %d: session %d shows %s", i, j, cs[j].HTML())
			}
			if got, want := cs[j].S.Topics(), []string{"counts", fmt.Sprintf("n:%d", []int{5, 8}[i])}; !reflect.DeepEqual(got, want) {
				t.Fatalf("batch %d: session %d subscribes to %v, want %v", i, j, got, want)
			}
		}
	}
	// the topic the result added reaches every session
	f.Reset()
	hostShare(t, "n:8", 1, cs...)
	if n := len(f.CallsOf("info")); n != 1 || !strings.Contains(cs[3].HTML(), `<p class="count">9</p>`) {
		t.Fatalf("n:8: %d info calls, %s", n, cs[3].HTML())
	}
}

// A session holding another state, in a field no render shows, is another
// group: its own call, given its own state.
func TestHostInfoGroupsByState(t *testing.T) {
	app, f := groupApp(t)
	a1, a2 := hostClient(t, app, "/"), hostClient(t, app, "/")
	b := hostClient(t, app, "/")
	if err := b.Fire("form.save", ui.Event{Type: "submit", Form: url.Values{"label": {""}}}); err != nil {
		t.Fatal(err)
	}
	f.Reset()
	hostShare(t, "counts", 2, a1, b, a2)
	infos := f.CallsOf("info")
	if len(infos) != 2 || js(infos[0].State) != `{"count":0}` || js(infos[1].State) != `{"count":0,"label":""}` {
		t.Fatalf("info: %+v", infos)
	}
	if st := states(t, a1, a2, b); st[0] != st[1] || st[2] != `{"count":2,"label":""}` {
		t.Fatalf("states %v", st)
	}
}

// A component without a key makes its own calls: its sessions are never
// one group.
func TestHostInfoUnkeyedOwnCalls(t *testing.T) {
	bs := hosttest.Behaviors()
	it := bs["Item"]
	it.Mount = func(st map[string]any, _ string) (map[string]any, []string, error) { return st, []string{"items"}, nil }
	it.Info = func(st map[string]any, _ string, data any) (map[string]any, error) {
		st["seen"] = data
		return st, nil
	}
	bs["Item"] = it
	f := hosttest.NewFake(bs)
	app, err := host.NewApp(hosttest.App(), f)
	if err != nil {
		t.Fatal(err)
	}
	cs := []*livetest.Client{hostClient(t, app, "/items/1"), hostClient(t, app, "/items/1"), hostClient(t, app, "/items/1")}
	f.Reset()
	hostShare(t, "items", "x", cs...)
	infos := f.CallsOf("info")
	if len(infos) != 3 || infos[0].Session == infos[1].Session {
		t.Fatalf("info: %+v", infos)
	}
}

// A failing call fails every taker's delivery, each keeping its state, as
// its own failing call would.
func TestHostInfoGroupError(t *testing.T) {
	app, f := groupApp(t)
	cs := []*livetest.Client{hostClient(t, app, "/"), hostClient(t, app, "/"), hostClient(t, app, "/")}
	hostShare(t, "counts", 4, cs...)
	before := states(t, cs...)
	f.Reset()
	ps := hostShare(t, "counts", "boom", cs...)
	if n := len(f.CallsOf("info")); n != 1 {
		t.Fatalf("%d info calls", n)
	}
	for i, p := range ps {
		if !strings.Contains(string(p), "the info raised") {
			t.Fatalf("session %d: %s", i, p)
		}
	}
	if after := states(t, cs...); !reflect.DeepEqual(after, before) {
		t.Fatalf("states %v → %v", before, after)
	}
	for _, c := range cs {
		if !strings.Contains(c.HTML(), `<p class="count">4</p>`) || !reflect.DeepEqual(c.S.Topics(), []string{"counts", "n:4"}) {
			t.Fatalf("%s %v", c.HTML(), c.S.Topics())
		}
	}
}

// The group's sessions taking a batch at once — as a transport's
// connections do, each on its own goroutine — make one call, whichever
// gets there first; a protocol-1 session (no trees: it shares no render)
// shares the call too.
func TestHostInfoGroupConcurrent(t *testing.T) {
	app, f := groupApp(t)
	var cs []*livetest.Client
	for i := range 8 {
		v := 2
		if i%2 == 1 {
			v = 1
		}
		s, err := app.NewSession(context.Background(), "/")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		c, err := livetest.Join(s, v)
		if err != nil {
			t.Fatal(err)
		}
		cs = append(cs, c)
	}
	for round, n := range []int{1, 2, 3} {
		f.Reset()
		g := live.NewBroadcastGroup()
		var wg sync.WaitGroup
		errs := make([]error, len(cs))
		for i, c := range cs {
			wg.Go(func() {
				p, err := c.S.InfoBatchShared([]live.Delivery{{Topic: "counts", Msg: n}}, g)
				if err == nil {
					err = c.Apply(live.Marshal(live.PatchMessage(0, p)))
				}
				errs[i] = err
			})
		}
		wg.Wait()
		g.Close()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
		if k := len(f.CallsOf("info")); k != 1 {
			t.Fatalf("round %d: %d info calls", round, k)
		}
		want := []int{1, 3, 6}[round]
		for i, c := range cs {
			if !strings.Contains(c.HTML(), fmt.Sprintf(`<p class="count">%d</p>`, want)) || c.S.HTML() != c.HTML() {
				t.Fatalf("round %d: session %d holds %s, renders %s", round, i, c.HTML(), c.S.HTML())
			}
		}
	}
}

// Outside a shared batch GroupCall is the call itself.
func TestGroupCallAlone(t *testing.T) {
	n := 0
	for range 2 {
		v, err := live.GroupCall(context.Background(), 1, func(context.Context) (any, error) { n++; return n, nil })
		if err != nil || v != n {
			t.Fatal(v, err)
		}
	}
	if n != 2 {
		t.Fatalf("%d calls", n)
	}
}

// A call whose session's ctx ended before it returned (its connection
// went) is no one else's: the next session makes it, and the rest take
// that one's result.
func TestHostInfoGroupCallerGone(t *testing.T) {
	app, f := groupApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	s, err := app.NewSession(ctx, "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	gone, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	cs := []*livetest.Client{hostClient(t, app, "/"), hostClient(t, app, "/")}
	cancel()
	f.Reset()
	g := live.NewBroadcastGroup()
	defer g.Close()
	for _, c := range append([]*livetest.Client{gone}, cs...) {
		if _, err := c.S.InfoBatchShared([]live.Delivery{{Topic: "counts", Msg: 3}}, g); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(f.CallsOf("info")); n != 2 {
		t.Fatalf("%d info calls, want the gone session's and one for the others", n)
	}
	if st := states(t, cs...); st[0] != st[1] || st[0] != `{"count":3}` {
		t.Fatalf("states %v", st)
	}
}
