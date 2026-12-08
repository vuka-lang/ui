package host_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
)

func decode(t *testing.T, ir string) *host.Tree {
	t.Helper()
	tr, err := host.DecodeTree([]byte(ir))
	if err != nil {
		t.Fatalf("decode %s: %v", ir, err)
	}
	return tr
}

func state(t *testing.T, js string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(js), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func html(t *ui.Tree) string {
	var b strings.Builder
	t.HTML(&b, nil)
	return b.String()
}

// checkAligned fails unless every tree of t has one static more than it
// has dynamics, as the engine's trees do.
func checkAligned(t *testing.T, tr *ui.Tree) {
	t.Helper()
	if len(tr.Statics) != len(tr.Dyn)+1 {
		t.Fatalf("tree %#x: %d statics, %d dynamics", tr.Key, len(tr.Statics), len(tr.Dyn))
	}
	for _, d := range tr.Dyn {
		switch d := d.(type) {
		case *ui.Tree:
			checkAligned(t, d)
		case *ui.TreeList:
			for _, it := range d.Items {
				checkAligned(t, it)
			}
		case string:
		default:
			t.Fatalf("dynamic %T", d)
		}
	}
}

// Each node kind renders as a Go component's markup would, into the
// engine's tree: values and concats strings, ifs and fors tree lists.
func TestRenderGoldens(t *testing.T) {
	for _, tc := range []struct {
		name, ir, state, id, want string
	}{
		{"value text", `{"s":["<p>","</p>"],"d":[{"t":"v","p":["user","name"],"esc":"text"}]}`,
			`{"user":{"name":"Ada"}}`, "", `<p>Ada</p>`},
		{"value kinds", `{"s":["<p>","|","|","|","|","|","</p>"],"d":[
			{"t":"v","p":["n"],"esc":"text"},{"t":"v","p":["f"],"esc":"text"},{"t":"v","p":["b"],"esc":"text"},
			{"t":"v","p":["z"],"esc":"text"},{"t":"v","p":["missing"],"esc":"text"},{"t":"v","p":["l"],"esc":"text"}]}`,
			`{"n":42,"f":1.5,"b":false,"z":null,"l":[1,"a"]}`, "", `<p>42|1.5|false|||[1,&#34;a&#34;]</p>`},
		{"value list index", `{"s":["<p>","</p>"],"d":[{"t":"v","p":["xs","1","n"],"esc":"text"}]}`,
			`{"xs":[{"n":1},{"n":2}]}`, "", `<p>2</p>`},
		{"escape text", `{"s":["<p>","</p>"],"d":[{"t":"v","p":["s"],"esc":"text"}]}`,
			`{"s":"<b>\"Tom\" & 'Jerry'</b>"}`, "", `<p>&lt;b&gt;&#34;Tom&#34; &amp; &#39;Jerry&#39;&lt;/b&gt;</p>`},
		{"escape attr", `{"s":["<p title=\"","\"></p>"],"d":[{"t":"v","p":["s"],"esc":"attr"}]}`,
			`{"s":"a\"><script>x</script>"}`, "", `<p title="a&#34;&gt;&lt;script&gt;x&lt;/script&gt;"></p>`},
		{"escape url attr", `{"s":["<a href=\"","\">x</a><a href=\"","\">y</a>"],"d":[{"t":"v","p":["bad"],"esc":"attr"},{"t":"v","p":["good"],"esc":"attr"}]}`,
			`{"bad":"javascript:alert(1)","good":"/users?id=1&x=2"}`, "", `<a href="about:invalid#TemplFailedSanitizationURL">x</a><a href="/users?id=1&amp;x=2">y</a>`},
		{"cat", `{"s":["<p class=\"","\"></p>"],"d":[{"t":"cat","parts":[{"lit":"btn "},{"p":["tone"]},{"lit":" n"},{"lit":3},{"p":["none"]},{"lit":null}]}]}`,
			`{"tone":"warm"}`, "", `<p class="btn warm n3"></p>`},
		{"cat escapes", `{"s":["<p class=\"","\">","</p>"],"d":[{"t":"cat","parts":[{"p":["a"]},{"lit":"\""}]},{"t":"cat","parts":[{"lit":"<"},{"p":["a"]}]}]}`,
			`{"a":"x&y"}`, "", `<p class="x&amp;y&#34;">&lt;x&amp;y</p>`},
		{"if then", `{"s":["<div>","</div>"],"d":[{"t":"if","c":["on"],"then":{"s":["<b>","</b>"],"d":[{"t":"v","p":["on"],"esc":"text"}]},"else":{"s":["<i>off</i>"],"d":[]}}]}`,
			`{"on":"yes"}`, "", `<div><b>yes</b></div>`},
		{"if else", `{"s":["<div>","</div>"],"d":[{"t":"if","c":["on"],"then":{"s":["<b>on</b>"],"d":[]},"else":{"s":["<i>off</i>"],"d":[]}}]}`,
			`{"on":0}`, "", `<div><i>off</i></div>`},
		{"if no else", `{"s":["<div>","</div>"],"d":[{"t":"if","c":{"p":["on"]},"then":{"s":["<b>on</b>"],"d":[]},"else":null}]}`,
			`{"on":{}}`, "", `<div></div>`},
		{"if eq", `{"s":["<div>","</div>"],"d":[{"t":"if","c":{"op":"eq","l":{"p":["n"]},"r":{"lit":1}},"then":{"s":["one"],"d":[]},"else":{"s":["other"],"d":[]}}]}`,
			`{"n":1.0}`, "", `<div>one</div>`},
		{"if ne", `{"s":["<div>","</div>"],"d":[{"t":"if","c":{"op":"ne","l":{"p":["s"]},"r":{"lit":"1"}},"then":{"s":["differ"],"d":[]},"else":null}]}`,
			`{"s":1}`, "", `<div>differ</div>`},
		{"if attr", `{"s":["<input","></input>"],"d":[{"t":"if","c":["off"],"then":{"s":[" disabled"],"d":[]},"else":null}]}`,
			`{"off":true}`, "", `<input disabled></input>`},
		{"for", `{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["items"],"as":"it","key":["id"],"tree":{"s":["<li>","</li>"],"d":[{"t":"v","p":["it","text"],"esc":"text"}]}}]}`,
			`{"items":[{"id":1,"text":"a"},{"id":2,"text":"b"}]}`, "", `<ul><li data-vk-key="1">a</li><li data-vk-key="2">b</li></ul>`},
		{"for key where written", `{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["items"],"as":"it","key":["id"],"keyat":[1,11],"tree":{"s":["<li id=\"","\" class=\"r\" title=\"t\">","</li>"],"d":[{"t":"v","p":["it","text"],"esc":"attr"},{"t":"v","p":["it","text"],"esc":"text"}]}}]}`,
			`{"items":[{"id":1,"text":"a"},{"id":2,"text":"b"}]}`, "", `<ul><li id="a" class="r" data-vk-key="1" title="t">a</li><li id="b" class="r" data-vk-key="2" title="t">b</li></ul>`},
		{"for key last static", `{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["items"],"as":"it","key":["id"],"keyat":[1,1],"tree":{"s":["<li id=\"","\">","</li>"],"d":[{"t":"v","p":["it","text"],"esc":"attr"},{"t":"v","p":["it","text"],"esc":"text"}]}}]}`,
			`{"items":[{"id":1,"text":"a"}]}`, "", `<ul><li id="a"` + ` data-vk-key="1">a</li></ul>`},
		{"for null", `{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["items"],"as":"it","key":null,"tree":{"s":["<li></li>"],"d":[]}}]}`,
			`{}`, "", `<ul></ul>`},
		{"for over item and state", `{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["xs"],"as":"x","tree":{"s":["<li>","-","</li>"],"d":[{"t":"v","p":["x"],"esc":"text"},{"t":"v","p":["sep"],"esc":"text"}]}}]}`,
			`{"xs":["a","b"],"sep":"!"}`, "", `<ul><li>a-!</li><li>b-!</li></ul>`},
		{"send", `{"s":["<button","></button>"],"d":[{"t":"send","event":"Inc"}]}`,
			`{}`, "c4", `<button data-vk-on-click="c4:Inc"></button>`},
		{"send args", `{"s":["<button","></button>"],"d":[{"t":"send","event":"Pick","args":[{"p":["id"]},{"lit":"x\"<"},{"lit":null}],"on":"dblclick"}]}`,
			`{"id":7}`, "c4", `<button data-vk-on-dblclick="c4:Pick:7,&#34;x\&#34;&lt;&#34;,null"></button>`},
		{"send without session", `{"s":["<button","></button>"],"d":[{"t":"send","event":"Inc"}]}`,
			`{}`, "", `<button></button>`},
		{"submit", `{"s":["<form","></form>"],"d":[{"t":"submit","event":"Save"}]}`,
			`{}`, "c2", `<form data-vk-on-submit="c2:Save"></form>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, err := host.Render(decode(t, tc.ir), state(t, tc.state), tc.id)
			if err != nil {
				t.Fatal(err)
			}
			checkAligned(t, tr)
			if got := html(tr); got != tc.want {
				t.Fatalf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

// An if is a list of the arm it takes, a for a list of its items keyed by
// their key path's values, as the engine keys a Go block's items: what
// lets a diff move an item rather than render it again.
func TestRenderLists(t *testing.T) {
	ir := decode(t, `{"s":["<div>","","</div>"],"d":[
		{"t":"if","c":["on"],"then":{"s":["<b>on</b>"],"d":[]},"else":null},
		{"t":"for","over":["groups"],"as":"it","key":["id"],"tree":{"s":["<section><h2>","</h2>","</section>"],"d":[
			{"t":"v","p":["it","name"],"esc":"text"},
			{"t":"for","over":["it","items"],"as":"it","key":["sku"],"tree":{"s":["<p>","/","</p>"],"d":[
				{"t":"v","p":["it","sku"],"esc":"text"},
				{"t":"v","p":["title"],"esc":"text"}]}}]}}]}`)
	st := state(t, `{"on":false,"title":"T","groups":[
		{"id":1,"name":"g1","items":[{"sku":"a"},{"sku":"b"}]},
		{"id":"two","name":"g2","items":[{"sku":"c"},{"sku":null,"nosku":true}]}]}`)
	tr, err := host.Render(ir, st, "")
	if err != nil {
		t.Fatal(err)
	}
	checkAligned(t, tr)
	want := `<div><section data-vk-key="1"><h2>g1</h2><p data-vk-key="a">a/T</p><p data-vk-key="b">b/T</p></section><section data-vk-key="two"><h2>g2</h2><p>c/T</p><p>/T</p></section></div>`
	if got := html(tr); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	branch := tr.Dyn[0].(*ui.TreeList)
	if len(branch.Items) != 0 {
		t.Fatalf("a false if without else: %d items", len(branch.Items))
	}
	groups := tr.Dyn[1].(*ui.TreeList)
	if strings.Join(groups.Keys, ",") != "int=1,string=two" {
		t.Fatalf("outer keys %q", groups.Keys)
	}
	// the inner loop's as shadows the outer's: it.sku is the inner item's
	inner := groups.Items[0].Dyn[2].(*ui.TreeList)
	if strings.Join(inner.Keys, ",") != "string=a,string=b" {
		t.Fatalf("inner keys %q", inner.Keys)
	}
	// an item without a key: the list pairs by position
	if keys := groups.Items[1].Dyn[2].(*ui.TreeList).Keys; keys != nil {
		t.Fatalf("a list with an item missing its key: keys %q", keys)
	}
	// every item renders the same IR tree: one Key, statics shared
	if groups.Items[0].Key != groups.Items[1].Key || &groups.Items[0].Statics[0] != &groups.Items[1].Statics[0] {
		t.Fatal("items of one loop key or share their statics apart")
	}
	if groups.Items[0].Key == tr.Key || inner.Items[0].Key == groups.Items[0].Key {
		t.Fatal("trees with other statics share a key")
	}
	again, _ := host.Render(ir, st, "")
	if again.Key != tr.Key || &again.Statics[0] != &tr.Statics[0] || again == tr {
		t.Fatal("a render again keys apart, copies its statics, or reuses a tree")
	}
}

// JSON truthiness: false, null, 0, "", [] and {} are false.
func TestCondTruthiness(t *testing.T) {
	ir := decode(t, `{"s":["","",""],"d":[{"t":"if","c":["v"],"then":{"s":["T"],"d":[]},"else":{"s":["F"],"d":[]}},
		{"t":"if","c":{"op":"eq","l":{"p":["v"]},"r":{"p":["w"]}},"then":{"s":["="],"d":[]},"else":{"s":["≠"],"d":[]}}]}`)
	for _, tc := range []struct{ v, w, want string }{
		{`false`, `0`, "F≠"}, {`null`, `null`, "F="}, {`0`, `0.0`, "F="}, {`""`, `""`, "F="},
		{`[]`, `[]`, "F="}, {`{}`, `{}`, "F="}, {`true`, `true`, "T="}, {`-1`, `1`, "T≠"},
		{`"0"`, `0`, "T≠"}, {`" "`, `""`, "T≠"}, {`[0]`, `[0]`, "T="}, {`{"a":null}`, `{"a":null}`, "T="},
		{`{"a":1}`, `{"a":2}`, "T≠"},
	} {
		tr, err := host.Render(ir, state(t, `{"v":`+tc.v+`,"w":`+tc.w+`}`), "")
		if err != nil {
			t.Fatal(err)
		}
		if got := html(tr); got != tc.want {
			t.Errorf("v=%s w=%s: %s, want %s", tc.v, tc.w, got, tc.want)
		}
	}
	// a state built in Go, not decoded JSON, reads the same
	tr, _ := host.Render(ir, map[string]any{"v": 0, "w": float32(0)}, "")
	if got := html(tr); got != "F=" {
		t.Errorf("Go numbers: %s", got)
	}
}

func TestRenderErrors(t *testing.T) {
	ir := decode(t, `{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["items"],"as":"it","tree":{"s":["<li></li>"],"d":[]}}]}`)
	_, err := host.Render(ir, state(t, `{"items":"abc"}`), "")
	if err == nil || !strings.Contains(err.Error(), "items is a string, not a list") {
		t.Fatalf("for over a string: %v", err)
	}
}

// Malformed IR is an error naming the node, never a silent miscompile.
func TestDecodeTreeErrors(t *testing.T) {
	for _, tc := range []struct{ ir, want string }{
		{`[]`, "ir: want an object"},
		{`{"s":["a"],"d":[],"x":1}`, `ir: unknown field "x"`},
		{`{"d":[]}`, "ir: a tree has statics"},
		{`{"s":["a","b"],"d":[]}`, "ir: 2 statics around 0 dynamics"},
		{`{"s":["<p>","</p>"],"d":[{"t":"html","p":["x"]}]}`, `ir.d[0]: unknown node type "html"`},
		{`{"s":["<p>","</p>"],"d":[{"p":["x"]}]}`, `ir.d[0]: a dynamic is an object with a node type`},
		{`{"s":["<p>","</p>"],"d":[{"t":"v","p":["x"]}]}`, `ir.d[0] (v): missing "esc"`},
		{`{"s":["<p>","</p>"],"d":[{"t":"v","p":["x"],"esc":"raw"}]}`, `ir.d[0] (v).esc: "raw", not text, attr or html`},
		{`{"s":["<p>","</p>"],"d":[{"t":"v","p":[],"esc":"text"}]}`, `ir.d[0] (v).p: an empty path`},
		{`{"s":["<p>","</p>"],"d":[{"t":"v","p":"x","esc":"text"}]}`, `ir.d[0] (v).p: a path is a list of strings`},
		{`{"s":["<p>","</p>"],"d":[{"t":"v","p":["x"],"esc":"text","args":[]}]}`, `ir.d[0] (v): unknown field "args"`},
		{`{"s":["<p>","</p>"],"d":[{"t":"cat","parts":[{"p":["a"],"lit":1}]}]}`, `ir.d[0] (cat).parts[0]: a value-or-literal has p or lit`},
		{`{"s":["<p>","</p>"],"d":[{"t":"cat","parts":[{"x":1}]}]}`, `ir.d[0] (cat).parts[0]: unknown field "x"`},
		{`{"s":["<p>","</p>"],"d":[{"t":"if","c":{"op":"lt","l":{"lit":1},"r":{"lit":2}},"then":{"s":[""],"d":[]}}]}`, `ir.d[0] (if).c.op: "lt"`},
		{`{"s":["<p>","</p>"],"d":[{"t":"if","c":["x"]}]}`, `ir.d[0] (if): missing "then"`},
		{`{"s":["<p>","</p>"],"d":[{"t":"if","c":["x"],"then":{"s":["<b>"],"d":[]}}]}`, `ir.d[0] (if).then: it ends inside <b>`},
		{`{"s":["<p>","</p>"],"d":[{"t":"for","over":["x"],"as":"a b","tree":{"s":[""],"d":[]}}]}`, `ir.d[0] (for).as: "a b" isn't a name`},
		{`{"s":["<p>","</p>"],"d":[{"t":"for","over":["x"],"as":"it","tree":{"s":["</p>"],"d":[]}}]}`, `ir.d[0] (for).tree.s[0]: </p> closes an element the tree didn't open`},
		{`{"s":["<p>","</p>"],"d":[{"t":"send","event":"Add"}]}`, `ir.d[0] (send): an event binding renders between a start tag's attributes, not <p>`},
		{`{"s":["<p","></p>"],"d":[{"t":"send","event":"1Add"}]}`, `ir.d[0] (send).event: "1Add" isn't an event's name`},
		{`{"s":["<p","></p>"],"d":[{"t":"send","event":"Add","on":"Click"}]}`, `ir.d[0] (send).on: "Click" isn't a DOM event's name`},
		{`{"s":["<p","></p>"],"d":[{"t":"v","p":["x"],"esc":"text"}]}`, `ir.d[0] (v): a value renders in text or in a quoted attribute value, not the start tag <p>`},
		{`{"s":["<script>","</script>"],"d":[{"t":"v","p":["x"],"esc":"text"}]}`, `ir.d[0] (v): nothing dynamic renders inside the content of <script>`},
		{`{"s":["<!-- ","--><p></p>"],"d":[{"t":"v","p":["x"],"esc":"text"}]}`, `ir.d[0] (v): nothing dynamic renders inside a comment`},
		{`{"s":["<p title=","></p>"],"d":[{"t":"v","p":["x"],"esc":"attr"}]}`, `ir.d[0] (v): a dynamic in the unquoted value of title on <p>: quote it`},
		{`{"s":["<p><b></p>"],"d":[]}`, `ir.s[0]: </p> closes <b>`},
		{`{"s":["<p>"],"d":[]}`, `ir: the markup ends inside <p>`},
	} {
		_, err := host.DecodeTree([]byte(tc.ir))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\n  got  %v\n  want …%s…", tc.ir, err, tc.want)
		}
	}
}

