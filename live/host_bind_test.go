package live_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// Element reads and bound fields (vuka-lang/vuka#639): an event's
// this.value, this.checked and this.<attr> reach the host among the
// event's args; a bindvalue's writes are applied by the engine, the host
// called only when the component declares on_change — once per write.

const bindManifest = `{
  "v": 0,
  "name": "app",
  "routes": [{"path": "/", "component": "Search"}],
  "components": [{
    "name": "Search",
    "ir": {
      "s": [
        "<main><input class=\"q\"",
        "><input class=\"n\" type=\"number\"",
        "><input class=\"tag\"",
        "><ul>",
        "</ul><button class=\"pick\" data-id=\"7\" aria-label=\"seven\"",
        ">pick</button><input class=\"chk\" type=\"checkbox\" checked",
        "><input class=\"txt\" value=\"hello\"",
        "><p class=\"picked\">",
        "</p></main>"
      ],
      "d": [
        {"t": "bindvalue", "field": "q"},
        {"t": "bindvalue", "field": "n", "pace": {"kind": "throttle", "ms": 1000}},
        {"t": "bindvalue", "field": "tag"},
        {"t": "for", "over": ["shown"], "as": "it", "tree": {"s": ["<li>", "</li>"], "d": [{"t": "v", "p": ["it"], "esc": "text"}]}},
        {"t": "send", "event": "Pick", "args": [{"el": {"attr": "data-id"}}, {"el": {"attr": "aria-label"}}, {"lit": 1}]},
        {"t": "send", "event": "Check", "on": "change", "args": [{"el": "checked"}]},
        {"t": "send", "event": "Txt", "on": "input", "args": [{"el": "value"}]},
        {"t": "v", "p": ["picked"], "esc": "text"}
      ]
    },
    "state": {
      "q": {"kind": "string", "bind": {"debounce": 300}},
      "tag": {"kind": "string", "url": "tag", "bind": {"debounce": 0}},
      "n": {"kind": "int", "bind": {"debounce": 0}},
      "shown": {"kind": "any"},
      "picked": {"kind": "any"}
    },
    "events": ["Pick", "Check", "Txt"]%ONCHANGE%
  }]
}`

var fruits = []any{"apple", "apricot", "banana", "cherry"}

func bindBehaviors() map[string]hosttest.Behavior {
	record := func(st map[string]any, args []any) (map[string]any, error) {
		st["picked"] = args
		return st, nil
	}
	return map[string]hosttest.Behavior{"Search": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["shown"] = filter(st["q"])
			return st, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){"Pick": record, "Check": record, "Txt": record},
	}}
}

func filter(q any) []any {
	s, _ := q.(string)
	out := []any{}
	for _, f := range fruits {
		if strings.HasPrefix(f.(string), s) {
			out = append(out, f)
		}
	}
	return out
}

