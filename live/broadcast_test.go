package live_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// Wall is a page sharing its broadcast renders by Key: a list of rows,
// each a Row component, a button per item whose handler is a closure over
// the item (numbered by position: a reorder changes what each number
// names), and what the visitor picked.
type Wall struct {
	ui.Live
	Key    string
	Prefix string // what Update puts before a set item's text: a prop no tree shows
	items  []string
	secret string // the session's (secretKey), shown only for an item "reveal": a key leaving it out breaks its promise
	picked string
	extra  bool
}

// secretKey is the context key of the session's secret, which its Wall
// shows for an item "reveal".
type secretKey struct{}

type wallMsg struct {
	Op   string // set, rotate, append
	I    int
	Text string
}

func (b *Wall) LiveSchema(l *ui.LiveSchema) { l.Mount(b.mount) }
func (b *Wall) mount(ctx context.Context) error {
	b.items = []string{"a", "b", "c"}
	b.secret, _ = ctx.Value(secretKey{}).(string)
	b.Subscribe("board")
	return nil
}
func (b *Wall) BroadcastKey() string { return b.Key }
func (b *Wall) Toggle()              { b.extra = !b.extra }

func (b *Wall) Update(m wallMsg) {
	switch m.Op {
	case "set":
		b.items[m.I] = b.Prefix + m.Text
	case "rotate":
		b.items = append(b.items[1:], b.items[0])
	case "append":
		b.items = append(b.items, m.Text)
	}
}

func (b *Wall) Render() ui.Node {
	var rows, picks []ui.Node
	for i, it := range b.items {
		rows = append(rows, ui.Component("row", i, &Row{Text: it}))
		picks = append(picks, ui.El("button", []ui.Attr{a("class", "pick"), a("onClick", ui.On(func() { b.picked = it }))}, ui.Text(it)))
		if it == "reveal" {
			picks = append(picks, ui.El("i", nil, ui.Text(b.secret)))
		}
	}
	var extra ui.Node
	if b.extra {
		extra = ui.Component("extra", nil, &Row{Text: "extra"})
	}
	return ui.El("main", nil,
		ui.El("ul", nil, rows...),
		ui.El("nav", nil, picks...),
		ui.El("p", []ui.Attr{a("class", "picked")}, ui.Text(b.picked)),
		ui.El("button", []ui.Attr{a("class", "toggle"), a("onClick", ui.On(b.Toggle))}, ui.Text("toggle")),
		extra)
}

// Row is a row of the board, with a count of its own.
type Row struct {
	ui.Live
	Text string
	n    int
}

func (r *Row) Inc() { r.n++ }
func (r *Row) Render() ui.Node {
	return ui.El("li", nil, ui.Text(r.Text), ui.Text(" "), ui.Child(r.n),
		ui.El("button", []ui.Attr{a("class", "inc"), a("onClick", ui.On(r.Inc))}, ui.Text("+")))
}

// Note is a page taking the wall's broadcasts without a key: it never
// shares.
type Note struct {
	ui.Live
	text string
}

func (n *Note) LiveSchema(l *ui.LiveSchema) { l.Mount(n.mount) }
func (n *Note) mount(context.Context) error { n.Subscribe("board"); return nil }
func (n *Note) Update(m wallMsg)            { n.text = m.Text }
func (n *Note) Render() ui.Node             { return ui.El("p", nil, ui.Text(n.text)) }

func wallPage(b ui.Stateful) func(context.Context) ui.Node {
	return func(context.Context) ui.Node {
		return ui.El("div", nil, ui.Text("layout"), ui.Component("page", nil, b))
	}
}

func wallClient(t *testing.T, b ui.Stateful) *livetest.Client {
	t.Helper()
	return wallClientCtx(t, context.Background(), b)
}

