package host_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// expr is a tree of one expr node, between tags, reading x.
func exprTree(t *testing.T, x string) *host.Tree {
	t.Helper()
	return decode(t, `{"s":["<p>","</p>"],"d":[{"t":"expr","x":`+x+`,"esc":"text"}]}`)
}

// Each operation evaluates with the IR's JSON semantics: truthiness as a
// path condition's, && and || giving the operand that decides, numbers as
// JSON numbers, len counting a string's bytes as Go's len does.
func TestExprOperations(t *testing.T) {
	st := `{"n":3,"f":2.5,"z":0,"s":"héllo","e":"","l":[1,2],"el":[],"o":{"a":1},"eo":{},"t":true,"no":null,"items":[{"q":2}]}`
	for _, tc := range []struct{ x, want string }{
		{`{"op":"!","args":[{"p":["t"]}]}`, "false"},
		{`{"op":"!","args":[{"p":["el"]}]}`, "true"},
		{`{"op":"!","args":[{"p":["eo"]}]}`, "true"},
		{`{"op":"!","args":[{"p":["no"]}]}`, "true"},
		{`{"op":"!","args":[{"p":["missing"]}]}`, "true"},
		{`{"op":"neg","args":[{"p":["n"]}]}`, "-3"},
		{`{"op":"neg","args":[{"p":["z"]}]}`, "0"},
		{`{"op":"len","args":[{"p":["s"]}]}`, "6"},
		{`{"op":"len","args":[{"p":["l"]}]}`, "2"},
		{`{"op":"len","args":[{"p":["o"]}]}`, "1"},
		{`{"op":"len","args":[{"p":["no"]}]}`, "0"},
		{`{"op":"&&","args":[{"p":["t"]},{"p":["s"]}]}`, "héllo"},
		{`{"op":"&&","args":[{"p":["e"]},{"p":["s"]}]}`, ""},
		{`{"op":"||","args":[{"p":["e"]},{"lit":"none"}]}`, "none"},
		{`{"op":"||","args":[{"p":["el"]},{"lit":"empty"}]}`, "empty"},
		{`{"op":"||","args":[{"p":["n"]},{"op":"neg","args":[{"p":["s"]}]}]}`, "3"}, // short-circuits
		{`{"op":"==","args":[{"p":["n"]},{"lit":3.0}]}`, "true"},
		{`{"op":"==","args":[{"p":["l"]},{"lit":[1,2]}]}`, "true"},
		{`{"op":"!=","args":[{"p":["n"]},{"lit":"3"}]}`, "true"},
		{`{"op":"<","args":[{"p":["n"]},{"p":["f"]}]}`, "false"},
		{`{"op":"<=","args":[{"p":["n"]},{"lit":3}]}`, "true"},
		{`{"op":">","args":[{"p":["s"]},{"lit":"h"}]}`, "true"},
		{`{"op":">=","args":[{"lit":"a"},{"lit":"b"}]}`, "false"},
		{`{"op":"+","args":[{"p":["n"]},{"p":["f"]}]}`, "5.5"},
		{`{"op":"+","args":[{"p":["s"]},{"lit":"!"}]}`, "héllo!"},
		{`{"op":"+","args":[{"lit":"n="},{"p":["n"]}]}`, "n=3"},
		{`{"op":"-","args":[{"p":["n"]},{"lit":5}]}`, "-2"},
		{`{"op":"-","args":[{"lit":0.3},{"lit":0.1}]}`, "0.19999999999999998"},
		{`{"op":">","args":[{"op":"len","args":[{"p":["items"]}]},{"lit":0}]}`, "true"},
		{`{"op":"+","args":[{"p":["items","0","q"]},{"lit":1}]}`, "3"},
		{`{"lit":"<b>"}`, "&lt;b&gt;"},
	} {
		tr, err := host.Render(exprTree(t, tc.x), state(t, st), "")
		if err != nil {
			t.Errorf("%s: %v", tc.x, err)
			continue
		}
		if got := html(tr); got != "<p>"+tc.want+"</p>" {
			t.Errorf("%s: %s, want <p>%s</p>", tc.x, got, tc.want)
		}
	}
}

