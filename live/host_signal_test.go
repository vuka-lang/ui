package live_test

import (
	"context"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// panelIR is what vuka ir -signals open compiles this page to (a host
// template; open is a signal, count the host's state):
//
//	<main class="panel">
//	  <button class="toggle" onClick={open = !open}>menu</button>
//	  <button class="tone" onClick={ui.JS.ToggleClass(ui.Ref("box"), "warm")}>tone</button>
//	  <section ref="box" class="box" hidden={!open}><p class="count">{count}</p><p class="opened">{open}</p></section>
//	  <button class="inc" onClick={Inc}>inc</button>
//	</main>
const panelIR = `{"s":["<main class=\"panel\"><button class=\"toggle\"",">menu</button><button class=\"tone\"",">tone</button><section data-vk-ref=\"box\" class=\"box\"","><p class=\"count\">","</p><p class=\"opened\">","</p></section><button class=\"inc\"",">inc</button></main>"],"d":[{"t":"js","on":"click","ops":[["state_toggle",{"sig":["open"]}]]},{"t":"js","on":"click","ops":[["toggle_class",{"to":{"ref":"box"},"names":["warm"]}]]},{"t":"battr","name":"hidden","x":{"op":"!","args":[{"sig":["open"]}]}},{"t":"v","p":["count"],"esc":"text"},{"t":"bind","x":{"sig":["open"]}},{"t":"send","event":"Inc","on":"click","args":[]}]}`

func panelApp(t *testing.T) (*host.App, *hosttest.Fake) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[{"path":"/","component":"Panel"}],"components":[{"name":"Panel","ir":` + panelIR + `,
		"state":{"count":{"kind":"int"},"open":{"kind":"signal","initial":false}},"events":["Inc"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Panel": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["count"] = 0
			return st, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Inc": func(st map[string]any, _ []any) (map[string]any, error) {
				st["count"] = hosttest.Num(st["count"]) + 1
				return st, nil
			},
		},
	}})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	return app, f
}

// A host page's chains and signals run in the browser: a class toggled by
// a chain, a signal flipped by a write, the markup reading it following —
// with no call of the host. The host never sees the signal; a server
// patch renders its initial value again, and the browser's value wins.
func TestHostChainsAndSignals(t *testing.T) {
	app, f := panelApp(t)
	s, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Attr(".box", "hidden"); !ok || c.Text(".opened") != "false" {
		t.Fatalf("first render: the signal's initial value, false: %s", c.HTML())
	}
	if m := f.CallsOf("mount"); len(m) != 1 || js(m[0].State) != `{}` {
		t.Fatalf("mount: %+v", m)
	}
	f.Reset()

	if err := c.Click(".tone"); err != nil {
		t.Fatal(err)
	}
	if !c.HasClass(".box", "warm") {
		t.Fatalf("the chain didn't toggle the class: %s", c.HTML())
	}
	if err := c.Click(".toggle"); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Attr(".box", "hidden"); ok || c.Text(".opened") != "true" {
		t.Fatalf("the write didn't reach the bindings: %s", c.HTML())
	}
	if v, ok := c.State("c1:open:1"); !ok || v != true {
		t.Fatalf("the browser's signal: %v, %v", v, ok)
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Fatalf("a chain and a signal's write called the host: %+v", calls)
	}

	// an event: the host gets the state without the signal, and the
	// patch's initial value gives way to the browser's
	if err := c.Click(".inc"); err != nil {
		t.Fatal(err)
	}
	ev := f.CallsOf("event")
	if len(ev) != 1 || ev[0].Event != "Inc" || js(ev[0].State) != `{"count":0}` {
		t.Fatalf("event: %+v", ev)
	}
	if c.Text(".count") != "1" {
		t.Fatalf("the patch didn't land: %s", c.HTML())
	}
	if !strings.Contains(c.HTML(), `hidden data-vk-b-hidden`) {
		t.Fatalf("the server renders the signal's initial value: %s", c.HTML())
	}
	if _, ok := c.Attr(".box", "hidden"); ok || c.Text(".opened") != "true" || !c.HasClass(".box", "warm") {
		t.Fatalf("after the patch the browser's values win: %s", c.HTML())
	}
	if err := c.Click(".toggle"); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Attr(".box", "hidden"); !ok || len(f.CallsOf("event")) != 1 {
		t.Fatalf("toggled back, browser-side: %s", c.HTML())
	}
}
