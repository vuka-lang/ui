package host_test

import (
	"context"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

const okIR = `{"s":["<button","></button>"],"d":[{"t":"send","event":"Add","args":[{"p":["n"]}]}]}`

func comp(fields string) string {
	return `{"v":0,"name":"app","routes":[{"path":"/","component":"C"}],"components":[{"name":"C","ir":` + okIR + `,` + fields + `}]}`
}

func TestDecodeManifest(t *testing.T) {
	m := hosttest.App()
	if m.Name != "app" || len(m.Routes) != 3 || len(m.Components) != 3 {
		t.Fatalf("%+v", m)
	}
	c := m.Components[0]
	if c.Name != "Counter" || *c.Key.Const != "" || m.Components[2].State["category"].URL != "category" || c.State["count"].Kind != host.KindInt {
		t.Fatalf("%+v", c)
	}
	if f := m.Components[1]; strings.Join(f.Key.Path, ".") != "room" {
		t.Fatalf("%+v", f.Key)
	}
	if m.Components[2].Key != nil {
		t.Fatal("a component without a key has one")
	}
}

// "css" is a path, kept as given; without it, none.
func TestDecodeManifestCSS(t *testing.T) {
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[],"css":"build/app.css"}`))
	if err != nil || m.CSS != "build/app.css" {
		t.Fatalf("%+v, %v", m, err)
	}
	if m := hosttest.App(); m.CSS != "" {
		t.Fatalf("no css: %q", m.CSS)
	}
}

// A malformed manifest is an error naming what is wrong.
func TestDecodeManifestErrors(t *testing.T) {
	for _, tc := range []struct{ m, want string }{
		{`{"name":"app","routes":[],"components":[]}`, `missing "v"`},
		{`{"v":1,"name":"app","routes":[],"components":[]}`, `version 1: this engine speaks v0`},
		{`{"v":0,"routes":[],"components":[]}`, `missing "name"`},
		{`{"v":0,"name":"app","routes":[],"components":[],"extra":1}`, `unknown field "extra"`},
		{`{"v":0,"name":"app","routes":[],"components":[],"css":""}`, `"css": an empty path`},
		{`{"v":0,"name":"app","routes":[],"components":[],"css":1}`, `cannot unmarshal number`},
		{`{"v":0,"name":"app","routes":[{"path":"/","component":"C","x":1}],"components":[]}`, `unknown field "x"`},
		{`{"v":0,"name":"app","routes":[{"path":"/","component":"Nope"}],"components":[]}`, `routes[0]: / renders component "Nope", which the manifest doesn't declare`},
		{`{"v":0,"name":"app","routes":[{"path":"x","component":"C"}],"components":[]}`, `routes[0]: path "x" doesn't start with /`},
		{`{"v":0,"name":"app","routes":[{"path":"/{a}/{a}","component":"C"}],"components":[]}`, `parameter {a} twice`},
		{`{"v":0,"name":"app","routes":[],"components":[{"name":"C","state":{},"events":[]}]}`, `components[0] (C): missing "ir"`},
		{`{"v":0,"name":"app","routes":[],"components":[{"ir":` + okIR + `}]}`, `components[0]: missing "name"`},
		{comp(`"state":{"n":{"kind":"int"}},"events":["Add"],"bogus":1`), `components[0]: json: unknown field "bogus"`},
		{comp(`"state":{"n":{"kind":"number"}},"events":["Add"]`), `components[0] (C).state.n: kind "number"`},
		{comp(`"state":{"n":{"kind":"int","url":"x","dflt":1}},"events":["Add"]`), `unknown field "dflt"`},
		{comp(`"state":{"n":{"kind":"int"}},"events":[]`), `components[0] (C).ir.d[0] (send): event "Add" isn't one the component declares`},
		{comp(`"state":{},"events":["Add"]`), `components[0] (C).ir.d[0] (send).args[0]: path n: the component's state declares no field "n"`},
		{comp(`"state":{"n":{"kind":"int"}},"events":["Add","Add"]`), `events: Add twice`},
		{comp(`"state":{"n":{"kind":"int"}},"events":["Add","x-y"]`), `"x-y" isn't an event's name`},
		{comp(`"state":{"n":{"kind":"int","url":"p"},"m":{"kind":"int","url":"p"}},"events":["Add"]`), `URL parameter "p" binds`},
		{comp(`"state":{"n":{"kind":"int"}},"events":["Add"],"key":{"const":"","path":["n"]}`), `components[0] (C).key: a key is {"const":…} or {"path":[…]}, one of them`},
		{comp(`"state":{"n":{"kind":"int"}},"events":["Add"],"key":{"path":["room"]}`), `key.path: the state declares no field "room"`},
		{comp(`"state":{"n":{"kind":"int"}},"events":["Add"],"key":{"const":1}`), `key.const: want a string`},
		{`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + okIR + `,"state":{"n":{"kind":"int"}},"events":["Add"]},{"name":"C","ir":` + okIR + `,"state":{"n":{"kind":"int"}},"events":["Add"]}]}`, `a second component named C`},
		{`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":{"s":["<p>","</p>"],"d":[{"t":"loop"}]},"state":{},"events":[]}]}`, `components[0] (C).ir.d[0]: unknown node type "loop"`},
	} {
		_, err := host.DecodeManifest([]byte(tc.m))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\n  got  %v\n  want …%s…", tc.m, err, tc.want)
		}
	}
}