// A decoded tree marshals back to the IR it was, field for field.
func TestTreeRoundTrip(t *testing.T) {
	src := `{"s":["<div class=\"","\"","><ul>","</ul>","</div>"],"d":[
		{"t":"cat","parts":[{"lit":"a "},{"p":["c"]},{"lit":null}]},
		{"t":"send","event":"Go","args":[{"p":["id"]},{"lit":{"k":[1]}}],"on":"click"},
		{"t":"for","over":["xs"],"as":"x","key":["id"],"tree":{"s":["<li>","</li>"],"d":[{"t":"v","p":["x","id"],"esc":"text"}]}},
		{"t":"if","c":{"op":"ne","l":{"p":["c"]},"r":{"lit":""}},"then":{"s":["<b>","</b>"],"d":[{"t":"v","p":["c"],"esc":"text"}]},"else":{"s":[""],"d":[]}}]}`
	tr := decode(t, src)
	j, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	back := decode(t, string(j))
	st := state(t, `{"c":"x","id":3,"xs":[{"id":1}]}`)
	a, _ := host.Render(tr, st, "c1")
	b, _ := host.Render(back, st, "c1")
	if html(a) != html(b) || a.Key != b.Key {
		t.Fatalf("round trip:\n%s\n%s\n%s", j, html(a), html(b))
	}
	var x, y any
	json.Unmarshal([]byte(src), &x)
	json.Unmarshal(j, &y)
	xs, _ := json.Marshal(x)
	ys, _ := json.Marshal(y)
	if string(xs) != string(ys) {
		t.Fatalf("marshals as\n%s\nnot\n%s", ys, xs)
	}
}

