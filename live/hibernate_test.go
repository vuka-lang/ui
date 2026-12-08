package live_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/internal/demo"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// sleep puts s to sleep and wakes it again, as a page idle for a long time is.
func sleep(t testing.TB, s *live.Session) *live.Session {
	t.Helper()
	h, err := s.Hibernate()
	if err != nil {
		if !live.ShareTrees && strings.Contains(err.Error(), "isn't sent yet") {
			return s // without the table, a woken page isn't known to be what the browser shows until its next reply
		}
		t.Fatalf("hibernate: %v", err)
	}
	w, err := live.Wake(h, nil, nil)
	if err != nil {
		t.Fatalf("wake: %v", err)
	}
	return w
}

// A page put to sleep and woken before each event answers every one as a page
// that never slept does, byte for byte, with and without verification.
func TestHibernateChangesNoReply(t *testing.T) {
	targets := []string{"c1:0", "c1:1", "c3:0", "c4:0", "c2:0", "c7:0"}
	words := []string{"add", "rotate", "rename", "big", "pop", "note", "front", "drop", "reverse", "clear", "mid", "swap"}
	for _, cfg := range []struct{ verify, share bool }{{false, true}, {true, true}, {true, false}} {
		verify := cfg.verify
		for _, every := range []int{1, 3} {
			t.Run(fmt.Sprintf("verify=%v/share=%v/every=%d", verify, cfg.share, every), func(t *testing.T) {
				defer func(v, s bool) { live.Verify, live.ShareTrees = v, s }(live.Verify, live.ShareTrees)
				live.Verify, live.ShareTrees = verify, cfg.share
				before := live.TreeStoreStats()
				plain, slept := joined(t, demo.Page, 2), joined(t, demo.Page, 2)
				r := rand.New(rand.NewPCG(3, uint64(every)))
				for i := range 400 {
					if i%every == 0 {
						slept = sleep(t, slept)
					}
					msg, _ := json.Marshal(live.ClientMessage{Type: live.EventMsg, Ref: i + 1, Event: ui.Event{
						Target: targets[r.IntN(len(targets))], Type: "input", Value: words[r.IntN(len(words))]}})
					a, b := plain.HandleJSON(msg), slept.HandleJSON(msg)
					if string(a) != string(b) {
						t.Fatalf("event %d %s:\nawake: %s\nslept: %s", i, msg, a, b)
					}
				}
				plain.Close()
				slept.Close()
				if after := live.TreeStoreStats(); after != before {
					t.Fatalf("the table of stored trees holds %+v after the sessions closed, %+v before", after, before)
				}
			})
		}
	}
}

// A broadcast to a page that slept reaches the components that subscribed
// before it did, and the reply is the one an awake page gives.
func TestHibernateThenBroadcast(t *testing.T) {
	plain, slept := joined(t, demo.Page, 2), joined(t, demo.Page, 2)
	for i := range 5 {
		slept = sleep(t, slept)
		a, errA := plain.Info("", fmt.Sprint("hello", i))
		b, errB := slept.Info("", fmt.Sprint("hello", i))
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		if string(x) != string(y) || (errA == nil) != (errB == nil) {
			t.Fatalf("info %d: %s (%v) / %s (%v)", i, x, errA, y, errB)
		}
	}
	if a, b := fmt.Sprint(plain.Topics()), fmt.Sprint(slept.Topics()); a != b {
		t.Fatalf("topics %s / %s", a, b)
	}
}

// What a sleeping page holds is a few bytes a component, and it gives its
// trees back when it ends asleep.
func TestHibernationSizeAndRelease(t *testing.T) {
	before := live.TreeStoreStats()
	s := joined(t, demo.Page, 2)
	h, err := s.Hibernate()
	if err != nil {
		t.Fatal(err)
	}
	if h.Size() > 4096 {
		t.Errorf("a hibernated page of the demo holds %d bytes", h.Size())
	}
	t.Logf("a hibernated demo page: %d bytes", h.Size())
	h.Release()
	h.Release() // twice is the same
	if after := live.TreeStoreStats(); after != before {
		t.Fatalf("the table holds %+v after the hibernation was released, %+v before", after, before)
	}
	if _, err := live.Wake(h, nil, nil); err == nil {
		t.Fatal("a released hibernation woke")
	}
}