// An operation over values it doesn't take fails the render, naming it.
func TestExprErrors(t *testing.T) {
	st := `{"n":3,"s":"a","l":[1],"no":null,"t":true}`
	for _, tc := range []struct{ x, want string }{
		{`{"op":"<","args":[{"p":["n"]},{"p":["s"]}]}`, "<: orders two numbers or two strings, not a number and a string"},
		{`{"op":">","args":[{"p":["no"]},{"lit":0}]}`, ">: orders two numbers or two strings, not null and a number"},
		{`{"op":"neg","args":[{"p":["s"]}]}`, "-: negates a number, not a string"},
		{`{"op":"len","args":[{"p":["n"]}]}`, "len: counts a string's bytes"},
		{`{"op":"+","args":[{"p":["l"]},{"lit":1}]}`, "+: adds two numbers or joins strings and numbers, not a []interface {} and a number"},
		{`{"op":"+","args":[{"p":["t"]},{"lit":"x"}]}`, "+: adds two numbers or joins strings and numbers, not a boolean and a string"},
		{`{"op":"-","args":[{"p":["s"]},{"lit":1}]}`, "-: subtracts two numbers, not a string and a number"},
		{`{"op":"can","args":[{"p":["n"]}]}`, "can: takes a perm's name, a string, not a number"},
	} {
		_, err := host.Render(exprTree(t, tc.x), state(t, st), "")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\n  got  %v\n  want …%s…", tc.x, err, tc.want)
		}
	}
}

