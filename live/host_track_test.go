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
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// Change tracking of host components (live/host/track.go): a node kept by
// the versions of the fields it reads, a loop's items kept by identity, a
// host answering with a delta, a large value held once per process.

const trackManifest = `{
  "v": 0, "name": "app",
  "routes": [{"path": "/", "component": "Table"}],
  "components": [{
    "name": "Table",
    "ir": {
      "s": ["<div><h1", ">Table ", "</h1><table>", "</table><p>", "</p></div>"],
      "d": [
        {"t": "send", "event": "Retitle"},
        {"t": "v", "p": ["title"], "esc": "text"},
        {"t": "for", "over": ["rows"], "as": "r", "key": ["id"], "deps": ["rows"], "bdeps": [],
         "tree": {"s": ["<tr><td>", "</td><td>", "</td><td><button", ">+</button></td></tr>"],
                  "d": [{"t": "v", "p": ["r", "id"], "esc": "text"}, {"t": "v", "p": ["r", "v"], "esc": "text"},
                        {"t": "send", "event": "Bump", "args": [{"p": ["r", "id"]}]}]}},
        {"t": "if", "c": ["note"], "deps": ["note"],
         "then": {"s": ["<b>", "</b>"], "d": [{"t": "v", "p": ["note"], "esc": "text"}]}, "else": null}
      ]
    },
    "state": {"title": {"kind": "int"}, "rows": {"kind": "any"}, "note": {"kind": "string"}},
    "events": ["Retitle", "Bump", "Note"]
  }]
}`

// tableHost is the host of the Table component: rows it keeps itself, which
// it answers with in full or as a delta.
type tableHost struct {
	delta bool
	n     int
	mu    sync.Mutex
	rev   uint64
	revs  []uint64 // the revisions its calls carried
	wrote [][]string
	seen  int
}

func (b *tableHost) rows() []any {
	rows := make([]any, b.n)
	for i := range rows {
		rows[i] = map[string]any{"id": float64(i), "v": float64(0)}
	}
	return rows
}

func (b *tableHost) Mount(_ context.Context, req host.MountRequest) (host.MountResult, error) {
	b.rev++
	return host.MountResult{State: map[string]any{"title": float64(0), "rows": b.rows(), "note": ""}, Rev: b.rev, Owned: true}, nil
}

func (b *tableHost) Event(_ context.Context, req host.EventRequest) (host.StateResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.revs = append(b.revs, req.Rev)
	b.wrote = append(b.wrote, req.Wrote)
	b.rev++
	st := req.State
	switch req.Event {
	case "Retitle":
		title := st["title"].(float64) + 1
		if b.delta && req.Rev != 0 {
			return host.StateResult{State: map[string]any{"title": title}, Changed: []string{"title"}, Rev: b.rev, Owned: true}, nil
		}
		return host.StateResult{State: map[string]any{"title": title, "rows": st["rows"], "note": st["note"]}, Rev: b.rev}, nil
	case "Note":
		note := fmt.Sprint(req.Args[0])
		return host.StateResult{State: map[string]any{"title": st["title"], "rows": st["rows"], "note": note}, Rev: b.rev}, nil
	case "Bump":
		id := int(req.Args[0].(float64))
		old := st["rows"].([]any)
		rows := make([]any, len(old))
		for i, r := range old {
			m := r.(map[string]any)
			c := map[string]any{"id": m["id"], "v": m["v"]}
			if i == id {
				c["v"] = m["v"].(float64) + 1
			}
			rows[i] = c
		}
		if b.delta && req.Rev != 0 {
			return host.StateResult{State: map[string]any{"rows": rows}, Changed: []string{"rows"}, Rev: b.rev, Owned: true}, nil
		}
		return host.StateResult{State: map[string]any{"title": st["title"], "rows": rows, "note": st["note"]}, Rev: b.rev}, nil
	}
	return host.StateResult{}, &host.Error{Code: "unknown_event", Message: req.Event}
}

func (b *tableHost) Info(context.Context, host.InfoRequest) (host.StateResult, error) {
	return host.StateResult{}, &host.Error{Code: "no_info", Message: "no info"}
}

func (b *tableHost) Unmount(context.Context, host.UnmountRequest) error { return nil }

