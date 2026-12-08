package host_test

import (
	"context"
	"encoding/json"
	htmlpkg "html"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/uigen"
)

// The fixtures under testdata/chains are what vuka's compiler emits for
// its host IR goldens (vuka-lang/vuka transpile/testdata/hostir): a
// template's chains and signals, as the engine takes them.

// chainManifest is a manifest of one component rendering the fixture
// name, with state and events for every fixture's paths.
func chainManifest(t *testing.T, name, extra string) *host.Manifest {
	t.Helper()
	ir, err := os.ReadFile("testdata/chains/" + name + ".ir.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + string(ir) + `,
		"state":{"items":{"kind":"any"},"draft":{"kind":"any"},"likes":{"kind":"any"},"label":{"kind":"any"},"ready":{"kind":"any"},"limit":{"kind":"any"},"item":{"kind":"any"}` + extra + `},
		"events":["Save","Remove","Rename","Done","Add"]}]}`))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}

var jsAttrRe = regexp.MustCompile(` data-vk-js-([a-z]+)="([^"]*)"`)

// chainsOf is each chain attribute of the component's render, in order.
func chainsOf(t *testing.T, m *host.Manifest, st map[string]any, id string) []string {
	t.Helper()
	tr, err := host.RenderComponent(context.Background(), m.Components[0], st, id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, g := range jsAttrRe.FindAllStringSubmatch(html(tr), -1) {
		out = append(out, g[1]+" "+htmlpkg.UnescapeString(g[2]))
	}
	return out
}

// TestChainParity: every chain the compiler emits renders, outside a live
// session, exactly as ui.EncodeJS encodes the same chain written in Go — the
// op list the browser runtime already runs.
func TestChainParity(t *testing.T) {
	noop := func() {}
	menu, list, q := ui.Ref("menu"), ui.Ref("list"), ui.Ref("q")
	kind, agree := ui.Ref("kind"), ui.Ref("agree")
	files := []struct {
		name  string
		state string
		want  []ui.JSChain
	}{
		{"js_classes", `{}`, []ui.JSChain{
			ui.JS.AddClass(menu, "open", "wide"),
			ui.JS.RemoveClass(ui.This, "on"),
			ui.JS.ToggleClass("#x", "on"),
			ui.JS.ToggleClass(ui.Ref("menu", "list"), "dim"),
			ui.JS.AddClass(ui.Sel("#a", ".b"), "on").AddClass(ui.Sel(".z"), "on"),
			ui.JS.AddClass(ui.Closest(".card"), "on").RemoveClass(ui.Inner("li"), "on"),
			ui.JS.AddClass(ui.GetAttr("data-step"), "on").AddClass(ui.GetAttr("role", "alert").Page(), "x"),
			ui.JS.AddClass(ui.GetAttr("id", ui.Prefix("step-"), ui.Suffix("-x"), ui.Contains("y"), ui.Word("old"), "z"), "hit"),
		}},
		{"js_attrs", `{}`, []ui.JSChain{
			ui.JS.SetAttr(ui.Ref("user"), "readonly", ""),
			ui.JS.RemoveAttr(ui.Ref("user"), "readonly"),
			ui.JS.ToggleAttr(ui.This, "aria-pressed", "true", "false"),
			ui.JS.SetAttr(ui.This, "href", "javascript:alert(1)"),
		}},
		{"js_show", `{}`, []ui.JSChain{
			ui.JS.Show(menu),
			ui.JS.Show(menu, ui.Display("flex"), ui.Transition("ease-out duration-200", "opacity-0", "opacity-100"), ui.Time(300*time.Millisecond)),
			ui.JS.Hide(menu).Toggle(ui.This),
			ui.JS.Toggle(menu, ui.Display("grid")),
			ui.JS.Transition(menu, "a", "b", "c", ui.Time(time.Second)),
			ui.JS.Remove(ui.Closest("li")).Remove(ui.This),
		}},
		{"js_focus", `{"draft":"d1","likes":"7"}`, []ui.JSChain{
			ui.JS.Focus(q).FocusFirst(q).PushFocus().PushFocus(q).PopFocus(),
			ui.JS.Copy(ui.Ref("token")).CopyText("hi").ScrollTo(q),
			ui.JS.SetValue(q, "").SetValue(q, true).SetValue(q, "d1").SetValue(q, ui.Ref("token").Value()),
			ui.JS.SetText(ui.Ref("likes"), "8").SetText(ui.Ref("likes"), "7").SetText("#err", ui.LoadError),
			ui.JS.Exec(q, "data-cancel"),
			ui.JS.Busy().Busy(q, ui.Timeout(5*time.Second)).Busy(ui.Sel("#a"), ui.GetAttr("name", "q")),
		}},
		{"js_events", `{"label":"L"}`, []ui.JSChain{
			ui.JS.Debounce(150 * time.Millisecond).Throttle(time.Second),
			ui.JS.Key("Escape", "Enter").Prevent().Stop().Once(),
			ui.JS.Confirm(`Delete "x"?`).Confirm("Sure?", ui.NativeConfirm()),
			ui.JS.Dispatch(ui.This, "opened").Dispatch("#m", "x", ui.Detail("saved"), ui.NoBubble()),
			ui.JS.Call("confetti").Call("Picker.refresh", 3, "a", nil, "L", ui.This.Value(), ui.This.Checked()),
			ui.JS,
		}},
		{"js_branch", `{}`, []ui.JSChain{
			ui.JS.If(agree.Checked()).Hide(kind).ElseIf(kind.Value().Eq("a")).Show(kind).Else().Toggle(kind).End(),
			ui.JS.If(kind.Value()).If(ui.This.Is(".open")).End().ElseIf(ui.Sel("#x").Exists()).ElseIf(kind.Attr("open")).End(),
			ui.JS.If(kind.Value().And(agree.Checked(), kind.Is(".x"))).End(),
			ui.JS.If(agree.Checked().And(kind.Value()).Or(kind.Attr("open").Not())).End(),
			ui.JS.If(ui.All(kind.Value().Some(), ui.Any(agree.Checked().Some(), kind.Value().Some().Eq("a")), ui.Any())).End(),
			ui.JS.When(agree.Checked(), ui.JS.Show(kind)).Hide("#x"),
			ui.JS.When(agree.Checked(), ui.JS.Show(kind)).Else(ui.JS.Hide(kind)).Focus(kind),
			ui.JS.Prevent().Then(ui.JS.Show("#m").Hide("#n")),
		}},
		{"js_nav", `{}`, []ui.JSChain{
			ui.JS.Patch("/books?page=2").Navigate("/books/7"),
			ui.JS.PatchReplace("/books?tab=env"),
			ui.JS.Reload().Reload("#orders"),
			ui.JS.Navigate("javascript:alert(1)"),
		}},
		{"js_push", `{"items":[]}`, []ui.JSChain{
			ui.JS.Push(noop),
			ui.JS.Push(noop).Timeout(time.Second).Before(ui.JS.AddClass(ui.This, "wait")).OnSuccess(ui.JS.Hide(list)).OnError(ui.JS.SetText("#err", ui.LoadError)).After(noop),
			ui.JS.On(list).AddClass("dim").Hide().Push(noop).Commands().Show("#x"),
			ui.JS.On(list).Call("scrollIntoView").Busy(ui.Timeout(time.Second)),
		}},
	}
	for _, f := range files {
		t.Run(f.name, func(t *testing.T) {
			got := chainsOf(t, chainManifest(t, f.name, ""), state(t, f.state), "")
			if len(got) != len(f.want) {
				t.Fatalf("%d chains rendered, %d written in Go:\n%s", len(got), len(f.want), strings.Join(got, "\n"))
			}
			for i, ch := range f.want {
				j, err := ui.EncodeJS(context.Background(), ch)
				if err != nil {
					t.Fatal(err)
				}
				_, g, _ := strings.Cut(got[i], " ")
				if g != string(j) {
					t.Errorf("chain %d:\nengine %s\nGo     %s", i, g, j)
				}
			}
		})
	}
}

// TestChainsInSession: in a live session a push names the instance's
// handler of its event, its arguments resolved, as a send's call
// attribute does; its hooks are chains of their own.
func TestChainsInSession(t *testing.T) {
	got := chainsOf(t, chainManifest(t, "js_push", ""), state(t, `{"items":[{"id":7}]}`), "c1")
	want := []string{
		`click [["add_class",{"to":{"closest":"li"},"names":["busy"]}],["push",{"h":"c1:Remove","args":[7]}]]`,
		`click [["push",{"h":"c1:Rename","args":[7,"x",2,true,null,{"$read":{"to":{"sel":"#name"},"value":true}}],"timeout":5000,"keep":true}]]`,
		`click [["push",{"h":"c1:Save"}]]`,
		`click [["push",{"h":"c1:Save","before":[["add_class",{"names":["wait"]}]],"on_ok":[["hide",{"to":{"ref":"list"}}]],"on_error":[["set_text",{"to":{"sel":"#err"},"text":{"$read":{"error":true}}}]],"after":[["push",{"h":"c1:Done"}]],"timeout":1000}]]`,
		`click [["add_class",{"to":{"ref":"list"},"names":["dim"]}],["hide",{"to":{"ref":"list"}}],["push",{"h":"c1:Save"}],["show",{"to":{"sel":"#x"}}]]`,
		`click [["call",{"fn":"scrollIntoView","to":{"ref":"list"}}],["busy",{"to":{"ref":"list"},"timeout":1000}]]`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const signals = `,"open":{"kind":"signal","initial":false},"count":{"kind":"signal","initial":3},"name":{"kind":"signal","initial":"ada"},"draft":{"kind":"signal","initial":{"title":"t1"}},"tab":{"kind":"signal","initial":"home"},"n":{"kind":"signal","initial":0}`

// signalManifest is chainManifest with the fixture's signals declared.
func signalManifest(t *testing.T, name string) *host.Manifest {
	t.Helper()
	ir, err := os.ReadFile("testdata/chains/" + name + ".ir.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + string(ir) + `,
		"state":{"items":{"kind":"any"},"ready":{"kind":"any"},"limit":{"kind":"any"},"item":{"kind":"any"}` + signals + `},
		"events":["Save","Add"]}]}`))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}

// TestSignalRender: a signal's reads render as the runtime's bindings —
// a <vk-t> between tags, data-vk-b-<name> beside an attribute — with
// their values at the signals' initial values and the server's state,
// and its writes as state ops keyed by the instance and the field.
func TestSignalRender(t *testing.T) {
	m := signalManifest(t, "sig_reads")
	tr, err := host.RenderComponent(context.Background(), m.Components[0], state(t, `{"ready":"yes","limit":5,"items":[{"label":"L"}]}`), "c1")
	if err != nil {
		t.Fatal(err)
	}
	got := html(tr)
	for _, want := range []string{
		`<p><vk-t data-vk-b="{&#34;i&#34;:3,&#34;s&#34;:&#34;c1:count:1&#34;}">3</vk-t></p>`,
		`<vk-t data-vk-b="[&#34;+&#34;,{&#34;i&#34;:3,&#34;s&#34;:&#34;c1:count:1&#34;},1]">4</vk-t>`,
		`<vk-t data-vk-b="[&#34;!&#34;,{&#34;i&#34;:false,&#34;s&#34;:&#34;c1:open:1&#34;}]">true</vk-t>`,
		`>3</vk-t>`,  // len("ada")
		`>-3</vk-t>`, // -count
		`<vk-t data-vk-b="[&#34;&amp;&amp;&#34;,{&#34;i&#34;:false,&#34;s&#34;:&#34;c1:open:1&#34;},&#34;yes&#34;]">false</vk-t>`,
		`<vk-t data-vk-b="{&#34;i&#34;:{&#34;title&#34;:&#34;t1&#34;},&#34;p&#34;:[&#34;title&#34;],&#34;s&#34;:&#34;c1:draft:1&#34;}">t1</vk-t>`,
		`<section hidden data-vk-b-hidden=`,
		` aria-expanded="false" data-vk-b-aria-expanded=`,
		` data-n="3" data-vk-b-data-n=`,
		`<input value="ada" data-vk-b-value=`,
		` title="Hi ada, 3 new" data-vk-b-title=`,
		` disabled data-vk-b-disabled=`,
		`<i title="Lada" data-vk-b-title="[&#34;+&#34;,&#34;L&#34;,{&#34;i&#34;:&#34;ada&#34;,&#34;s&#34;:&#34;c1:name:1&#34;}]">L</i>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("render lacks %s\n%s", want, got)
		}
	}
	w := chainsOf(t, signalManifest(t, "sig_writes"), state(t, `{"item":{"id":1},"items":[{"id":"env","label":"Env"}]}`), "c1")
	want := []string{
		`click [["state_toggle",{"s":"c1:open:1","i":false}]]`,
		`click [["state_set",{"s":"c1:tab:1","i":"home","v":"env"}],["state_set",{"s":"c1:open:1","i":false,"v":false}]]`,
		`click [["state_inc",{"s":"c1:n:1","i":0,"by":1}]]`,
		`click [["state_inc",{"s":"c1:n:1","i":0,"by":-1}]]`,
		`click [["state_set",{"s":"c1:open:1","i":false,"v":false}],["push",{"h":"c1:Save"}]]`,
		`click [["state_set",{"s":"c1:draft:1","i":{"title":"t1"},"p":["title"],"v":""}],["push",{"h":"c1:Add","args":[{"id":1},2]}]]`,
		`click [["state_set",{"s":"c1:tab:1","i":"home","v":"home"}],["state_set",{"s":"c1:open:1","i":false,"v":true}],["push",{"h":"c1:Save"}]]`,
		`click [["state_set",{"s":"c1:tab:1","i":"home","v":"env"}]]`,
	}
	if strings.Join(w, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(w, "\n"), strings.Join(want, "\n"))
	}
}