func bindApp(t *testing.T, onChange bool, b host.HostBridge) *host.App {
	t.Helper()
	src := strings.Replace(bindManifest, "%ONCHANGE%", map[bool]string{false: "", true: `, "on_change": true`}[onChange], 1)
	m, err := host.DecodeManifest([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, b)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func typeInto(t *testing.T, c interface {
	Fire(string, ui.Event) error
}, sel, v string) {
	t.Helper()
	if err := c.Fire(sel, ui.Event{Type: "input", Value: v}); err != nil {
		t.Fatal(err)
	}
}

// Without on_change, a write is the engine's alone: the field takes the
// value (converted to its kind), the page renders it and writes the
// address for a URL-bound field — and the host is never called.
func TestHostBindZeroHostCalls(t *testing.T) {
	f := hosttest.NewFake(bindBehaviors())
	c := hostClient(t, bindApp(t, false, f), "/")
	h := c.HTML()
	for _, want := range []string{
		`<input class="q" value="" data-vk-js-input="[[&#34;debounce&#34;,{&#34;ms&#34;:300}],[&#34;push&#34;,{&#34;h&#34;:&#34;c1:vkbind.q&#34;}]]">`,
		`<input class="n" type="number" value="" data-vk-js-input="[[&#34;throttle&#34;,{&#34;ms&#34;:1000}],[&#34;push&#34;,{&#34;h&#34;:&#34;c1:vkbind.n&#34;}]]">`,
	} {
		if !strings.Contains(h, want) {
			t.Fatalf("no %s in\n%s", want, h)
		}
	}
	f.Reset()
	typeInto(t, c, ".q", "ap")
	typeInto(t, c, ".n", "12")
	if calls := f.Calls(); len(calls) != 0 {
		t.Fatalf("the host was called: %+v", calls)
	}
	if h := c.HTML(); !strings.Contains(h, `<input class="q" value="ap"`) || !strings.Contains(h, `<input class="n" type="number" value="12"`) {
		t.Fatalf("the writes aren't rendered:\n%s", h)
	}
	// the state the next host call is given holds the writes, kinds kept
	if err := c.Click(".pick"); err != nil {
		t.Fatal(err)
	}
	if ev := f.CallsOf("event"); len(ev) != 1 || js(ev[0].State["q"]) != `"ap"` || js(ev[0].State["n"]) != `12` {
		t.Fatalf("the event's state: %+v", ev)
	}
	// an empty number is null; one that isn't a number fails the write
	if m, err := c.Event(ui.Event{Target: "c1:vkbind.n", Type: "input"}); err != nil || m.Error != "" {
		t.Fatalf("an empty number: %+v %v", m, err)
	}
	if !strings.Contains(c.HTML(), `<input class="n" type="number" value=""`) {
		t.Fatalf("an empty number isn't null:\n%s", c.HTML())
	}
	if m, err := c.Event(ui.Event{Target: "c1:vkbind.n", Type: "input", Value: "twelve"}); err != nil || !strings.Contains(m.Error, "isn't an int") {
		t.Fatalf("a bad number: %+v %v", m, err)
	}
	if n := len(f.Calls()); n != 1 {
		t.Fatalf("%d host calls, want the one event", n)
	}
}

// With on_change, each write is one change call — the state with the
// write applied, the field named — and the host's state is the page's; a
// write that changes nothing calls nothing; a failing hook keeps the
// state the instance had.
func TestHostBindOnChange(t *testing.T) {
	ch := hosttest.NewChanging(bindBehaviors(), map[string]hosttest.ChangeFunc{"Search": func(st map[string]any, changed []string) (map[string]any, error) {
		if st["q"] == "boom" {
			return nil, errors.New("boom")
		}
		st["shown"] = filter(st["q"])
		return st, nil
	}})
	c := hostClient(t, bindApp(t, true, ch), "/")
	ch.Reset()
	typeInto(t, c, ".q", "ap")
	calls := ch.Calls()
	if len(calls) != 1 || calls[0].Method != "change" || !reflect.DeepEqual(calls[0].Args, []any{"q"}) || calls[0].State["q"] != "ap" {
		t.Fatalf("calls %+v", calls)
	}
	if got := c.Text("ul"); got != "appleapricot" {
		t.Fatalf("the host's state isn't rendered: %q", got)
	}
	typeInto(t, c, ".q", "ap") // the same value: no write
	typeInto(t, c, ".q", "c")
	if n := len(ch.CallsOf("change")); n != 2 {
		t.Fatalf("%d change calls, want 2", n)
	}
	if got := c.Text("ul"); got != "cherry" {
		t.Fatalf("got %q", got)
	}
	if m, err := c.Event(ui.Event{Target: "c1:vkbind.q", Type: "input", Value: "boom"}); err != nil || !strings.Contains(m.Error, "boom") {
		t.Fatalf("a failing change hook: %+v %v", m, err)
	}
	ch.Reset()
	if err := c.Click(".pick"); err != nil {
		t.Fatal(err)
	}
	if ev := ch.CallsOf("event"); len(ev) != 1 || ev[0].State["q"] != "c" {
		t.Fatalf("the failed write's state: %+v", ev)
	}
}

// A write of a URL-bound field writes the address, as an event's does.
// (The test client navigates to the address it is given, which calls
// update; the web socket answers a page's own move without one.)
func TestHostBindURL(t *testing.T) {
	f := hosttest.NewFake(bindBehaviors())
	c := hostClient(t, bindApp(t, false, f), "/?tag=a")
	if !strings.Contains(c.HTML(), `<input class="tag" value="a"`) {
		t.Fatalf("the URL didn't bind:\n%s", c.HTML())
	}
	typeInto(t, c, ".tag", "b c")
	if !strings.HasSuffix(c.URL(), "/?tag=b+c") {
		t.Fatalf("the URL-bound field isn't in the address: %s", c.URL())
	}
	for _, call := range f.Calls() {
		if call.Method != "mount" && call.Method != "update" {
			t.Fatalf("calls %s", methods(f))
		}
	}
}

// A component declaring on_change with a host that takes no change call
// fails its writes.
func TestHostBindOnChangeWithoutBridge(t *testing.T) {
	c := hostClient(t, bindApp(t, true, hosttest.NewFake(bindBehaviors())), "/")
	if m, err := c.Event(ui.Event{Target: "c1:vkbind.q", Type: "input", Value: "x"}); err != nil || m.Error == "" {
		t.Fatalf("got %+v %v", m, err)
	}
}

// Element reads render as the runtime's read markers and reach the host
// as the event's args, read off the element when the event fires.
func TestHostElementReads(t *testing.T) {
	f := hosttest.NewFake(bindBehaviors())
	c := hostClient(t, bindApp(t, false, f), "/")
	if h := c.HTML(); !strings.Contains(h, `&#34;args&#34;:[{&#34;$read&#34;:{&#34;attr&#34;:&#34;data-id&#34;}},{&#34;$read&#34;:{&#34;attr&#34;:&#34;aria-label&#34;}},1]`) ||
		!strings.Contains(h, `data-vk-js-change="[[&#34;push&#34;,{&#34;h&#34;:&#34;c1:Check&#34;,&#34;args&#34;:[{&#34;$read&#34;:{&#34;checked&#34;:true}}]}]]"`) {
		t.Fatalf("no read markers:\n%s", h)
	}
	for _, step := range []struct {
		do   func() error
		want string
	}{
		{func() error { return c.Click(".pick") }, `["7","seven",1]`},
		{func() error { return c.Fire(".chk", ui.Event{Type: "change"}) }, `[true]`},
		{func() error { return c.Fire(".txt", ui.Event{Type: "input"}) }, `["hello"]`},
	} {
		f.Reset()
		if err := step.do(); err != nil {
			t.Fatal(err)
		}
		ev := f.CallsOf("event")
		if len(ev) != 1 || js(ev[0].Args) != step.want {
			t.Fatalf("args %+v, want %s", ev, step.want)
		}
	}
	if got := c.Text(".picked"); got != `["hello"]` {
		t.Fatalf("picked %q", got)
	}
}

// Outside a live session a bindvalue renders the value alone.
func TestHostBindStatic(t *testing.T) {
	m, err := host.DecodeManifest([]byte(strings.Replace(bindManifest, "%ONCHANGE%", "", 1)))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := host.Render(m.Components[0].IR, map[string]any{"q": `a"b`, "n": 3.0}, "")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	tr.HTML(&b, nil)
	if h := b.String(); !strings.Contains(h, `<input class="q" value="a&#34;b">`) || !strings.Contains(h, `type="number" value="3">`) {
		t.Fatalf("got %s", h)
	}
}

// The manifest's rules: a bindvalue binds a bound state field of the
// component, between an input's, a select's or a textarea's attributes;
// element reads are send args.
func TestHostBindManifestErrors(t *testing.T) {
	base := strings.Replace(bindManifest, "%ONCHANGE%", "", 1)
	for _, c := range []struct{ from, to, want string }{
		{`"n": {"kind": "int", "bind": {"debounce": 0}}`, `"n": {"kind": "int"}`, "state field n isn't bound"},
		{`{"t": "bindvalue", "field": "q"}`, `{"t": "bindvalue", "field": "nope"}`, `declares no field "nope"`},
		{`<main><input class=\"q\"`, `<main><div class=\"q\"`, "not a <div>"},
		{`{"t": "bindvalue", "field": "q"}`, `{"t": "bindvalue", "field": "q", "pace": {"kind": "later", "ms": 1}}`, `not "debounce" or "throttle"`},
		{`"bind": {"debounce": 300}`, `"bind": {"debounce": -1}`, "isn't a number of milliseconds"},
		{`{"el": "checked"}`, `{"el": "text"}`, `not "text"`},
		{`{"el": "checked"}`, `{"el": "checked", "p": ["q"]}`, "el alone"},
		{`{"el": {"attr": "data-id"}}`, `{"el": {"attr": "on click"}}`, "isn't an attribute's name"},
	} {
		src := strings.Replace(base, c.from, c.to, 1)
		if src == base {
			t.Fatalf("%s isn't in the manifest", c.from)
		}
		if _, err := host.DecodeManifest([]byte(src)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s → %s: got %v, want %q", c.from, c.to, err, c.want)
		}
	}
}