func trackClient(t *testing.T, b *tableHost) (*livetest.Client, *live.Session) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(trackManifest))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, b)
	if err != nil {
		t.Fatal(err)
	}
	s, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

func trackClick(t *testing.T, c *livetest.Client, target string, args ...string) live.ServerMessage {
	t.Helper()
	ev := ui.Event{Target: target, Type: "click"}
	for _, a := range args {
		ev.Args = append(ev.Args, []byte(a))
	}
	m, err := c.Event(ev)
	if err != nil || m.Error != "" {
		t.Fatalf("%s: %+v %v", target, m, err)
	}
	return m
}

func TestHostTrackKeepsFrames(t *testing.T) {
	for _, delta := range []bool{false, true} {
		t.Run(fmt.Sprint("delta=", delta), func(t *testing.T) {
			b := &tableHost{n: 150, delta: delta}
			c, _ := trackClient(t, b)
			if h := c.HTML(); !strings.Contains(h, `<tr data-vk-key="7"><td>7</td><td>0</td><td><button data-vk-on-click="c1:Bump:7">`) {
				t.Fatalf("first render: %s", h)
			}
			// the title: the loop and the branch keep their frames (and the session,
			// verifying, renders them anyway and compares)
			m := trackClick(t, c, "c1:Retitle")
			if !strings.Contains(c.HTML(), "<h1 data-vk-on-click=\"c1:Retitle\">Table 1</h1>") {
				t.Fatalf("title: %s", c.HTML())
			}
			if n := len(js(m)); n > 120 {
				t.Fatalf("the title's patch is %d bytes: %s", n, js(m))
			}
			// a cell: the one item renders again, the others keep their frames
			m = trackClick(t, c, "c1:Bump:7")
			if !strings.Contains(c.HTML(), `<tr data-vk-key="7"><td>7</td><td>1</td>`) || !strings.Contains(c.HTML(), `<tr data-vk-key="8"><td>8</td><td>0</td>`) {
				t.Fatalf("cell: %s", c.HTML())
			}
			if n := len(js(m)); n > 160 {
				t.Fatalf("the cell's patch is %d bytes: %s", n, js(m))
			}
			// a revision comes back to the host while the engine holds what it gave
			b.mu.Lock()
			defer b.mu.Unlock()
			if len(b.revs) != 2 || b.revs[0] == 0 || b.revs[1] != b.revs[0]+1 {
				t.Fatalf("revisions the host's calls carried: %v", b.revs)
			}
		})
	}
}

// A click on the title renders no row: what a page of many rows costs
// beside one of few.
func TestHostTrackCost(t *testing.T) {
	old := live.Verify
	live.Verify = false
	defer func() { live.Verify = old }()
	cost := func(rows int, event string, arg string) float64 {
		b := &tableHost{n: rows, delta: true}
		c, _ := trackClient(t, b)
		var args []string
		if arg != "" {
			args = []string{arg}
		}
		return testing.AllocsPerRun(20, func() { trackClick(t, c, event, args...) })
	}
	small, big := cost(10, "c1:Retitle", ""), cost(1000, "c1:Retitle", "")
	if big > small*1.5+20 {
		t.Fatalf("a click on the title costs %.0f allocations with 10 rows and %.0f with 1000", small, big)
	}
	cell := cost(1000, "c1:Bump", "7")
	t.Logf("allocs: title %.0f (10 rows) %.0f (1000 rows), cell %.0f (1000 rows)", small, big, cell)
	if cell > 12000 {
		t.Fatalf("a click on a cell renders every row again: %.0f allocations", cell)
	}
}

// The engine writes a field itself (a bound input, a URL) and says so: the
// host reads that field again, the others from what it kept.
func TestHostTrackWrote(t *testing.T) {
	b := &tableHost{n: 3, delta: true}
	c, _ := trackClient(t, b)
	trackClick(t, c, "c1:Retitle")
	trackClick(t, c, "c1:Retitle")
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.wrote) != 2 || len(b.wrote[0]) != 0 {
		t.Fatalf("wrote: %v", b.wrote)
	}
}

