package live_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// A page hands its signal to a template component (a param of kind signal)
// and to a live component (a prop of kind signal): the child reads and
// writes the caller's signal under the caller's key.
const propManifest = `{"v":0,"name":"app","routes":[{"path":"/","component":"Page"}],
"templates":[{"name":"components.Modal","children":true,"params":[{"name":"Show","kind":"signal"}],
  "ir":{"s":["<dialog class=\"modal\"","><button class=\"x\"",">x</button></dialog>"],"d":[
    {"t":"battr","name":"hidden","x":{"op":"!","args":[{"sig":["Show"]}]}},
    {"t":"js","on":"click","ops":[["state_set",{"sig":["Show"],"v":{"lit":false}}]]}]}}],
"components":[
 {"name":"Page","state":{"open":{"kind":"signal","initial":false,"sync":true},"n":{"kind":"int"}},"events":["Bump"],
  "ir":{"s":["<main><button class=\"t\"",">t</button><p class=\"o\">","</p>","","</main>"],"d":[
    {"t":"js","on":"click","ops":[["state_toggle",{"sig":["open"]}]]},
    {"t":"bind","x":{"sig":["open"]}},
    {"t":"call","component":"components.Modal","args":{"Show":{"sig":["open"]}},"children":null},
    {"t":"call","component":"components.Panel","args":{"Show":{"sig":["open"]}},"children":null}]}},
 {"name":"components.Panel","embedded":true,"state":{"Show":{"kind":"signal","prop":true,"initial":false,"sync":true},"closed":{"kind":"int"}},"events":["Close"],
  "ir":{"s":["<aside class=\"panel\"><p class=\"s\">","</p><button class=\"close\"",">close</button><i class=\"c\">","</i></aside>"],"d":[
    {"t":"bind","x":{"sig":["Show"]}},
    {"t":"send","event":"Close","on":"click","args":[]},
    {"t":"v","p":["closed"],"esc":"text"}]}}]}`

func propClient(t *testing.T) (*livetest.Client, *hosttest.Fake) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(propManifest))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{
		"Page": {Mount: func(st map[string]any, _ string) (map[string]any, []string, error) { st["n"] = 0; return st, nil, nil }},
		"components.Panel": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				st["closed"] = 0
				return st, nil, nil
			},
			Results: map[string]func(map[string]any, []any) (host.StateResult, error){
				"Close": func(st map[string]any, _ []any) (host.StateResult, error) {
					st["closed"] = hosttest.Num(st["closed"]) + 1
					return host.StateResult{State: st, Signals: map[string]any{"Show": false}}, nil
				},
			},
		},
	})
	app, err := host.NewApp(m, f)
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
	return c, f
}

func TestHostPassesSignalsToChildren(t *testing.T) {
	c, f := propClient(t)
	html := c.HTML()
	// the template's reads and writes name the page's key
	if got := strings.Count(html, "c1:open:1"); got < 5 {
		t.Fatalf("the children read the page's key (%d): %s", got, html)
	}
	if strings.Contains(html, ":Show:1") {
		t.Fatalf("a child kept a signal of its own: %s", html)
	}
	if err := c.Click(".t"); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.State("c1:open:1"); v != true {
		t.Fatalf("the page's write: %v", v)
	}
	if err := c.Click(".x"); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.State("c1:open:1"); v != false {
		t.Fatalf("the template's write reached the page's signal: %v", v)
	}
	if len(f.Calls()) != 2 { // the two mounts
		t.Fatalf("a signal passed to a child and written in the browser called the host: %+v", f.Calls())
	}
	// the live child reads the page's value in its events, and its write is the page's
	f.Reset()
	if _, err := c.Send(live.ClientMessage{Type: live.EventMsg, Event: ui.Event{Target: closeHandler(t, c), Type: "click", States: map[string]ui.StateWrite{"c1:open:1": {V: json.RawMessage(`true`), N: 1}}}}); err != nil {
		t.Fatal(err)
	}
	ev := f.CallsOf("event")
	if len(ev) != 1 || ev[0].Component != "components.Panel" || ev[0].Signals["Show"] != true {
		t.Fatalf("the child's event reads the page's signal: %+v", ev)
	}
	ref := refOf(t, c, "o")
	if ref["s"] != "c1:open:1" || ref["sw"] != float64(1) || ref["i"] != false {
		t.Fatalf("the child's write is the page's, versioned: %v", ref)
	}
}

func closeHandler(t *testing.T, c *livetest.Client) string {
	t.Helper()
	m := initHandlerOf(c.HTML(), "click")
	if m == "" {
		t.Fatalf("no close handler: %s", c.HTML())
	}
	return m
}

