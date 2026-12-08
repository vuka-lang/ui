package live_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

func showClient(t *testing.T, ir, state, events string, b hosttest.Behavior) (*livetest.Client, *hosttest.Fake) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[{"path":"/","component":"Page"}],"components":[{"name":"Page","ir":` + ir + `,"state":{` + state + `},"events":[` + events + `]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Page": b})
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

const showIR = `{"s":["<main><button class=\"t\"",">t</button><section class=\"a\"","><p>a</p></section><vk-show class=\"b\"","><p>b</p></vk-show><div class=\"c\"","></div></main>"],"d":[
{"t":"js","on":"click","ops":[["state_toggle",{"sig":["open"]}]]},
{"t":"show","x":{"sig":["open"]}},
{"t":"show","x":{"sig":["open"]},"as":"el"},
{"t":"show","x":{"p":["done"]}}]}`

// show= and <ui.Show> hide while their value doesn't hold and follow the
// signal in the browser; a value the server holds hides at render, with no
// binding.
func TestHostShowAttributes(t *testing.T) {
	c, f := showClient(t, showIR, `"open":{"kind":"signal","initial":false},"done":{"kind":"bool"}`, ``, hosttest.Behavior{})
	html := c.HTML()
	if !strings.Contains(html, `<section class="a" hidden data-vk-v="{&#34;s&#34;`) && !strings.Contains(html, `<section class="a" hidden data-vk-v=`) {
		t.Fatalf("show=: %s", html)
	}
	if !strings.Contains(html, `<vk-show class="b" data-vk-show=`) || !strings.Contains(html, ` hidden>`) {
		t.Fatalf("<ui.Show>: %s", html)
	}
	if !strings.Contains(html, `<div class="c" hidden></div>`) {
		t.Fatalf("a server value hides at render with no binding: %s", html)
	}
	f.Reset()
	if err := c.Click(".t"); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.State("c1:open:1"); v != true {
		t.Fatalf("the signal's write: %v", v)
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("a browser-only toggle called the host: %+v", f.Calls())
	}
}

const lazyIR = `{"s":["<main><button class=\"open\"",">open</button>","</main>"],"d":[
{"t":"js","on":"click","ops":[["state_set",{"sig":["open"],"v":{"lit":true}}]]},
{"t":"lazy","when":{"sig":["open"]},"tree":{"s":["<p class=\"late\">","</p>"],"d":[{"t":"v","p":["greeting"],"esc":"text"}]}}]}`

var initHandler = regexp.MustCompile(`data-vk-on-vkinit="([^"]+)"`)

// A lazy region holds an empty, busy region at the first render; the
// browser's init event, sent when the region first shows, renders the
// content, and it stays.
func TestHostLazyRendersWhenFirstShown(t *testing.T) {
	c, _ := showClient(t, lazyIR, `"open":{"kind":"signal","initial":false},"greeting":{"kind":"string"}`, ``, hosttest.Behavior{
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["greeting"] = "hello"
			return st, nil, nil
		},
	})
	if c.Exists(".late") || !strings.Contains(c.HTML(), `<vk-lazy`) || !strings.Contains(c.HTML(), `aria-busy="true"`) {
		t.Fatalf("the first render holds an empty region: %s", c.HTML())
	}
	m := initHandler.FindStringSubmatch(c.HTML())
	if m == nil {
		t.Fatalf("no init handler: %s", c.HTML())
	}
	if _, err := c.Send(live.ClientMessage{Type: live.EventMsg, Event: ui.Event{Target: m[1], Type: "vkinit"}}); err != nil {
		t.Fatal(err)
	}
	if c.Text(".late") != "hello" {
		t.Fatalf("the content didn't render once the region showed: %s", c.HTML())
	}
}

const tempIR = `{"s":["<main><button class=\"go\"",">go</button><div class=\"rows\">","</div></main>"],"d":[
{"t":"send","event":"Go","on":"click","args":[]},
{"t":"temporary","of":{"p":["rows"]},"tree":{"s":["<ul><li>","</li></ul>"],"d":[{"t":"v","p":["rows","0"],"esc":"text"}]}}]}`

// A temporary region is sent whole when its value changes and left alone
// when it doesn't, though the host returns the state afresh at each call.
func TestHostTemporarySentOnce(t *testing.T) {
	var rows []any = []any{"a"}
	c, _ := showClient(t, tempIR, `"rows":{"kind":"any"}`, `"Go"`, hosttest.Behavior{
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["rows"] = []any{"a"}
			return st, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Go": func(st map[string]any, _ []any) (map[string]any, error) {
				st["rows"] = rows
				return st, nil
			},
		},
	})
	if c.Text(".rows") != "a" {
		t.Fatalf("first render: %s", c.HTML())
	}
	c.Bytes = 0
	if err := c.Click(".go"); err != nil {
		t.Fatal(err)
	}
	same := c.Bytes
	rows = []any{"b"}
	c.Bytes = 0
	if err := c.Click(".go"); err != nil {
		t.Fatal(err)
	}
	if c.Text(".rows") != "b" || c.Bytes <= same {
		t.Fatalf("another value is sent (%d bytes, %d when unchanged): %s", c.Bytes, same, c.HTML())
	}
}

const classIR = `{"s":["<p","></p>"],"d":[{"t":"bclass","parts":[{"lit":"a b"},{"lit":" sel","if":{"p":["warm"]}}],"on":{"on":{"op":"==","args":[{"sig":["tab"]},{"lit":"env"}]},"off":{"op":"!","args":[{"sig":["open"]}]}}}]}`

// A class attribute with toggles reading signals carries the classes that
// hold at render and the binding the browser follows; the element's other
// classes are the server's.
func TestHostClassBindsSignals(t *testing.T) {
	c, _ := showClient(t, classIR, `"tab":{"kind":"signal","initial":"env"},"open":{"kind":"signal","initial":true},"warm":{"kind":"bool"}`, ``, hosttest.Behavior{
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["warm"] = true
			return st, nil, nil
		},
	})
	html := c.HTML()
	if !strings.Contains(html, `class="a b on sel"`) || !strings.Contains(html, `data-vk-b-class="[&#34;class&#34;,{&#34;off&#34;:[&#34;!&#34;`) {
		t.Fatalf("the class binding: %s", html)
	}
}