// TestSignalStateOpsMatchGo: a signal's write is the op a Go page's
// ui.State write encodes, but for the key the engine gives it.
func TestSignalStateOpsMatchGo(t *testing.T) {
	j, err := ui.EncodeJS(context.Background(), ui.JS.Set(uigen.State("t", "home"), "env"))
	if err != nil {
		t.Fatal(err)
	}
	var ops [][]json.RawMessage
	json.Unmarshal(j, &ops)
	var args map[string]any
	json.Unmarshal(ops[0][1], &args)
	if string(ops[0][0]) != `"state_set"` || args["i"] != "home" || args["v"] != "env" || args["s"] == nil {
		t.Errorf("Go encodes %s", j)
	}
}

// TestSignalManifestErrors: signals are browser-owned, engine-enforced:
// no plain read, no URL, no key, never in a host's state; a write fits
// the signal's kind; a layout or a template reads none.
func TestSignalManifestErrors(t *testing.T) {
	sig := `"open":{"kind":"signal","initial":false}`
	for _, c := range []struct{ ir, state, want string }{
		{`{"s":["<p>","</p>"],"d":[{"t":"v","p":["open"],"esc":"text"}]}`, sig, "open is a signal"},
		{`{"s":["",""],"d":[{"t":"if","c":["open"],"then":{"s":["x"],"d":[]},"else":null}]}`, sig, "open is a signal"},
		{`{"s":["<b","></b>"],"d":[{"t":"send","event":"Add","args":[{"p":["open"]}]}]}`, sig, "open is a signal"},
		{`{"s":["<p>","</p>"],"d":[{"t":"bind","x":{"sig":["n"]}}]}`, sig + `,"n":{"kind":"int"}`, "n isn't a signal"},
		{`{"s":["<b","></b>"],"d":[{"t":"js","on":"click","ops":[["state_inc",{"sig":["open"],"by":1}]]}]}`, sig, "state_inc counts a number"},
		{`{"s":["<b","></b>"],"d":[{"t":"js","on":"click","ops":[["state_toggle",{"sig":["c"]}]]}]}`, `"c":{"kind":"signal","initial":2}`, "state_toggle flips a bool"},
		{`{"s":["<b","></b>"],"d":[{"t":"js","on":"click","ops":[["push",{"event":"Nope"}]]}]}`, sig, `event "Nope" isn't one`},
		{`{"s":["<b","></b>"],"d":[{"t":"js","on":"click","ops":[["frob",{}]]}]}`, sig, `unknown command "frob"`},
		{`{"s":["<b","></b>"],"d":[{"t":"js","on":"click","ops":[["set_attr",{"name":"onclick","value":"x"}]]}]}`, sig, "event handler attributes"},
		{`{"s":["<p>","</p>"],"d":[{"t":"js","on":"click","ops":[]}]}`, sig, "between a start tag's attributes"},
		{`{"s":["<b","></b>"],"d":[{"t":"bind","x":{"sig":["open"]}}]}`, sig, "between tags"},
		{`{"s":["<b","></b>"],"d":[{"t":"battr","name":"onclick","x":{"sig":["open"]}}]}`, sig, "can't read a signal"},
		{`{"s":["<p>","</p>"],"d":[{"t":"bind","x":{"op":"**","args":[]}}]}`, sig, "isn't one of the runtime's operations"},
		{`{"s":["<p></p>"],"d":[]}`, `"open":{"kind":"signal","url":"o"}`, "binds from no URL"},
		{`{"s":["<p></p>"],"d":[]}`, `"n":{"kind":"int","initial":1}`, "initial is a signal's"},
	} {
		_, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + c.ir + `,"state":{` + c.state + `},"events":["Add"]}]}`))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s / %s: got %v, want %q", c.ir, c.state, err, c.want)
		}
	}
	_, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":{"s":["x"],"d":[]},"state":{` + sig + `},"events":[],"key":{"path":["open"]}}]}`))
	if err == nil || !strings.Contains(err.Error(), "a key is the host's state") {
		t.Errorf("key on a signal: %v", err)
	}
	_, err = host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[],"templates":[{"name":"components.T","params":[],"children":false,"ir":{"s":["<p>","</p>"],"d":[{"t":"bind","x":{"sig":["open"]}}]}}]}`))
	if err == nil || !strings.Contains(err.Error(), "has no signal open") {
		t.Errorf("signal in a template: %v", err)
	}
	_, err = host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[],"layouts":[{"name":"site","ir":{"s":["<b","></b>",""],"d":[{"t":"js","on":"click","ops":[["push",{"event":"Add"}]]},{"t":"slot"}]}}]}`))
	if err == nil || !strings.Contains(err.Error(), "a layout binds no events") {
		t.Errorf("push in a layout: %v", err)
	}
	if _, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[],"layouts":[{"name":"site","ir":{"s":["<b","></b>",""],"d":[{"t":"js","on":"click","ops":[["toggle",{"to":{"ref":"nav"}}]]},{"t":"slot"}]}}]}`)); err != nil {
		t.Errorf("a layout's own chain: %v", err)
	}
}