// A tree whose markup is one element takes the instance's root
// attributes on it, as a frame of JSX does (ui.RootAttrs); anything else
// is left to the session's <vk-c> wrapper.
func TestRootAttrs(t *testing.T) {
	m := manifestOf(t, `{"s":["  <main class=\"","\"><p>","</p></main>\n"],"d":[{"t":"v","p":["a"],"esc":"attr"},{"t":"v","p":["a"],"esc":"text"}]}`)
	h := host.New(m.Components[0], nil)
	n, ok := ui.RootAttrs(h.Render(), ui.Attr{Name: "data-vk-id", Value: "c9"}, ui.Attr{Name: "data-vk-key", Value: 3})
	if !ok {
		t.Fatal("one element: no root attributes")
	}
	tr, err := ui.BuildTree(context.Background(), n, true)
	if err != nil {
		t.Fatal(err)
	}
	checkAligned(t, tr)
	if got, want := html(tr), `  <main data-vk-id="c9" data-vk-key="3" class=""><p></p></main>`+"\n"; got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	for _, ir := range []string{
		`{"s":["<p></p><p></p>"],"d":[]}`,
		`{"s":["text"],"d":[]}`,
		`{"s":["<p></p>",""],"d":[{"t":"v","p":["a"],"esc":"text"}]}`,
		`{"s":["",""],"d":[{"t":"if","c":["a"],"then":{"s":["<p></p>"],"d":[]},"else":null}]}`,
		`{"s":["<p>a</p>x"],"d":[]}`,
	} {
		h := host.New(manifestOf(t, ir).Components[0], nil)
		if _, ok := ui.RootAttrs(h.Render(), ui.Attr{Name: "data-vk-id", Value: "c9"}); ok {
			t.Errorf("%s: root attributes on markup that isn't one element", ir)
		}
	}
}