// Expressions stand where values and conditions do: an if's condition, a
// cat's part, a send's argument; attributes and styles render as a Go
// component writes them (parity_test.go holds the byte-for-byte proof).
func TestExprNodes(t *testing.T) {
	for _, tc := range []struct{ name, ir, state, id, want string }{
		{"if", `{"s":["<div>","</div>"],"d":[{"t":"if","c":{"op":"==","args":[{"op":"len","args":[{"p":["items"]}]},{"lit":0}]},"then":{"s":["none"],"d":[]},"else":{"s":["some"],"d":[]}}]}`,
			`{"items":[]}`, "", `<div>none</div>`},
		{"if in a loop", `{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["items"],"as":"it","tree":{"s":["<li>","</li>"],"d":[{"t":"if","c":{"op":">","args":[{"p":["it","q"]},{"p":["min"]}]},"then":{"s":["big"],"d":[]},"else":{"s":["small"],"d":[]}}]}}]}`,
			`{"items":[{"q":1},{"q":5}],"min":2}`, "", `<ul><li>small</li><li>big</li></ul>`},
		{"cat", `{"s":["<a href=\"","\">x</a>"],"d":[{"t":"cat","parts":[{"lit":"/o/"},{"op":"+","args":[{"p":["id"]},{"lit":1}]}]}]}`,
			`{"id":41}`, "", `<a href="/o/42">x</a>`},
		{"expr in attr value", `{"s":["<a title=\"","\">x</a>"],"d":[{"t":"expr","x":{"op":"+","args":[{"lit":"\"<"},{"p":["s"]}]},"esc":"attr"}]}`,
			`{"s":"&"}`, "", `<a title="&#34;&lt;&amp;">x</a>`},
		{"send", `{"s":["<button","></button>"],"d":[{"t":"send","event":"Add","args":[{"op":"+","args":[{"p":["n"]},{"lit":1}]},{"op":"!","args":[{"p":["on"]}]}]}]}`,
			`{"n":1,"on":true}`, "c4", `<button data-vk-js-click="[[&#34;push&#34;,{&#34;h&#34;:&#34;c4:Add&#34;,&#34;args&#34;:[2,false]}]]"></button>`},
		{"attr", `{"s":["<input","","",">"],"d":[{"t":"attr","name":"disabled","x":{"p":["busy"]}},{"t":"attr","name":"value","x":{"p":["n"]}},{"t":"attr","name":"title","x":{"p":["none"]}}]}`,
			`{"busy":true,"n":2}`, "", `<input disabled value="2">`},
		{"attr false", `{"s":["<input",">"],"d":[{"t":"attr","name":"disabled","x":{"p":["busy"]}}]}`,
			`{"busy":false}`, "", `<input>`},
		{"attr omit", `{"s":["<a","",">x</a>"],"d":[{"t":"attr","name":"title","x":{"p":["s"]},"omit":true},{"t":"attr","name":"data-n","x":{"p":["n"]},"omit":true}]}`,
			`{"s":"","n":0}`, "", `<a>x</a>`},
		{"attr url", `{"s":["<a",">x</a>"],"d":[{"t":"attr","name":"href","x":{"p":["u"]}}]}`,
			`{"u":"javascript:alert(1)"}`, "", `<a href="about:invalid#TemplFailedSanitizationURL">x</a>`},
		{"attr list", `{"s":["<a",">x</a>"],"d":[{"t":"attr","name":"data-l","x":{"p":["l"]}}]}`,
			`{"l":[1,"a"]}`, "", `<a data-l="[1,&#34;a&#34;]">x</a>`},
		{"classes", `{"s":["<p class=\"","\"></p>"],"d":[{"t":"cat","parts":[{"lit":"b a on "},{"p":["tone"]},{"lit":" "},{"lit":"on","if":{"p":["off"]}}],"classes":true}]}`,
			`{"tone":"z a","off":false}`, "", `<p class="a b z"></p>`},
		{"style", `{"s":["<p","></p>"],"d":[{"t":"style","style":{"lit":"color: red"},"props":[{"name":"--w","x":{"op":"+","args":[{"p":["w"]},{"lit":"px"}]}}]}]}`,
			`{"w":3}`, "", `<p style="--w:3px;color:red;"></p>`},
		{"style object", `{"s":["<p","></p>"],"d":[{"t":"style","style":{"p":["s"]},"props":[]}]}`,
			`{"s":{"b":"1","a":"2"}}`, "", `<p style="a:2;b:1;"></p>`},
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

// Malformed expressions and attribute nodes are errors naming the node.
func TestExprDecodeErrors(t *testing.T) {
	for _, tc := range []struct{ ir, want string }{
		{`{"s":["<p>","</p>"],"d":[{"t":"expr","x":{"op":"**","args":[{"lit":1},{"lit":2}]},"esc":"text"}]}`, `ir.d[0] (expr).x.op: "**" isn't one of the runtime's operations`},
		{`{"s":["<p>","</p>"],"d":[{"t":"expr","x":{"op":"!","args":[]},"esc":"text"}]}`, `ir.d[0] (expr).x.args: ! takes 1 operands`},
		{`{"s":["<p>","</p>"],"d":[{"t":"expr","x":{"p":["a"],"lit":1},"esc":"text"}]}`, `an expression has one of lit, p, sig, op`},
		{`{"s":["<p>","</p>"],"d":[{"t":"expr","x":{"p":["a"]},"esc":"html"}]}`, `ir.d[0] (expr).esc: "html", not "text" or "attr"`},
		{`{"s":["<p>","</p>"],"d":[{"t":"expr","x":{"sig":["a"]},"esc":"text"}]}`, `ir.d[0] (expr).x.sig: a signal is read by the browser`},
		{`{"s":["<p","></p>"],"d":[{"t":"expr","x":{"p":["a"]},"esc":"text"}]}`, `ir.d[0] (expr): a value renders in text or in a quoted attribute value`},
		{`{"s":["<p>","</p>"],"d":[{"t":"attr","name":"title","x":{"p":["a"]}}]}`, `ir.d[0] (attr): an attribute renders between a start tag's attributes`},
		{`{"s":["<p","></p>"],"d":[{"t":"attr","name":"onclick","x":{"p":["a"]}}]}`, `ir.d[0] (attr).name: onclick takes no value from the state`},
		{`{"s":["<p","></p>"],"d":[{"t":"attr","name":"srcdoc","x":{"p":["a"]}}]}`, `srcdoc takes no value from the state`},
		{`{"s":["<p","></p>"],"d":[{"t":"attr","name":"a b","x":{"p":["a"]}}]}`, `ir.d[0] (attr).name: "a b" isn't an attribute's name`},
		{`{"s":["<p","></p>"],"d":[{"t":"attr","name":"title","x":{"p":["a"]},"omit":1}]}`, `ir.d[0] (attr).omit: want a bool`},
		{`{"s":["<p","></p>"],"d":[{"t":"style","props":[{"name":"a;b","x":{"lit":1}}]}]}`, `ir.d[0] (style).props[0].name: "a;b" isn't a CSS property's name`},
		{`{"s":["<p>","</p>"],"d":[{"t":"style","props":[]}]}`, `ir.d[0] (style): a style renders between a start tag's attributes`},
		{`{"s":["<p class=\"","\"></p>"],"d":[{"t":"cat","parts":[{"lit":"on","if":{"p":["a"]}}]}]}`, `ir.d[0] (cat).parts[0]: a part with a condition (if) is a class list's`},
		{`{"s":["<p class=\"","\"></p>"],"d":[{"t":"cat","parts":[{"args":[]}]}]}`, `ir.d[0] (cat).parts[0]: args without op`},
		{`{"s":["<p>","</p>"],"d":[{"t":"if","c":{"op":"&&","args":[{"p":["a"]}]},"then":{"s":[""],"d":[]}}]}`, `ir.d[0] (if).c.args: && takes 2 operands`},
		{`{"s":["<p>","</p>"],"d":[{"t":"v","p":["a"],"esc":"html"}]}`, ``}, // a tree alone checks no kinds
	} {
		_, err := host.DecodeTree([]byte(tc.ir))
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.ir, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\n  got  %v\n  want …%s…", tc.ir, err, tc.want)
		}
	}
}

// Markup is written as is only from a field of kind html: a v node with esc
// html reads one, and a plain hole reading one between tags writes it as
// markup too, as a Go component writes a ui.RawHTML; anywhere else it is
// text.
func TestHTMLKind(t *testing.T) {
	ok := func(ir, st string) string {
		t.Helper()
		m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + ir + `,"state":` + st + `,"events":[]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		tr, err := host.Render(m.Components[0].IR, state(t, `{"b":"<b>x</b>","s":"<i>"}`), "")
		if err != nil {
			t.Fatal(err)
		}
		return html(tr)
	}
	ir := `{"s":["<div>","</div><p>","</p><p title=\"","\">","</p>"],"d":[{"t":"v","p":["b"],"esc":"html"},{"t":"v","p":["b"],"esc":"text"},{"t":"v","p":["b"],"esc":"attr"},{"t":"v","p":["s"],"esc":"text"}]}`
	if got, want := ok(ir, `{"b":{"kind":"html"},"s":{"kind":"string"}}`), `<div><b>x</b></div><p><b>x</b></p><p title="&lt;b&gt;x&lt;/b&gt;">&lt;i&gt;</p>`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	for _, tc := range []struct{ m, want string }{
		{comp0(`{"s":["<div>","</div>"],"d":[{"t":"v","p":["b"],"esc":"html"}]}`, `{"b":{"kind":"string"}}`), `path b: markup is written as is only from a state field of kind html`},
		{comp0(`{"s":["<div>","</div>"],"d":[{"t":"for","over":["l"],"as":"b","tree":{"s":["<i>","</i>"],"d":[{"t":"v","p":["b"],"esc":"html"}]}}]}`, `{"l":{"kind":"any"},"b":{"kind":"html"}}`), `path b: markup is written as is only`},
		{comp0(`{"s":["<div>","</div>"],"d":[{"t":"v","p":["b","x"],"esc":"html"}]}`, `{"b":{"kind":"html"}}`), `path b.x: markup is written as is only`},
		{comp0(`{"s":["<div title=\"","\"></div>"],"d":[{"t":"v","p":["b"],"esc":"html"}]}`, `{"b":{"kind":"html"}}`), `markup renders between tags`},
		{comp0(`{"s":["<p>x</p>"],"d":[]}`, `{"b":{"kind":"html","url":"b"}}`), `markup (kind html) binds from no URL`},
	} {
		_, err := host.DecodeManifest([]byte(tc.m))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\n  got  %v\n  want …%s…", tc.m, err, tc.want)
		}
	}
}

func comp0(ir, st string) string {
	return `{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + ir + `,"state":` + st + `,"events":[]}]}`
}

// The manifest checks expressions' paths against the state, and a call's
// arguments stay paths, literals and expressions.
func TestExprManifestErrors(t *testing.T) {
	for _, tc := range []struct{ m, want string }{
		{comp0(`{"s":["<p>","</p>"],"d":[{"t":"expr","x":{"op":"!","args":[{"p":["nope"]}]},"esc":"text"}]}`, `{"a":{"kind":"int"}}`), `ir.d[0] (expr).x.args[0].p: path nope: the component's state declares no field "nope"`},
		{comp0(`{"s":["<p","></p>"],"d":[{"t":"attr","name":"title","x":{"p":["nope"]}}]}`, `{}`), `(attr).x.p: path nope`},
		{comp0(`{"s":["<p","></p>"],"d":[{"t":"style","props":[{"name":"--w","x":{"p":["nope"]}}]}]}`, `{}`), `(style).props[0].x.p: path nope`},
		{comp0(`{"s":["<p class=\"","\"></p>"],"d":[{"t":"cat","parts":[{"lit":"on","if":{"p":["nope"]}}],"classes":true}]}`, `{}`), `(cat).parts[0].if.p: path nope`},
		{comp0(`{"s":["<p>","</p>"],"d":[{"t":"if","c":{"op":"!","args":[{"p":["nope"]}]},"then":{"s":[""],"d":[]}}]}`, `{}`), `(if).c.args[0].p: path nope`},
		{`{"v":0,"name":"app","routes":[],"templates":[{"name":"c.T","params":[{"name":"a","kind":"any"}],"children":false,"ir":{"s":["<b>","</b>"],"d":[{"t":"v","p":["a"],"esc":"text"}]}}],"components":[{"name":"C","ir":{"s":["",""],"d":[{"t":"call","component":"c.T","args":{"a":{"p":["a"],"if":{"lit":true}}},"children":null}]},"state":{"a":{"kind":"int"}},"events":[]}]}`, `a call's argument is a path, a literal or an expression`},
	} {
		_, err := host.DecodeManifest([]byte(tc.m))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\n  got  %v\n  want …%s…", tc.m, err, tc.want)
		}
	}
}

// A host's state holds markup as a string, kind html.
func TestHTMLStateChecked(t *testing.T) {
	m, err := host.DecodeManifest([]byte(comp0(`{"s":["<div>","</div>"],"d":[{"t":"v","p":["b"],"esc":"html"}]}`, `{"b":{"kind":"html"}}`)))
	if err != nil {
		t.Fatal(err)
	}
	m.Routes = []host.Route{{Path: "/", Component: "C"}}
	for _, tc := range []struct {
		b    any
		want string
	}{{"<b>x</b>", ""}, {nil, ""}, {1, "field b is a number, not markup"}} {
		f := hosttest.NewFake(map[string]hosttest.Behavior{"C": {
			Mount: func(map[string]any, string) (map[string]any, []string, error) {
				return map[string]any{"b": tc.b}, nil, nil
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
		_, err = s.Render()
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%v: %v, want %q", tc.b, err, tc.want)
		}
		s.Close()
	}
}

// Expressions, attributes and styles marshal back to the IR they were.
func TestExprRoundTrip(t *testing.T) {
	src := `{"s":["<p class=\"","\"","","","><b>","</b>","</p>"],"d":[
		{"t":"cat","parts":[{"lit":"a "},{"lit":"on","if":{"op":"!","args":[{"p":["x"]}]}}],"classes":true},
		{"t":"attr","name":"title","x":{"op":"+","args":[{"p":["n"]},{"lit":1}]},"omit":true},
		{"t":"style","style":{"lit":"color: red"},"props":[{"name":"--w","x":{"p":["w"]}}]},
		{"t":"send","event":"Go","args":[{"op":"len","args":[{"p":["l"]}]}]},
		{"t":"expr","x":{"op":"neg","args":[{"p":["n"]}]},"esc":"text"},
		{"t":"if","c":{"op":"||","args":[{"p":["a"]},{"lit":null}]},"then":{"s":["y"],"d":[]},"else":null}]}`
	tr := decode(t, src)
	out, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	back := decode(t, string(out))
	again, _ := json.Marshal(back)
	if string(out) != string(again) {
		t.Fatalf("round trip:\n%s\n%s", out, again)
	}
	for _, want := range []string{`"classes":true`, `"if":{"op":"!"`, `{"t":"attr","name":"title"`, `"omit":true`, `{"t":"style","style":{"lit":"color: red"}`, `"args":[{"op":"len"`, `{"t":"expr","x":{"op":"neg"`, `"c":{"op":"||"`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("%s: no %s", out, want)
		}
	}
}

// FuzzExpr: a tree of expressions decodes or fails, and one that decodes
// renders or fails against any state, never panicking.
func FuzzExpr(f *testing.F) {
	f.Add(`{"s":["<p","",">","</p>"],"d":[{"t":"attr","name":"title","x":{"op":"+","args":[{"p":["a"]},{"lit":1}]},"omit":true},{"t":"style","style":{"p":["s"]},"props":[{"name":"--w","x":{"op":"neg","args":[{"p":["a"]}]}}]},{"t":"expr","x":{"op":"&&","args":[{"op":"len","args":[{"p":["l"]}]},{"op":"<","args":[{"p":["a"]},{"p":["b"]}]}]},"esc":"text"}]}`, `{"a":1,"b":"x","l":[1],"s":"color: red"}`)
	f.Add(`{"s":["<a","",">","</a>"],"d":[{"t":"attr","name":"href","x":{"url":"x","args":[{"p":["a"]}],"query":{"q":{"p":["l"]}}}},{"t":"attr","name":"title","x":{"url":"y","path":true}},{"t":"expr","x":{"op":"+","args":[{"url":"z"},{"p":["b"]}]},"esc":"text"}]}`, `{"a":1,"b":"x","l":[1,"a"]}`)
	f.Add(`{"s":["<p class=\"","\">","</p>"],"d":[{"t":"cat","parts":[{"p":["a"]},{"lit":" on","if":{"op":"!","args":[{"p":["b"]}]}}],"classes":true},{"t":"if","c":{"op":">=","args":[{"p":["a"]},{"lit":2}]},"then":{"s":["y"],"d":[]},"else":null}]}`, `{"a":"q","b":null}`)
	f.Fuzz(func(t *testing.T, ir, st string) {
		tr, err := host.DecodeTree([]byte(ir))
		if err != nil {
			return
		}
		var m map[string]any
		if json.Unmarshal([]byte(st), &m) != nil {
			return
		}
		host.Render(tr, m, "c1")
	})
}