func initHandlerOf(html, event string) string {
	i := strings.Index(html, `class="close"`)
	if i < 0 {
		return ""
	}
	rest := html[i:]
	j := strings.Index(rest, `data-vk-on-`+event+`="`)
	if j < 0 {
		return ""
	}
	rest = rest[j+len(`data-vk-on-`+event+`="`):]
	return rest[:strings.Index(rest, `"`)]
}

func TestHostSignalParamErrors(t *testing.T) {
	bad := map[string]struct{ args, want string }{
		"a value":      {`{"Show":{"lit":true}}`, "takes the caller's signal"},
		"a path":       {`{"Show":{"p":["n"]}}`, "takes the caller's signal"},
		"not a sig":    {`{"Show":{"sig":["n"]}}`, "isn't a signal"},
		"missing":      {`{}`, `missing components.Modal's param "Show"`},
		"an operation": {`{"Show":{"op":"!","args":[{"p":["n"]}]}}`, "takes the caller's signal"},
	}
	for name, tc := range bad {
		t.Run(name, func(t *testing.T) {
			m := strings.Replace(propManifest, `{"t":"call","component":"components.Modal","args":{"Show":{"sig":["open"]}}`, `{"t":"call","component":"components.Modal","args":`+tc.args, 1)
			_, err := host.DecodeManifest([]byte(m))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// An island's prop may be a signal: the island reads it, follows writes made
// elsewhere and writes back; an expression of signals is read only.
func TestHostIslandSignalProps(t *testing.T) {
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[{"path":"/","component":"Page"}],
"components":[{"name":"Page","state":{"picked":{"kind":"signal","initial":"mon","sync":true},"n":{"kind":"signal","initial":2}},"events":[],
 "ir":{"s":["<main>","</main>"],"d":[{"t":"island","name":"Week","client":"load","props":{"picked":{"sig":["picked"]},"double":{"op":"+","args":[{"sig":["n"]},{"sig":["n"]}]},"label":{"lit":"x"}}}]}}],
"islands":{"dir":".vuka/islands"}}`))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, hosttest.NewFake(map[string]hosttest.Behavior{"Page": {}}))
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/")
	html := c.HTML()
	for _, want := range []string{`&#34;picked&#34;:{&#34;$vk&#34;:&#34;state&#34;,&#34;i&#34;:&#34;mon&#34;,&#34;s&#34;:&#34;c1:picked:1&#34;,&#34;sy&#34;:1}`, `&#34;double&#34;:{&#34;$vk&#34;:&#34;state&#34;,&#34;x&#34;:[&#34;+&#34;`} {
		if !strings.Contains(html, want) {
			t.Fatalf("the island's props lack %s:\n%s", want, html)
		}
	}
}

// A signal param may take an expression of the caller's signals: the child
// reads it, and a write of it is an error.
func TestHostSignalParamTakesAnExpression(t *testing.T) {
	m := strings.Replace(propManifest, `"components.Modal","args":{"Show":{"sig":["open"]}}`, `"components.Modal","args":{"Show":{"op":"!","args":[{"sig":["open"]}]}}`, 1)
	if _, err := host.DecodeManifest([]byte(m)); err != nil {
		t.Fatal(err)
	}
	// the template writes Show, which is read only here: the render says so
	mm, _ := host.DecodeManifest([]byte(m))
	app, err := host.NewApp(mm, hosttest.NewFake(map[string]hosttest.Behavior{"Page": {}, "components.Panel": {}}))
	if err != nil {
		t.Fatal(err)
	}
	s, err := app.NewSession(context.Background(), "/")
	if err == nil {
		defer s.Close()
		_, err = livetest.Join(s, 2)
	}
	if err == nil || !strings.Contains(err.Error(), "read only") {
		t.Fatalf("a write of an expression passed: %v", err)
	}
}

const keyedSigManifest = `{"v":0,"name":"app","routes":[{"path":"/","component":"K"}],
"components":[{"name":"K","state":{"open":{"kind":"signal","initial":false,"sync":true},"n":{"kind":"int"}},"events":[],"key":{"const":""},
  "ir":{"s":["<main><button",">t</button><p class=\"n\">","</p></main>"],"d":[
    {"t":"js","on":"click","ops":[["state_toggle",{"sig":["open"]}]]},{"t":"v","p":["n"],"esc":"text"}]}}]}`

func keyedSigClient(t *testing.T, write bool) (*livetest.Client, *hosttest.Fake) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(keyedSigManifest))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"K": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) { return st, []string{"x"}, nil },
		InfoResult: func(st map[string]any, _ string, _ any) (host.StateResult, error) {
			st["n"] = hosttest.Num(st["n"]) + 1
			res := host.StateResult{State: st}
			if write {
				res.Signals = map[string]any{"open": true}
			}
			return res, nil
		},
	}})
	app, err := host.NewApp(m, f)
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
	return c, f
}