func manifestOf(t *testing.T, ir string) *host.Manifest {
	t.Helper()
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + ir + `,"state":{"a":{"kind":"any"}},"events":[]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// FuzzDecodeTree: any input decodes or fails, never panics, and a tree
// that decodes renders.
func FuzzDecodeTree(f *testing.F) {
	f.Add(`{"s":["<p class=\"","\">","</p>"],"d":[{"t":"v","p":["a"],"esc":"attr"},{"t":"for","over":["xs"],"as":"x","key":["id"],"tree":{"s":["<i","></i>"],"d":[{"t":"send","event":"Go","args":[{"p":["x"]}]}]}}]}`)
	f.Add(`{"s":["<script>","</script>"],"d":[{"t":"v","p":["a"],"esc":"text"}]}`)
	f.Add(`{"s":["",""],"d":[{"t":"if","c":{"op":"eq","l":{"lit":1},"r":{"p":["a"]}},"then":{"s":["<!--x-->"],"d":[]},"else":null}]}`)
	f.Add(`{"s":["<main>","</main>"],"d":[{"t":"call","component":"components.Card","args":{"title":{"p":["a"]}},"children":{"s":["<i>","</i>"],"d":[{"t":"children"}]}}]}`)
	f.Fuzz(func(t *testing.T, ir string) {
		tr, err := host.DecodeTree([]byte(ir))
		if err != nil {
			return
		}
		out, err := host.Render(tr, map[string]any{"a": 1, "xs": []any{map[string]any{"id": 1}}}, "c1")
		if err == nil {
			checkAligned(t, out)
		}
	})
}
