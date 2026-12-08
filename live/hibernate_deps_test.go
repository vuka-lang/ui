package live_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
)

// svcBoard keeps the service its Mount was given, as a page that reads a store
// does.
type svcBoard struct {
	ui.Live
	notes *notes
	other fmt.Stringer
	shown string
}

func (b *svcBoard) LiveSchema(l *ui.LiveSchema) { l.Mount(b.mount) }

func (b *svcBoard) mount(n *notes) { b.notes = n }

func (b *svcBoard) Add(text string) {
	b.notes.list = append(b.notes.list, text)
	b.shown = strings.Join(b.notes.list, ",")
}

func (b *svcBoard) Render() ui.Node {
	return ui.El("div", nil,
		ui.El("button", []ui.Attr{{Name: "onClick", Value: ui.On(b.Add)}}),
		ui.El("p", nil, ui.Text(b.shown)))
}

// A page holding a service its mount was injected sleeps, and wakes with the
// injector's service again, not a copy.
func TestHibernateInjectedService(t *testing.T) {
	n := &notes{}
	ctx := ui.WithInjector(context.Background(), injector{n})
	s := live.NewSession(ctx, func(context.Context) ui.Node { return ui.Component("b", nil, &svcBoard{}) })
	if out := s.HandleJSON([]byte(`{"type":"join","v":2}`)); len(out) < 20 {
		t.Fatalf("join: %s", out)
	}
	w := sleep(t, s)
	defer w.Close()
	if p, err := w.Event(ui.Event{Target: "c1:0", Type: "click", Value: "milk"}); err != nil || p.Error != "" {
		t.Fatalf("event: %v %q", err, p.Error)
	}
	if got := strings.Join(n.list, ","); got != "milk" {
		t.Fatalf("service saw %q", got)
	}
}

// A pointer the injector doesn't give is state that can't be rebuilt.
func TestHibernateRefusesNonService(t *testing.T) {
	n := &notes{}
	ctx := ui.WithInjector(context.Background(), injector{&notes{}})
	s := live.NewSession(ctx, func(context.Context) ui.Node { return ui.Component("b", nil, &svcBoard{other: n}) })
	s.HandleJSON([]byte(`{"type":"join","v":2}`))
	defer s.Close()
	if _, err := s.Hibernate(); err == nil {
		t.Fatal("a pointer the injector doesn't give went to sleep")
	}
}

func (n *notes) String() string { return "notes" }

var unmounts atomic.Int32

// closing has an Unmount hook that reads a service it was given.
type closing struct {
	ui.Live
	notes *notes
}

func (c *closing) LiveSchema(l *ui.LiveSchema) { l.Mount(c.mount) }
func (c *closing) mount(n *notes)              { c.notes = n }
func (c *closing) Unmount()                    { c.notes.list = append(c.notes.list, "bye"); unmounts.Add(1) }
func (c *closing) Render() ui.Node             { return ui.Text("c") }

// A component with an Unmount hook sleeps; the hook runs once when the page
// ends asleep, and not at all for a sleep that wakes (the woken page runs its own).
func TestHibernateUnmountHook(t *testing.T) {
	n := &notes{}
	ctx := ui.WithInjector(context.Background(), injector{n})
	join := func() *live.Session {
		s := live.NewSession(ctx, func(context.Context) ui.Node { return ui.Component("c", nil, &closing{}) })
		if out := s.HandleJSON([]byte(`{"type":"join","v":2}`)); len(out) < 20 {
			t.Fatalf("join: %s", out)
		}
		return s
	}
	unmounts.Store(0)
	h, err := join().Hibernate()
	if err != nil {
		t.Fatalf("a component with an Unmount hook stayed awake: %v", err)
	}
	h.Release()
	h.Release()
	if got := unmounts.Load(); got != 1 || len(n.list) != 1 {
		t.Fatalf("ended asleep: %d unmounts, service saw %v", got, n.list)
	}
	unmounts.Store(0)
	h, err = join().Hibernate()
	if err != nil {
		t.Fatal(err)
	}
	s, err := live.Wake(h, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if got := unmounts.Load(); got != 1 {
		t.Fatalf("woke and ended: %d unmounts, want 1", got)
	}
}