// A component with a broadcast key shares one render across its viewers,
// as it shares its state: an info call carries no signals, each viewer's
// own, and one that answers with a write is refused.
func TestHostKeyedInfoCarriesNoSignals(t *testing.T) {
	c, f := keyedSigClient(t, false)
	if err := c.Info("x", "go"); err != nil {
		t.Fatal(err)
	}
	var seen bool
	for _, call := range f.Calls() {
		if call.Method == "info" {
			seen = true
			if len(call.Signals) != 0 {
				t.Fatalf("a keyed info carried signals: %v", call.Signals)
			}
		}
	}
	if !seen {
		t.Fatal("no info call")
	}
}

func TestHostKeyedInfoRefusesSignalWrites(t *testing.T) {
	c, _ := keyedSigClient(t, true)
	p, err := c.S.Info("x", "go")
	if err == nil {
		err = errors.New(p.Error)
	}
	if !strings.Contains(err.Error(), "broadcast key") {
		t.Fatalf("a keyed info wrote a signal: %v", err)
	}
}

// A template with a script is found by its name on its root, with its
// signals by name: the browser's ctx.state(name).
func TestHostScopeNode(t *testing.T) {
	m := strings.Replace(propManifest,
		`"ir":{"s":["<dialog class=\"modal\"","><button class=\"x\"",">x</button></dialog>"],"d":[`,
		`"ir":{"s":["<dialog class=\"modal\"","","><button class=\"x\"",">x</button></dialog>"],"d":[{"t":"scope","name":"components.Modal","states":["Show"]},`, 1)
	mm, err := host.DecodeManifest([]byte(m))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(mm, hosttest.NewFake(map[string]hosttest.Behavior{"Page": {}, "components.Panel": {}}))
	if err != nil {
		t.Fatal(err)
	}
	s, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	html := c.HTML()
	i := strings.Index(html, `<dialog class="modal" data-vk-s="components.Modal" data-vk-st="`)
	if i < 0 {
		t.Fatalf("no scope on the root: %s", html)
	}
	rest := html[i:]
	rest = rest[:strings.Index(rest, ">")]
	for _, want := range []string{"&#34;show&#34;:{", "&#34;sy&#34;:1", "&#34;s&#34;:&#34;c1:open:1&#34;"} {
		if !strings.Contains(rest, want) {
			t.Errorf("no %s in %s", want, rest)
		}
	}
	bad := strings.Replace(m, `"states":["Show"]`, `"states":["Nope"]`, 1)
	if _, err := host.DecodeManifest([]byte(bad)); err == nil || !strings.Contains(err.Error(), "Nope") {
		t.Fatalf("a scope naming no signal: %v", err)
	}
}

// A signal a call passes on to its template's forward element is a binding
// there: the value as rendered and the expression the browser follows, as
// <button aria-expanded={open}> writes it; a click on the page's button
// writes the signal the element follows.
func TestHostFwdPassesASignalOn(t *testing.T) {
	m := `{"v":0,"name":"app","routes":[{"path":"/","component":"Page"}],
"templates":[{"name":"components.Trigger","children":true,"params":[],
  "ir":{"s":["",""],"d":[{"t":"fwdel","tag":"button","all":false,"attrs":[{"name":"type","tree":{"s":[" type=\"button\""],"d":[]}}],"kids":{"s":["",""],"d":[{"t":"children"}]}}]}}],
"components":[{"name":"Page","state":{"open":{"kind":"signal","initial":false,"sync":true}},"events":[],
  "ir":{"s":["<main><button class=\"t\"",">t</button>","</main>"],"d":[
    {"t":"js","on":"click","ops":[["state_toggle",{"sig":["open"]}]]},
    {"t":"call","component":"components.Trigger","args":{},"fwd":[{"name":"aria-expanded","x":{"sig":["open"]}},{"name":"data-n","x":{"lit":"a"}}],"children":{"s":["go"],"d":[]}}]}}]}`
	mm, err := host.DecodeManifest([]byte(m))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(mm, hosttest.NewFake(map[string]hosttest.Behavior{"Page": {}}))
	if err != nil {
		t.Fatal(err)
	}
	s, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	html := c.HTML()
	for _, want := range []string{
		`aria-expanded="false" data-vk-b-aria-expanded="{&#34;i&#34;:false,&#34;s&#34;:&#34;c1:open:1&#34;,&#34;sy&#34;:1}"`,
		` data-n="a"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("no %s in %s", want, html)
		}
	}
	bad := strings.Replace(m, `"name":"aria-expanded"`, `"name":"onclick"`, 1)
	if _, err := host.DecodeManifest([]byte(bad)); err == nil || !strings.Contains(err.Error(), "can't read a signal") {
		t.Errorf("an event bound to a signal: %v", err)
	}
}
