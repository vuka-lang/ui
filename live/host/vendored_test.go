package host_test

import (
	"context"
	"encoding/json"
	stdhtml "html"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/host/hosttest/vendoredpage"
	"github.com/vuka-lang/ui/v2/live/host/hosttest/vendoredpage/design"
	"github.com/vuka-lang/ui/v2/live/livetest"
	"github.com/vuka-lang/vuka/v2/transpile"
	"github.com/vuka-lang/vuka/v2/transpile/hostir"
)

// mergeIR renders a class list, class={…}, of the values given as state:
// the IR a template's class list compiles to, rendered by the engine.
func mergeIR(t *testing.T, values []string) string {
	t.Helper()
	var parts []string
	st := map[string]any{}
	decl := map[string]any{}
	for i, v := range values {
		name := "c" + string(rune('a'+i))
		parts = append(parts, `{"p":["`+name+`"]}`)
		st[name] = v
		decl[name] = map[string]any{"kind": "string"}
	}
	tree := `{"s":["<p class=\"","\"></p>"],"d":[{"t":"cat","merge":"tailwind","parts":[` + strings.Join(parts, ",") + `]}]}`
	sd, _ := json.Marshal(decl)
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + tree + `,"state":` + string(sd) + `,"events":[]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := host.Render(m.Components[0].IR, st, "")
	if err != nil {
		t.Fatal(err)
	}
	return stdhtml.UnescapeString(strings.TrimSuffix(strings.TrimPrefix(html(got), `<p class="`), `"></p>`))
}

// A class list's merge on a host page is Go's: the engine runs
// ui.MergeClasses, the merge the kit and a Go component's class={a, "b"}
// run, and for the classes the registry's cn knows (the vendored Go
// components' merge) all three agree byte for byte — later conflicting
// utilities winning, sides refining wholes, variants kept apart.
func TestClassListMerge(t *testing.T) {
	for _, in := range [][]string{
		{"px-4 py-2 bg-primary", "px-2 bg-red-600"},
		{"p-4", "px-2"},
		{"px-2 pt-1", "p-4"},
		{"hover:bg-accent bg-primary", "bg-muted"},
		{"bg-gray-50", "hover:bg-red-50"},
		{"dark:hover:bg-gray-800", "hover:dark:bg-black"},
		{"!px-4", "px-2"},
		{"text-sm text-gray-700", "text-red-800"},
		{"text-sm", "text-left", "text-lg"},
		{"rounded-md", "rounded-t-none", "rounded-full"},
		{"font-medium font-mono", "font-semibold"},
		{"flex inline-flex", "hidden"},
		{"w-4 h-4", "size-9"},
		{"gap-2", "gap-x-1", "gap-4"},
		{"vk-alert card", "px-2"},
		{"h-9 px-4 py-2 has-[>svg]:px-3", "has-[>svg]:px-2 px-0"},
		{"inline-flex gap-2 rounded-md", "", "rounded-full"},
		{"-mt-2", "mt-4"},
		{"text-sm", "text-xs/6"},
		{"w-4", "w-[calc(100%-2rem)]"},
	} {
		host, kit, vend := mergeIR(t, in), ui.MergeClasses(in...), design.CN(in...)
		if host != kit || host != vend {
			t.Errorf("%q:\nhost %q\nkit  %q\ncn   %q", in, host, kit, vend)
		}
	}
	// Where the registry's small cn knows less than ui.MergeClasses, a
	// host page merges as the kit does: its class lists run
	// ui.MergeClasses. These are the inputs on which a Go app's cn (its
	// own, editable copy) and a host page differ.
	for _, in := range [][]string{
		{"text-sm leading-none", "text-xs"}, // a font size sets the line height
		{"shadow-sm", "shadow-lg"},
		{"border-2", "border-4"},
		{"vk-alert card", "px-2", "card"}, // an exact repeat: cn keeps the last
	} {
		host, kit, vend := mergeIR(t, in), ui.MergeClasses(in...), design.CN(in...)
		if host != kit {
			t.Errorf("%q: host %q, kit %q", in, host, kit)
		}
		if host == vend {
			t.Errorf("%q: cn agrees now (%q): move the case to the table above", in, vend)
		}
	}
}

// A class list's values: null and false add nothing, so a value may be
// chosen by a condition; a value with a condition (if) or both merge and
// classes is refused.
func TestClassListValues(t *testing.T) {
	tree := `{"s":["<p class=\"","\"></p>"],"d":[{"t":"cat","merge":"tailwind","parts":[{"lit":"px-4 bg-primary"},{"op":"&&","args":[{"op":"==","args":[{"p":["v"]},{"lit":"outline"}]},{"lit":"border bg-background"}]},{"p":["extra"]}]}]}`
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + tree + `,"state":{"v":{"kind":"string"},"extra":{"kind":"string"}},"events":[]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for st, want := range map[string]string{
		`{"v":"outline","extra":"px-2"}`: `<p class="border bg-background px-2"></p>`,
		`{"v":"","extra":null}`:          `<p class="px-4 bg-primary"></p>`,
		`{"v":null,"extra":"a\"b"}`:      `<p class="px-4 bg-primary a&#34;b"></p>`,
	} {
		got, err := host.Render(m.Components[0].IR, state(t, st), "")
		if err != nil {
			t.Fatal(err)
		}
		if html(got) != want {
			t.Errorf("%s: %s, want %s", st, html(got), want)
		}
	}
	for ir, msg := range map[string]string{
		`{"t":"cat","merge":"tw","parts":[]}`:                                    `not "tailwind"`,
		`{"t":"cat","merge":"tailwind","classes":true,"parts":[]}`:               "not both",
		`{"t":"cat","merge":"tailwind","parts":[{"lit":"a","if":{"lit":true}}]}`: "has no condition",
	} {
		_, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":{"s":["<p class=\"","\"></p>"],"d":[` + ir + `]},"state":{},"events":[]}]}`))
		if err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: %v, want …%s…", ir, err, msg)
		}
	}
}

// The vendored components' parity proof: the registry's components as a
// Go app gets them (vendoredpage/design, its Go page) and as vuka ui add
// writes them into a host project (testdata/vendored/components/ui,
// template components whose class lists the engine merges), on the same
// page, render byte-identical HTML: button variants and sizes, a variant
// from the state, extra classes winning over a component's own, a card
// with its header and content, a label and inputs, a badge, an alert.
func TestVendoredParity(t *testing.T) {
	s := live.NewSession(context.Background(), func(context.Context) ui.Node {
		return &ui.ComponentNode{Site: "vendored", Props: vendoredpage.New(), Routed: true}
	})
	t.Cleanup(s.Close)
	goc, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Vendored": {
		Mount: func(map[string]any, string) (map[string]any, []string, error) { return vendoredpage.State(), nil, nil },
	}})
	app, err := host.NewApp(vendoredManifest(t), f)
	if err != nil {
		t.Fatal(err)
	}
	hs, err := app.NewSession(context.Background(), "/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hs.Close)
	hc, err := livetest.Join(hs, 2)
	if err != nil {
		t.Fatal(err)
	}
	sameHTML(t, "mount", goc, hc)
	// vendored.html is the Go page's HTML: what a host in any language
	// (the Python SDK's e2e, over the real engine) holds its page to
	if *update {
		if err := os.WriteFile("hosttest/vendoredpage/vendored.html", []byte(goc.HTML()), 0o644); err != nil {
			t.Fatal(err)
		}
	} else if string(vendoredpage.HTML()) != goc.HTML() {
		t.Fatalf("vendoredpage/vendored.html isn't the Go page's HTML (go test -run TestVendoredParity -update):\n%s", goc.HTML())
	}
	for _, want := range []string{
		`type="button" class="inline-flex`, // the type's default
		`border bg-background shadow-xs hover:bg-accent hover:text-accent-foreground h-8 gap-1.5 rounded-md has-[&gt;svg]:px-2.5 w-full px-2"`, // px-3 gone
		`type="submit"`, ` disabled`, `id="more"`,
		`hover:bg-red-700"`, `Go &lt;on&gt;`,
		`<label for="email"`, `aria-invalid="true"`, `value="Go &lt;on&gt;"`,
		`max-w-sm p-4"`, `role="alert"`,
	} {
		if !strings.Contains(hc.HTML(), want) {
			t.Errorf("the host page lacks %s:\n%s", want, hc.HTML())
		}
	}
	for _, not := range []string{"px-3 has", "bg-primary text-primary-foreground shadow-xs hover:bg-primary/90 h-9 px-4 py-2 has-[&gt;svg]:px-3 bg-red-600"} {
		if strings.Contains(hc.HTML(), not) {
			t.Errorf("the host page has %s", not)
		}
	}
}