func wallClientCtx(t *testing.T, ctx context.Context, b ui.Stateful) *livetest.Client {
	t.Helper()
	s := live.NewSession(ctx, wallPage(b))
	t.Cleanup(s.Close)
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// sharing skips a test of shared broadcast renders where sessions render
// on their own: without the tree store (VUKA_LIVE_SHARE=off) or frames
// (VUKA_LIVE_WHOLE=1).
func sharing(t *testing.T) {
	if !live.ShareTrees || live.WholeTrees() {
		t.Skip("broadcast renders are shared only between sessions storing their trees")
	}
}

// verifyOff runs the test as production does: Verify renders each session
// on its own, to check the group's render.
func verifyOff(t *testing.T) {
	v := live.Verify
	live.Verify = false
	t.Cleanup(func() { live.Verify = v })
}

// shareBatch delivers msg to the clients' sessions as a transport sharing
// the batch's renders does: one group, each session's patch applied to its
// client. It returns each patch's JSON.
func shareBatch(t *testing.T, msg wallMsg, cs ...*livetest.Client) [][]byte {
	t.Helper()
	g := live.NewBroadcastGroup()
	defer g.Close()
	var out [][]byte
	for _, c := range cs {
		p, err := c.S.InfoBatchShared([]live.Delivery{{Topic: "board", Msg: msg}}, g)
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

// clickNth clicks the n-th element sel names on the client's page.
func clickNth(t *testing.T, c *livetest.Client, class string, n int) {
	t.Helper()
	var targets []string
	for _, m := range strings.Split(c.HTML(), `class="`+class+`"`)[1:] {
		_, rest, _ := strings.Cut(m, `data-vk-on-click="`)
		target, _, _ := strings.Cut(rest, `"`)
		targets = append(targets, target)
	}
	if n >= len(targets) {
		t.Fatalf("no %s %d in %s", class, n, c.HTML())
	}
	if m, err := c.Event(ui.Event{Target: targets[n], Type: "click"}); err != nil || m.Type == live.Error {
		t.Fatalf("click %s %d: %+v %v", class, n, m, err)
	}
}

// samePages fails unless each client's page is the control's, and the server's
// own render of it.
func samePages(t *testing.T, step string, control *livetest.Client, cs ...*livetest.Client) {
	t.Helper()
	for i, c := range cs {
		if c.HTML() != control.HTML() {
			t.Fatalf("%s: client %d holds\n%s\nwant\n%s", step, i, c.HTML(), control.HTML())
		}
		if h := c.S.HTML(); h != c.HTML() {
			t.Fatalf("%s: client %d holds\n%s\nits session renders\n%s", step, i, c.HTML(), h)
		}
	}
}

func renders(cs ...*livetest.Client) []int {
	var n []int
	for _, c := range cs {
		n = append(n, live.Renders(c.S))
	}
	return n
}

// Sessions of one key render a batch once: the others' patches are the
// rendering one's to the byte, they render nothing, and their events
// afterwards — a handler numbered by position after a reorder, a row's own
// — leave each page as the same events leave a session that rendered every
// batch (its control). A session whose own events changed what the next
// batch changes renders that batch itself; the others diff the trees
// against their own shadows, each patch encoded for its own connection (the
// markup it keeps by reference: alike only while their histories are).
func TestBroadcastSharedRendersOnce(t *testing.T) {
	sharing(t)
	verifyOff(t)
	var as, ctls []*livetest.Client
	for range 3 {
		as = append(as, wallClient(t, &Wall{Key: "k"}))
		ctls = append(ctls, wallClient(t, &Wall{Key: "k"}))
	}
	deliver := func(m wallMsg, alike bool, alone ...bool) {
		t.Helper()
		for _, c := range ctls {
			if err := c.Info("board", m); err != nil {
				t.Fatal(err)
			}
		}
		before := renders(as...)
		ps := shareBatch(t, m, as...)
		after := renders(as...)
		for i := range as {
			own := i == 0 || i < len(alone) && alone[i]
			if (after[i] != before[i]) != own {
				t.Fatalf("%v: renders %v → %v, want %v", m, before, after, alone)
			}
			if alike && !own && string(ps[i]) != string(ps[0]) {
				t.Fatalf("%v: patches\n%s\n%s", m, ps[0], ps[i])
			}
			samePages(t, "after "+m.Op, ctls[i], as[i])
		}
		if !strings.Contains(string(ps[0]), `"trees"`) {
			t.Fatalf("%v: patch %s", m, ps[0])
		}
	}
	both := func(i int, class string, n int) {
		t.Helper()
		clickNth(t, ctls[i], class, n)
		clickNth(t, as[i], class, n)
		samePages(t, class, ctls[i], as[i])
	}
	deliver(wallMsg{Op: "set", I: 1, Text: "B"}, true)
	deliver(wallMsg{Op: "rotate"}, true)
	// the second pick button names "c" now: a session still holding its
	// render from before the rotate would pick "B"
	both(1, "pick", 1)
	if !strings.Contains(as[1].HTML(), `<p class="picked">c</p>`) {
		t.Fatalf("picked: %s", as[1].HTML())
	}
	both(2, "inc", 2)
	// the page changes where session 1 picked: it renders the batch itself;
	// session 2's own count is in a row the batch doesn't change
	deliver(wallMsg{Op: "set", I: 0, Text: "C"}, false, false, true, false)
	both(0, "inc", 0)
	both(1, "inc", 0)
	both(2, "pick", 0)
}

// A session renders on its own, as InfoBatch does, when it has no key, a
// key of its own, or no group.
func TestBroadcastUnsharedRendersAlone(t *testing.T) {
	verifyOff(t)
	ctl := wallClient(t, &Wall{Key: "k"})
	k := wallClient(t, &Wall{Key: "k"})
	j := wallClient(t, &Wall{Key: "j"})
	n1 := wallClient(t, &Note{})
	n2 := wallClient(t, &Note{})
	m := wallMsg{Op: "set", I: 2, Text: "Z"}
	if err := ctl.Info("board", m); err != nil {
		t.Fatal(err)
	}
	before := renders(k, j, n1, n2)
	shareBatch(t, m, k, j, n1, n2)
	after := renders(k, j, n1, n2)
	for i := range after {
		if after[i] == before[i] {
			t.Fatalf("session %d didn't render: %v → %v", i, before, after)
		}
	}
	samePages(t, "unshared", ctl, k, j)
	samePages(t, "no key", n1, n2)
	if !strings.Contains(n2.HTML(), ">Z</p>") {
		t.Fatalf("no key: %s", n2.HTML())
	}
	nog := wallClient(t, &Wall{Key: "k"})
	p, err := nog.S.InfoBatchShared([]live.Delivery{{Topic: "board", Msg: m}}, nil)
	if err != nil || len(p.Trees) == 0 {
		t.Fatalf("no group: %+v %v", p, err)
	}
}

// A session that can't take the group's render renders its own: one whose
// instances are numbered apart (a group of their own), one showing
// something else where the render changed, and every session of a render
// that mounted something. One that mounted and unmounted a component before
// shares: its instances are the others', only its next id isn't, and a
// render mounting one isn't shared.
func TestBroadcastSharedFallsBack(t *testing.T) {
	sharing(t)
	verifyOff(t)
	ctl := wallClient(t, &Wall{Key: "k"})
	a := wallClient(t, &Wall{Key: "k"})
	moved := wallClient(t, &Wall{Key: "k"})
	own := wallClient(t, &Wall{Key: "k"})
	clickNth(t, moved, "toggle", 0)
	clickNth(t, moved, "toggle", 0)
	// own counts in its row 1, which the batch changes
	clickNth(t, own, "inc", 1)
	m := wallMsg{Op: "set", I: 1, Text: "Q"}
	if err := ctl.Info("board", m); err != nil {
		t.Fatal(err)
	}
	before := renders(a, moved, own)
	shareBatch(t, m, a, moved, own)
	after := renders(a, moved, own)
	if after[0] == before[0] || after[1] != before[1] || after[2] == before[2] {
		t.Fatalf("renders %v → %v, want a's and own's", before, after)
	}
	samePages(t, "moved", ctl, a, moved)
	if h := own.S.HTML(); h != own.HTML() || !strings.Contains(h, ">Q 1<") {
		t.Fatalf("own: client\n%s\nsession\n%s", own.HTML(), h)
	}

	// x shows its extra row as c6, y and z as c5
	ctl = wallClient(t, &Wall{Key: "k"})
	x := wallClient(t, &Wall{Key: "k"})
	y := wallClient(t, &Wall{Key: "k"})
	z := wallClient(t, &Wall{Key: "k"})
	for range 3 {
		clickNth(t, x, "toggle", 0)
	}
	for _, c := range []*livetest.Client{ctl, y, z} {
		clickNth(t, c, "toggle", 0)
	}
	if err := ctl.Info("board", m); err != nil {
		t.Fatal(err)
	}
	before = renders(x, y, z)
	shareBatch(t, m, x, y, z)
	after = renders(x, y, z)
	if after[0] == before[0] || after[1] == before[1] || after[2] != before[2] {
		t.Fatalf("numbered apart: renders %v → %v, want x's and y's", before, after)
	}
	samePages(t, "numbered apart", ctl, y, z)
	if h := x.S.HTML(); h != x.HTML() || !strings.Contains(h, `data-vk-id="c6"`) || !strings.Contains(h, ">Q 0<") {
		t.Fatalf("x: client\n%s\nsession\n%s", x.HTML(), h)
	}

	// append mounts a row: nobody shares
	m = wallMsg{Op: "append", Text: "d"}
	b := wallClient(t, &Wall{Key: "k"})
	c := wallClient(t, &Wall{Key: "k"})
	ctl = wallClient(t, &Wall{Key: "k"})
	if err := ctl.Info("board", m); err != nil {
		t.Fatal(err)
	}
	before = renders(b, c)
	shareBatch(t, m, b, c)
	if after := renders(b, c); after[0] == before[0] || after[1] == before[1] {
		t.Fatalf("append: renders %v → %v", before, after)
	}
	samePages(t, "append", ctl, b, c)
}

// A key that leaves out state the page shows: with Verify on the batch fails
// in the session that would have shown another's; with it off, that
// session's page is put right with the reply to its next event.
func TestBroadcastBrokenKey(t *testing.T) {
	sharing(t)
	m := wallMsg{Op: "set", I: 0, Text: "reveal"}
	t.Run("verify", func(t *testing.T) {
		a := wallClientCtx(t, context.WithValue(context.Background(), secretKey{}, "mine"), &Wall{Key: "k"})
		b := wallClientCtx(t, context.WithValue(context.Background(), secretKey{}, "theirs"), &Wall{Key: "k"})
		g := live.NewBroadcastGroup()
		defer g.Close()
		ds := []live.Delivery{{Topic: "board", Msg: m}}
		if _, err := a.S.InfoBatchShared(ds, g); err != nil {
			t.Fatal(err)
		}
		_, err := b.S.InfoBatchShared(ds, g)
		var ke *live.BroadcastKeyError
		if !errors.As(err, &ke) || ke.Key != "k" || !strings.HasSuffix(ke.Type, ".Wall") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("production", func(t *testing.T) {
		verifyOff(t)
		a := wallClientCtx(t, context.WithValue(context.Background(), secretKey{}, "mine"), &Wall{Key: "k"})
		b := wallClientCtx(t, context.WithValue(context.Background(), secretKey{}, "theirs"), &Wall{Key: "k"})
		shareBatch(t, m, a, b)
		if !strings.Contains(b.HTML(), "mine") {
			t.Fatalf("b took a's render: %s", b.HTML())
		}
		clickNth(t, b, "inc", 2)
		if h := b.S.HTML(); h != b.HTML() || !strings.Contains(h, "theirs") || strings.Contains(h, "mine") {
			t.Fatalf("after an event: client\n%s\nsession\n%s", b.HTML(), h)
		}
	})
}

// Sessions taking one batch at once share its render, each patch its own
// client's.
func TestBroadcastSharedConcurrent(t *testing.T) {
	sharing(t)
	verifyOff(t)
	ctl := wallClient(t, &Wall{Key: "k"})
	var cs []*livetest.Client
	for range 16 {
		cs = append(cs, wallClient(t, &Wall{Key: "k"}))
	}
	for i, m := range []wallMsg{{Op: "set", I: 1, Text: "x"}, {Op: "rotate"}, {Op: "set", I: 0, Text: "y"}} {
		if err := ctl.Info("board", m); err != nil {
			t.Fatal(err)
		}
		before := slices.Clone(renders(cs...))
		g := live.NewBroadcastGroup()
		ps := make([]live.Patch, len(cs))
		var wg sync.WaitGroup
		for j, c := range cs {
			wg.Go(func() {
				p, err := c.S.InfoBatchShared([]live.Delivery{{Topic: "board", Msg: m}}, g)
				if err != nil {
					t.Error(err)
				}
				ps[j] = p
			})
		}
		wg.Wait()
		g.Close()
		rendered := 0
		for j, c := range cs {
			if err := c.Apply(live.Marshal(live.PatchMessage(0, ps[j]))); err != nil {
				t.Fatal(err)
			}
			if live.Renders(c.S) != before[j] {
				rendered++
			}
		}
		if rendered != 1 {
			t.Fatalf("batch %d: %d sessions rendered, want 1", i, rendered)
		}
		samePages(t, "batch "+strconv.Itoa(i), ctl, cs...)
	}
}

// With Verify on, a session of the key whose own events changed what it
// shows checks only what it would have taken: no false alarm.
func TestBroadcastVerifyKeepsKey(t *testing.T) {
	sharing(t)
	var as, ctls []*livetest.Client
	for range 3 {
		as = append(as, wallClient(t, &Wall{Key: "k"}))
		ctls = append(ctls, wallClient(t, &Wall{Key: "k"}))
	}
	for _, c := range []*livetest.Client{as[1], ctls[1]} {
		clickNth(t, c, "pick", 1)
	}
	for _, c := range []*livetest.Client{as[2], ctls[2]} {
		clickNth(t, c, "inc", 2)
	}
	for _, m := range []wallMsg{{Op: "set", I: 0, Text: "C"}, {Op: "rotate"}} {
		for _, c := range ctls {
			if err := c.Info("board", m); err != nil {
				t.Fatal(err)
			}
		}
		shareBatch(t, m, as...)
		for i := range as {
			samePages(t, m.Op, ctls[i], as[i])
		}
	}
}

// Sessions whose instances' props differ are in groups apart, though their
// key, URL and trees are alike: an Update reading a prop no tree shows
// renders differently in each, and neither takes the other's render. With
// the same props they share, as before.
func TestBroadcastKeyHasProps(t *testing.T) {
	sharing(t)
	m := wallMsg{Op: "set", I: 1, Text: "B"}
	t.Run("apart", func(t *testing.T) {
		a := wallClient(t, &Wall{Key: "k", Prefix: "x-"})
		b := wallClient(t, &Wall{Key: "k", Prefix: "y-"})
		if a.HTML() != b.HTML() {
			t.Fatalf("pages differ before the batch:\n%s\n%s", a.HTML(), b.HTML())
		}
		ga, _, oka := live.BroadcastKeyOf(a.S)
		gb, _, okb := live.BroadcastKeyOf(b.S)
		if !oka || !okb || ga == gb {
			t.Fatalf("groups %q (%v), %q (%v): want two", ga, oka, gb, okb)
		}
		before := renders(a, b)
		shareBatch(t, m, a, b) // Verify on: a shared render would fail b's batch
		if after := renders(a, b); after[0] == before[0] || after[1] == before[1] {
			t.Fatalf("renders %v → %v, want both", before, after)
		}
		if !strings.Contains(a.HTML(), ">x-B ") || !strings.Contains(b.HTML(), ">y-B ") {
			t.Fatalf("pages:\n%s\n%s", a.HTML(), b.HTML())
		}
	})
	t.Run("alike", func(t *testing.T) {
		verifyOff(t)
		a := wallClient(t, &Wall{Key: "k", Prefix: "x-"})
		b := wallClient(t, &Wall{Key: "k", Prefix: "x-"})
		ga, _, _ := live.BroadcastKeyOf(a.S)
		gb, _, _ := live.BroadcastKeyOf(b.S)
		if ga != gb {
			t.Fatalf("groups %q, %q: want one", ga, gb)
		}
		before := renders(a, b)
		shareBatch(t, m, a, b)
		if after := renders(a, b); after[0] == before[0] || after[1] != before[1] {
			t.Fatalf("renders %v → %v, want a's only", before, after)
		}
		samePages(t, "alike", a, b)
	})
}