// pointered holds a pointer: a copy of it wouldn't be it.
type pointered struct {
	ui.Live
	n *int
}

func (p *pointered) Render() ui.Node { return ui.Text("p") }

func TestHibernateRefusesWhatItCannotWrite(t *testing.T) {
	n := 1
	s := live.NewSession(context.Background(), func(context.Context) ui.Node {
		return ui.Component("p", nil, &pointered{n: &n})
	})
	if out := s.HandleJSON([]byte(`{"type":"join","v":2}`)); len(out) < 20 {
		t.Fatalf("join: %s", out)
	}
	before := live.TreeStoreStats()
	_, err := s.Hibernate()
	var awake *live.ErrAwake
	if err == nil || !asAwake(err, &awake) {
		t.Fatalf("a page holding a pointer went to sleep: %v", err)
	}
	// still a working session
	if p, err := s.Info("", "x"); err != nil {
		t.Fatalf("%v %v", p, err)
	}
	s.Close()
	if after := live.TreeStoreStats(); after.Refs > before.Refs {
		t.Fatalf("holds leaked: %+v → %+v", before, after)
	}
}

func asAwake(err error, target **live.ErrAwake) bool {
	a, ok := err.(*live.ErrAwake)
	*target = a
	return ok
}

// A host component is put to sleep as its JSON state: the host is not asked
// to mount it again, and the page answers as one that never slept.
func TestHibernateHostPage(t *testing.T) {
	app, f := hostApp(t)
	awake := hostClient(t, app, "/?ref=x")
	slept := hostClient(t, app, "/?ref=x")
	for i := range 6 {
		h, err := slept.S.Hibernate()
		if err != nil {
			t.Fatalf("hibernate %d: %v", i, err)
		}
		w, err := live.Wake(h, nil, nil)
		if err != nil {
			t.Fatalf("wake %d: %v", i, err)
		}
		t.Cleanup(w.Close)
		slept.S = w
		for _, c := range []*livetest.Client{awake, slept} {
			if err := c.Click(".inc"); err != nil {
				t.Fatal(err)
			}
		}
		if a, b := awake.HTML(), slept.HTML(); a != b {
			t.Fatalf("click %d:\nawake: %s\nslept: %s", i, a, b)
		}
	}
	if got := len(f.CallsOf("mount")); got != 2 {
		t.Fatalf("the host was asked to mount %d times: waking mounted again", got)
	}
	if got := awake.S.Topics(); fmt.Sprint(got) != fmt.Sprint(slept.S.Topics()) {
		t.Fatalf("topics %v / %v", got, slept.S.Topics())
	}
}

// A host page that ends asleep tells the host its instances are gone, once.
func TestHibernateHostPageEndsAsleep(t *testing.T) {
	app, f := hostApp(t)
	c := hostClient(t, app, "/")
	h, err := c.S.Hibernate()
	if err != nil {
		t.Fatal(err)
	}
	if got := len(f.CallsOf("unmount")); got != 0 {
		t.Fatalf("%d unmounts while the page sleeps", got)
	}
	h.Release()
	h.Release()
	if got := len(f.CallsOf("unmount")); got != 1 {
		t.Fatalf("%d unmounts after the page ended asleep, want 1", got)
	}
}

var breakAfterSleep atomic.Bool

// brittle renders fine, until breakAfterSleep says otherwise.
type brittle struct {
	ui.Live
	n int
}