// vendoredManifest is the fixture as a host app: the page's IR and the
// template components', compiled by the vuka compiler.
func vendoredManifest(t *testing.T) *host.Manifest {
	t.Helper()
	var comps []transpile.HostTemplate
	files, _ := filepath.Glob("testdata/vendored/components/ui/*.vuka.html")
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		comps = append(comps, transpile.HostTemplate{Name: "components/ui/" + filepath.Base(f), Src: src})
	}
	b, err := transpile.EmitHost([]transpile.HostTemplate{{Name: "pages/index.vuka.html", Src: []byte(vendoredpage.Markup())}}, comps)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := hostir.Marshal(b.Pages["pages/index.vuka.html"], "")
	if err != nil {
		t.Fatal(err)
	}
	decls, err := hostir.MarshalComponents(b.Components, "")
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{
		"v":      0,
		"name":   "vendored",
		"routes": []any{map[string]any{"path": "/", "component": "Vendored"}},
		"components": []any{map[string]any{
			"name": "Vendored", "ir": json.RawMessage(tree),
			"state":  map[string]any{"tone": map[string]any{"kind": "string"}, "label": map[string]any{"kind": "string"}},
			"events": []string{},
		}},
		"templates": json.RawMessage(decls),
	}
	mb, _ := json.Marshal(m)
	man, err := host.DecodeManifest(mb)
	if err != nil {
		t.Fatal(err)
	}
	return man
}
