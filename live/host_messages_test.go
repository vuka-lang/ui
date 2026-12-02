package live_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// Flash messages of host pages: a result's "flash" goes to what keeps
// the visitor's messages (package web's store, here a fake), and every
// tree reads them by the bare path messages.

// vars is a fake of web's store: the messages a result flashed, read as
// the template variable messages.
type vars struct {
	mu   sync.Mutex
	msgs []host.Flash
}

func (v *vars) VarVersion(context.Context, string) uint64 { return 0 }

func (v *vars) VarValue(_ context.Context, name string) (any, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if name != "messages" {
		return nil, nil
	}
	return append([]host.Flash{}, v.msgs...), nil
}

func (v *vars) Flash(_ context.Context, level, text string) error {
	v.mu.Lock()
	v.msgs = append(v.msgs, host.Flash{Level: level, Text: text})
	v.mu.Unlock()
	return nil
}

// flashing is a host whose event results flash what flash gives.
type flashing struct {
	*hosttest.Fake
	flash []host.Flash
}

func (f *flashing) Event(ctx context.Context, req host.EventRequest) (host.StateResult, error) {
	r, err := f.Fake.Event(ctx, req)
	r.Flash = f.flash
	return r, err
}

const messagesManifest = `{"v":0,"name":"app","routes":[{"path":"/","component":"C"}],"components":[{"name":"C",
  "ir":{"s":["<main><ul>","</ul><button","></button></main>"],"d":[
    {"t":"for","over":["messages"],"as":"m","tree":{"s":["<li class=\"","\">","</li>"],"d":[
      {"t":"v","p":["m","level"],"esc":"attr"},{"t":"v","p":["m","text"],"esc":"text"}]}},
    {"t":"send","event":"Save"}]},
  "state":{"n":{"kind":"int"}},"events":["Save"]}]}`

func TestHostFlashMessages(t *testing.T) {
	m, err := host.DecodeManifest([]byte(messagesManifest))
	if err != nil {
		t.Fatal(err)
	}
	fake := hosttest.NewFake(map[string]hosttest.Behavior{"C": {
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Save": func(st map[string]any, _ []any) (map[string]any, error) { return st, nil },
		},
	}})
	b := &flashing{Fake: fake, flash: []host.Flash{{Level: "success", Text: "Saved"}}}
	app, err := host.NewApp(m, b)
	if err != nil {
		t.Fatal(err)
	}
	v := &vars{}
	s, err := app.NewSession(ui.WithVarSource(context.Background(), v), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c := hostClientOf(t, s)
	if got := c.HTML(); strings.Contains(got, "<li") {
		t.Fatalf("no messages yet: %s", got)
	}
	msg, err := c.Event(ui.Event{Target: "c1:Save", Type: "click"})
	if err != nil || msg.Type == live.Error || msg.Error != "" {
		t.Fatalf("Save: %+v %v", msg, err)
	}
	if got := c.HTML(); !strings.Contains(got, `<li class="success">Saved</li>`) {
		t.Fatalf("after Save: %s", got)
	}

	// without a store keeping messages, a result's flash fails the event
	s2, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s2.Close)
	c2 := hostClientOf(t, s2)
	if msg, _ := c2.Event(ui.Event{Target: "c1:Save", Type: "click"}); msg.Error == "" {
		t.Fatalf("Save without a store: %+v", msg)
	}

	// a message without a level fails it too
	b.flash = []host.Flash{{Text: "no level"}}
	if msg, _ := c.Event(ui.Event{Target: "c1:Save", Type: "click"}); msg.Error == "" {
		t.Fatalf("Save with a bad message: %+v", msg)
	}
}

// A mount's flash shows in the page's first render.
func TestHostFlashOnMount(t *testing.T) {
	m, err := host.DecodeManifest([]byte(messagesManifest))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, mountFlash{hosttest.NewFake(map[string]hosttest.Behavior{"C": {}})})
	if err != nil {
		t.Fatal(err)
	}
	s, err := app.NewSession(ui.WithVarSource(context.Background(), &vars{}), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if got := hostClientOf(t, s).HTML(); !strings.Contains(got, `<li class="info">Welcome</li>`) {
		t.Fatalf("first render: %s", got)
	}
}

type mountFlash struct{ *hosttest.Fake }

func (f mountFlash) Mount(ctx context.Context, req host.MountRequest) (host.MountResult, error) {
	r, err := f.Fake.Mount(ctx, req)
	r.Flash = []host.Flash{{Level: "info", Text: "Welcome"}}
	return r, err
}

// A component declaring a field named messages reads its own; a layout
// reads the engine's without its page declaring it; an error page reads
// none.
func TestHostMessagesScope(t *testing.T) {
	own := strings.Replace(messagesManifest, `"state":{"n":{"kind":"int"}}`, `"state":{"messages":{"kind":"any"}}`, 1)
	m, err := host.DecodeManifest([]byte(own))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, hosttest.NewFake(map[string]hosttest.Behavior{"C": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			return map[string]any{"messages": []any{map[string]any{"level": "own", "text": "mine"}}}, nil, nil
		},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	v := &vars{msgs: []host.Flash{{Level: "info", Text: "engine"}}}
	s, err := app.NewSession(ui.WithVarSource(context.Background(), v), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if got := hostClientOf(t, s).HTML(); !strings.Contains(got, `<li class="own">mine</li>`) || strings.Contains(got, "engine") {
		t.Fatalf("own field: %s", got)
	}

	layout := `{"v":0,"name":"app","layouts":[{"name":"site","ir":{"s":["<div>","","</div>"],"d":[
	  {"t":"for","over":["messages"],"as":"m","tree":{"s":["<p>","</p>"],"d":[{"t":"v","p":["m","text"],"esc":"text"}]}},{"t":"slot"}]}}],
	  "routes":[{"path":"/","component":"C","layouts":["site"]}],
	  "components":[{"name":"C","ir":{"s":["<main>","</main>"],"d":[{"t":"v","p":["n"],"esc":"text"}]},"state":{"n":{"kind":"int"}},"events":[]}]}`
	m, err = host.DecodeManifest([]byte(layout))
	if err != nil {
		t.Fatal(err)
	}
	app, err = host.NewApp(m, hosttest.NewFake(map[string]hosttest.Behavior{"C": {}}))
	if err != nil {
		t.Fatal(err)
	}
	s, err = app.NewSession(ui.WithVarSource(context.Background(), v), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if got := hostClientOf(t, s).HTML(); !strings.Contains(got, `<p>engine</p>`) {
		t.Fatalf("layout: %s", got)
	}
}

func hostClientOf(t *testing.T, s *live.Session) *livetest.Client {
	t.Helper()
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