func (b *brittle) Render() ui.Node {
	if breakAfterSleep.Load() {
		ui.Must(0, errors.New("the render failed"))
	}
	return ui.El("b", nil, ui.Text(b.n))
}

// A page whose render fails as it wakes is given up without keeping a hold
// on the trees the browser showed.
func TestWakeThatFailsLeaksNothing(t *testing.T) {
	before := live.TreeStoreStats()
	s := live.NewSession(context.Background(), func(context.Context) ui.Node {
		return ui.Fragment(ui.Component("a", nil, &brittle{}), ui.Component("b", nil, &brittle{n: 2}))
	})
	if out := s.HandleJSON([]byte(`{"type":"join","v":2}`)); len(out) < 20 {
		t.Fatalf("join: %s", out)
	}
	h, err := s.Hibernate()
	if err != nil {
		t.Fatal(err)
	}
	breakAfterSleep.Store(true)
	defer breakAfterSleep.Store(false)
	if _, err := live.Wake(h, nil, nil); err == nil {
		t.Fatal("a page whose render fails woke")
	}
	if after := live.TreeStoreStats(); after != before {
		t.Fatalf("the table holds %+v after the failed wake, %+v before", after, before)
	}
}

var endsCalled, failWake atomic.Int32

// ends writes its own state, and answers for its end.
type ends struct{ ui.Live }

func (e *ends) Render() ui.Node { return ui.Text("e") }
func (e *ends) HibernateState() ([]byte, func(), bool) {
	return []byte{1}, func() { endsCalled.Add(1) }, true
}
func (e *ends) WakeState([]byte) error {
	if failWake.Load() > 0 {
		return errors.New("the state is gone")
	}
	return nil
}

// A page that ends asleep, or whose wake fails, does what its components do
// at the end of a page, once.
func TestHibernatorEndsRunOnceWhateverEndsThePage(t *testing.T) {
	join := func() *live.Session {
		s := live.NewSession(context.Background(), func(context.Context) ui.Node { return ui.Component("e", nil, &ends{}) })
		if out := s.HandleJSON([]byte(`{"type":"join","v":2}`)); len(out) < 20 {
			t.Fatalf("join: %s", out)
		}
		return s
	}
	endsCalled.Store(0)
	h, err := join().Hibernate()
	if err != nil {
		t.Fatal(err)
	}
	h.Release()
	if got := endsCalled.Load(); got != 1 {
		t.Fatalf("released asleep: %d ends", got)
	}
	endsCalled.Store(0)
	h, err = join().Hibernate()
	if err != nil {
		t.Fatal(err)
	}
	failWake.Store(1)
	defer failWake.Store(0)
	if _, err := live.Wake(h, nil, nil); err == nil {
		t.Fatal("a wake whose component can't take its state woke")
	}
	h.Release()
	if got := endsCalled.Load(); got != 1 {
		t.Fatalf("a failed wake: %d ends, want 1", got)
	}
	failWake.Store(0)
	endsCalled.Store(0)
	h, err = join().Hibernate()
	if err != nil {
		t.Fatal(err)
	}
	s, err := live.Wake(h, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if got := endsCalled.Load(); got != 0 {
		t.Fatalf("a page that woke and ended: %d ends of the sleeping page", got)
	}
}

// BenchmarkHibernateWake is a page put to sleep and woken: the cost the
// message that wakes a page adds to its reply, and the bytes of the sleeping
// page.
func BenchmarkHibernateWake(b *testing.B) {
	s := joined(b, demo.Page, 2)
	h, err := s.Hibernate()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64(h.Size()), "bytes/asleep")
	if s, err = live.Wake(h, nil, nil); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		s = sleep(b, s)
	}
}

// BenchmarkEventAwake is the event a woken page answers, for comparison.
func BenchmarkEventAwake(b *testing.B) {
	s := joined(b, demo.Page, 2)
	b.ReportAllocs()
	for b.Loop() {
		event(b, s, "c1:0")
	}
}