// What a host returns is checked against the manifest: an object of
// declared fields, each null or of its kind.
func TestHostStateChecked(t *testing.T) {
	m, err := host.DecodeManifest([]byte(comp(`"state":{"n":{"kind":"int"},"s":{"kind":"string"},"f":{"kind":"float"},"b":{"kind":"bool"},"a":{"kind":"any"}},"events":["Add"]`)))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		st   map[string]any
		want string
	}{
		{map[string]any{"n": 1, "s": "x", "f": 1.5, "b": true, "a": []any{1}}, ""},
		{map[string]any{"n": nil, "s": nil}, ""},
		{map[string]any{"n": 1.5}, "field n is a number, not an int"},
		{map[string]any{"s": 1}, "field s is a number, not a string"},
		{map[string]any{"b": "true"}, "field b is a string, not a bool"},
		{map[string]any{"zzz": 1}, `has "zzz", a field its manifest doesn't declare`},
		{nil, "the host returned no state"},
	} {
		f := hosttest.NewFake(map[string]hosttest.Behavior{"C": {
			Mount: func(map[string]any, string) (map[string]any, []string, error) { return tc.st, nil, nil },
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
			t.Errorf("%v: %v, want %q", tc.st, err, tc.want)
		}
		s.Close()
	}
}

func TestMatch(t *testing.T) {
	app, err := host.NewApp(hosttest.App(), hosttest.NewFake(nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path, comp, id string
	}{
		{"/", "Counter", ""}, {"/feed/r", "Feed", ""}, {"/items/42", "Item", "42"}, {"/items/a%2Fb", "Item", "a/b"},
		{"/items/", "", ""}, {"/items", "", ""}, {"/nope", "", ""}, {"/feed", "", ""}, {"/feed/r/x", "", ""},
	} {
		c, params, ok := app.Match(tc.path)
		if tc.comp == "" {
			if ok {
				t.Errorf("%s: matched %s", tc.path, c.Name)
			}
			continue
		}
		if !ok || c.Name != tc.comp || params["id"] != tc.id {
			t.Errorf("%s: %v %v %v", tc.path, c, params, ok)
		}
	}
	if _, err := app.NewSession(context.Background(), "/nope"); err == nil {
		t.Fatal("a session of no route")
	}
}

// "assets" is a directory's path, kept as given; without it, none; empty
// or not a string, an error.
func TestDecodeManifestAssets(t *testing.T) {
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[],"css":"build/app.css","assets":"public"}`))
	if err != nil || m.Assets != "public" || m.CSS != "build/app.css" {
		t.Fatalf("%+v, %v", m, err)
	}
	if m := hosttest.App(); m.Assets != "" {
		t.Fatalf("no assets: %q", m.Assets)
	}
	for _, tc := range []struct{ v, want string }{
		{`""`, `"assets": an empty path`},
		{`1`, `cannot unmarshal number`},
		{`["public"]`, `cannot unmarshal array`},
		{`{"dir":"public"}`, `cannot unmarshal object`},
	} {
		_, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[],"assets":` + tc.v + `}`))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("assets %s: err %v, want %q", tc.v, err, tc.want)
		}
	}
}