// Many pages showing one large value hold it once; the table drains when
// they close.
func TestHostStateStore(t *testing.T) {
	m, err := host.DecodeManifest([]byte(trackManifest))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, &tableHost{n: 100})
	if err != nil {
		t.Fatal(err)
	}
	before := host.StateStats()
	var ss []*live.Session
	for i := 0; i < 5; i++ {
		s, err := app.NewSession(context.Background(), "/")
		if err != nil {
			t.Fatal(err)
		}
		ss = append(ss, s)
		if _, err := livetest.Join(s, 2); err != nil {
			t.Fatal(err)
		}
	}
	got := host.StateStats()
	if got.Values != before.Values+1 || got.Refs != before.Refs+5 {
		t.Fatalf("5 pages of one list: table %+v, was %+v", got, before)
	}
	for _, s := range ss {
		s.Close()
	}
	if after := host.StateStats(); after != before {
		t.Fatalf("closed: table %+v, was %+v", after, before)
	}
}

// sleepBridge is tableHost told when a page sleeps.
type sleepBridge struct {
	*tableHost
	slept []string
}

func (b *sleepBridge) Sleep(req host.UnmountRequest) { b.slept = append(b.slept, req.Session) }

// A page put to sleep lets go of the state it held in the table and tells
// the host, which drops what it kept; woken, it holds the values again and
// its next call carries no revision, so the host reads the state.
func TestHostTrackSleep(t *testing.T) {
	b := &sleepBridge{tableHost: &tableHost{n: 100, delta: true}}
	m, err := host.DecodeManifest([]byte(trackManifest))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, b)
	if err != nil {
		t.Fatal(err)
	}
	before := host.StateStats()
	s, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	trackClick(t, c, "c1:Retitle")
	if got := host.StateStats(); got.Values != before.Values+1 {
		t.Fatalf("awake: %+v, was %+v", got, before)
	}
	h, err := s.Hibernate()
	if err != nil {
		t.Skipf("the page stays awake: %v", err)
	}
	if len(b.slept) != 1 {
		t.Fatalf("the host was told %v", b.slept)
	}
	if got := host.StateStats(); got != before {
		t.Fatalf("asleep: the table holds %+v, was %+v", got, before)
	}
	w, err := live.Wake(h, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := host.StateStats(); got.Values != before.Values+1 {
		t.Fatalf("woken: %+v, was %+v", got, before)
	}
	wc, err := livetest.Join(w, 2)
	if err != nil {
		t.Skipf("join after wake: %v", err)
	}
	trackClick(t, wc, "c1:Retitle")
	b.mu.Lock()
	last := b.revs[len(b.revs)-1]
	b.mu.Unlock()
	if last != 0 {
		t.Fatalf("a woken page's first call carries revision %d", last)
	}
	w.Close()
	if got := host.StateStats(); got != before {
		t.Fatalf("closed: %+v, was %+v", got, before)
	}
}

const letManifest = `{
  "v": 0, "name": "app",
  "routes": [{"path": "/", "component": "L"}],
  "components": [{
    "name": "L",
    "ir": {
      "s": ["<div", ">", "", "</div>"],
      "d": [
        {"t": "send", "event": "Up"},
        {"t": "let", "name": "n", "x": {"op": "+", "args": [{"p": ["m"]}, {"lit": 1}]}},
        {"t": "if", "c": ["n"], "deps": ["n"], "then": {"s": ["<b>", "</b>"], "d": [{"t": "v", "p": ["n"], "esc": "text"}]}, "else": null}
      ]
    },
    "state": {"m": {"kind": "int"}, "n": {"kind": "int"}},
    "events": ["Up"]
  }]
}`

type letHost struct{ tableHost }

func (b *letHost) Mount(context.Context, host.MountRequest) (host.MountResult, error) {
	return host.MountResult{State: map[string]any{"m": float64(0), "n": float64(0)}}, nil
}

func (b *letHost) Event(_ context.Context, req host.EventRequest) (host.StateResult, error) {
	return host.StateResult{State: map[string]any{"m": req.State["m"].(float64) + 1, "n": float64(0)}}, nil
}

// A node reading a name a let binds, which a state field of the same name
// doesn't change, isn't kept by that field's version.
func TestHostTrackLetShadowsField(t *testing.T) {
	m, err := host.DecodeManifest([]byte(letManifest))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, &letHost{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	for want := 2; want <= 4; want++ {
		trackClick(t, c, "c1:Up")
		if h := c.HTML(); !strings.Contains(h, fmt.Sprintf("<b>%d</b>", want)) {
			t.Fatalf("after %d clicks: %s", want-1, h)
		}
	}
}
