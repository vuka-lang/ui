package host_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
)

// Counter is a Go page's island of the props a host page's Counter is
// given below: what ui.MountIsland renders for it is what the engine
// renders for the host's.
type Counter struct {
	Count float64 `json:"count"`
	Label string  `json:"label"`
	Tags  []any   `json:"tags"`
}

func init() { ui.RegisterIsland[Counter]() }

// islandsManifest is a manifest of one component, Page, rendering ir over
// state fields count, label, note, items and tags, its islands built into
// .vuka/islands.
func islandsManifest(ir string) string {
	return `{"v":0,"name":"app","routes":[{"path":"/","component":"Page"}],
	"components":[{"name":"Page","ir":` + ir + `,"state":{"count":{"kind":"int"},"label":{"kind":"string"},"note":{"kind":"string"},"items":{"kind":"any"},"tags":{"kind":"any"}},"events":["Pick","Save"]}],
	"islands":{"dir":".vuka/islands"}}`
}

// The engine renders an island's host element as ui.MountIsland renders a
// Go page's island of the same props and options, attribute for attribute:
// its placement, name, strategy and its argument, props as JSON, once, the
// fallback and the component's content.
func TestIslandMarkupMatchesGo(t *testing.T) {
	cases := []struct {
		name string
		node string // the island node, its props count, label and tags
		opts []ui.IslandOpt
	}{
		{"load", `{"t":"island","name":"Counter","client":"load","props":{"count":{"p":["count"]},"label":{"p":["label"]},"tags":{"p":["tags"]}}}`,
			[]ui.IslandOpt{ui.Load()}},
		{"visible", `{"t":"island","name":"Counter","client":"visible","props":{"count":{"p":["count"]},"label":{"lit":"Clicks <&> \"q\""},"tags":{"lit":null}}}`,
			[]ui.IslandOpt{ui.Visible()}},
		{"rootmargin once", `{"t":"island","name":"Counter","client":"visible","arg":"200px","once":true,"props":{"count":{"p":["count"]},"label":{"p":["label"]},"tags":{"p":["tags"]}}}`,
			[]ui.IslandOpt{ui.Visible("200px"), ui.Once()}},
		{"media fallback content", `{"t":"island","name":"Counter","client":"media","arg":"(max-width: 600px)","props":{"count":{"p":["count"]},"label":{"p":["label"]},"tags":{"p":["tags"]}},
			"fallback":{"s":["<p>","…</p>"],"d":[{"t":"v","p":["label"],"esc":"text"}]},"children":{"s":["<small>","</small>"],"d":[{"t":"v","p":["note"],"esc":"text"}]}}`,
			[]ui.IslandOpt{ui.Media("(max-width: 600px)"), ui.Fallback(ui.El("p", nil, ui.Text("Loading <b>…"))), ui.Slot(ui.El("small", nil, ui.Text("a & b")))}},
		{"only", `{"t":"island","name":"Counter","client":"only","props":{"count":{"p":["count"]},"label":{"p":["label"]},"tags":{"p":["tags"]}}}`,
			[]ui.IslandOpt{ui.ClientOnly()}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, err := host.DecodeManifest([]byte(islandsManifest(`{"s":["",""],"d":[` + c.node + `]}`)))
			if err != nil {
				t.Fatal(err)
			}
			tr, err := host.Render(m.Components[0].IR, state(t, `{"count":3,"label":"Loading <b>","note":"a & b","tags":["x","<y>"]}`), "c1")
			if err != nil {
				t.Fatal(err)
			}
			checkAligned(t, tr)
			got := html(tr)
			label := "Loading <b>"
			if c.name == "visible" {
				label = `Clicks <&> "q"`
			}
			var tags []any
			if c.name != "visible" {
				tags = []any{"x", "<y>"}
			}
			goHTML, err := ui.String(context.Background(), ui.MountIsland("host:Page#i0", Counter{Count: 3, Label: label, Tags: tags}, c.opts...))
			if err != nil {
				t.Fatal(err)
			}
			if got != goHTML {
				t.Fatalf("the engine renders\n%s\nui.MountIsland renders\n%s", got, goHTML)
			}
		})
	}
}

// A function prop is the live component's event: the props carry its
// marker, the host element its handler, as a Go page's island's function
// prop (ui.Callback) does, the handler named data-vk-on-<prop>; outside a
// session the handler renders nothing.
func TestIslandEvents(t *testing.T) {
	ir := `{"s":["<main>","</main>"],"d":[{"t":"island","name":"Week","client":"load","props":{"days":{"p":["items"]}},"events":{"onPick":"Pick","onSave2":"Save"}}]}`
	m, err := host.DecodeManifest([]byte(islandsManifest(ir)))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := host.Render(m.Components[0].IR, state(t, `{"items":["mon","tue"]}`), "c1")
	if err != nil {
		t.Fatal(err)
	}
	want := `<main><vk-island data-vk-s="host:Page#i0" data-vk-island="Week" data-vk-client="load" data-vk-props="{&#34;days&#34;:[&#34;mon&#34;,&#34;tue&#34;],&#34;onPick&#34;:{&#34;$vk&#34;:&#34;fn&#34;,&#34;e&#34;:&#34;onpick&#34;},&#34;onSave2&#34;:{&#34;$vk&#34;:&#34;fn&#34;,&#34;e&#34;:&#34;onsave2&#34;}}"` +
		` data-vk-on-onpick="c1:Pick" data-vk-on-onsave2="c1:Save"></vk-island></main>`
	if got := html(tr); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	tr, _ = host.Render(m.Components[0].IR, state(t, `{"items":[]}`), "")
	if got := html(tr); strings.Contains(got, "data-vk-on-") {
		t.Fatalf("outside a session: %s", got)
	}
}

// Each island is placed by its owner and its place among the owner's
// islands — the same on every render, a loop's items sharing their
// place's as a Go template's do — and its statics, the host element's,
// are the same on every render: a re-render changes its props alone.
func TestIslandPlacementAndStatics(t *testing.T) {
	ir := `{"s":["<main>","","</main>"],"d":[
		{"t":"island","name":"Counter","client":"load","props":{"count":{"p":["count"]}}},
		{"t":"for","over":["items"],"as":"it","key":["id"],"tree":{"s":["<li>","</li>"],"d":[
			{"t":"island","name":"Chart","client":"idle","props":{"n":{"p":["it","n"]}},"fallback":{"s":["<i>…</i>"],"d":[]}}]}}]}`
	m, err := host.DecodeManifest([]byte(islandsManifest(ir)))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.PlacedIslands(); strings.Join(got, ",") != "Chart,Counter" {
		t.Errorf("placed %v", got)
	}
	render := func(st string) *ui.Tree {
		tr, err := host.Render(m.Components[0].IR, state(t, st), "c1")
		if err != nil {
			t.Fatal(err)
		}
		checkAligned(t, tr)
		return tr
	}
	a := render(`{"count":1,"items":[{"id":1,"n":10},{"id":2,"n":20}]}`)
	b := render(`{"count":2,"items":[{"id":1,"n":10},{"id":2,"n":21}]}`)
	want := `<main><vk-island data-vk-s="host:Page#i0" data-vk-island="Counter" data-vk-client="load" data-vk-props="{&#34;count&#34;:1}"></vk-island>` +
		`<li data-vk-key="1"><vk-island data-vk-s="host:Page#i1" data-vk-island="Chart" data-vk-client="idle" data-vk-props="{&#34;n&#34;:10}"><i>…</i></vk-island></li>` +
		`<li data-vk-key="2"><vk-island data-vk-s="host:Page#i1" data-vk-island="Chart" data-vk-client="idle" data-vk-props="{&#34;n&#34;:20}"><i>…</i></vk-island></li></main>`
	if got := html(a); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	ia, ib := a.Dyn[0].(*ui.Tree), b.Dyn[0].(*ui.Tree)
	if ia.Key != ib.Key || &ia.Statics[0] != &ib.Statics[0] || len(ia.Dyn) != 1 {
		t.Fatalf("an island's statics are its node's, rendered once: %+v %+v", ia, ib)
	}
	if ia.Dyn[0] == ib.Dyn[0] || ib.Dyn[0] != `{&#34;count&#34;:2}` {
		t.Fatalf("the re-render's props: %v → %v", ia.Dyn[0], ib.Dyn[0])
	}
	ca := a.Dyn[1].(*ui.TreeList).Items[0].Dyn[1].(*ui.Tree)
	cb := b.Dyn[1].(*ui.TreeList).Items[0].Dyn[1].(*ui.Tree)
	if ca.Key != cb.Key || ca.Key == ia.Key || ca.Dyn[1] == nil {
		t.Fatalf("the chart's tree: %+v", ca)
	}
}

// An island's node is checked when it is decoded: its strategy and
// argument, props, events, where it renders, and the manifest declaring
// the islands it places.
func TestIslandDecodeErrors(t *testing.T) {
	text := func(n string) string { return islandsManifest(`{"s":["<p>","</p>"],"d":[` + n + `]}`) }
	cases := []struct{ name, manifest, want string }{
		{"strategy", text(`{"t":"island","name":"C","client":"soon","props":{}}`), `client: "soon", not load, idle, visible, media, only`},
		{"media without query", text(`{"t":"island","name":"C","client":"media","props":{}}`), `the media strategy takes its query`},
		{"arg of load", text(`{"t":"island","name":"C","client":"load","arg":"x","props":{}}`), `the load strategy takes none`},
		{"no props", text(`{"t":"island","name":"C","client":"load"}`), `missing "props"`},
		{"bad name", text(`{"t":"island","name":"a-b","client":"load","props":{}}`), `"a-b" isn't an island's name`},
		{"unknown member", text(`{"t":"island","name":"C","client":"load","props":{},"ssr":true}`), `unknown field "ssr"`},
		{"undeclared path", text(`{"t":"island","name":"C","client":"load","props":{"x":{"p":["nope"]}}}`), `the component's state declares no field "nope"`},
		{"undeclared event", text(`{"t":"island","name":"C","client":"load","props":{},"events":{"onGo":"Go"}}`), `event "Go" isn't one the component declares`},
		{"event and prop", text(`{"t":"island","name":"C","client":"load","props":{"onGo":{"lit":1}},"events":{"onGo":"Save"}}`), `onGo is a prop too`},
		{"in an attribute", islandsManifest(`{"s":["<p title=\"","\"></p>"],"d":[{"t":"island","name":"C","client":"load","props":{}}]}`), `an island renders in text`},
		{"unbalanced fallback", text(`{"t":"island","name":"C","client":"load","props":{},"fallback":{"s":["<div>"],"d":[]}}`), `fallback: it ends inside`},
		{"no islands", strings.Replace(text(`{"t":"island","name":"C","client":"load","props":{}}`), `,
	"islands":{"dir":".vuka/islands"}`, "", 1), `the trees place islands (C), and the manifest declares none`},
		{"empty dir", strings.Replace(text(`{"t":"v","p":["note"],"esc":"text"}`), `".vuka/islands"`, `""`, 1), `islands.dir: an empty path`},
		{"islands member", strings.Replace(text(`{"t":"v","p":["note"],"esc":"text"}`), `"dir"`, `"path"`, 1), `unknown field "path"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := host.DecodeManifest([]byte(c.manifest))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v\nwant …%s…", err, c.want)
			}
		})
	}
}

// An island in a template: its props read the template's params, its
// events are the page's, through the template; a layout places none.
func TestIslandInTemplateAndLayout(t *testing.T) {
	tpl := `[{"name":"components.Panel","params":[{"name":"n","kind":"any"}],"children":false,
		"ir":{"s":["<section>","</section>"],"d":[{"t":"island","name":"Counter","client":"load","props":{"count":{"p":["n"]}},"events":{"onPick":"Pick"}}]}}]`
	page := `{"s":["<main>","</main>"],"d":[{"t":"call","component":"components.Panel","args":{"n":{"p":["count"]}},"children":null}]}`
	m := strings.Replace(islandsManifest(page), `"islands":`, `"templates":`+tpl+`,"islands":`, 1)
	mf, err := host.DecodeManifest([]byte(m))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := host.Render(mf.Components[0].IR, state(t, `{"count":7}`), "c1")
	if err != nil {
		t.Fatal(err)
	}
	want := `<main><section><vk-island data-vk-s="host:components.Panel#i0" data-vk-island="Counter" data-vk-client="load" data-vk-props="{&#34;count&#34;:7,&#34;onPick&#34;:{&#34;$vk&#34;:&#34;fn&#34;,&#34;e&#34;:&#34;onpick&#34;}}" data-vk-on-onpick="c1:Pick"></vk-island></section></main>`
	if got := html(tr); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	bad := strings.Replace(m, `"events":["Pick","Save"]`, `"events":["Save"]`, 1)
	if _, err := host.DecodeManifest([]byte(bad)); err == nil || !strings.Contains(err.Error(), `components.Panel sends event "Pick"`) {
		t.Errorf("a template's island's event the page doesn't take: %v", err)
	}
	layout := strings.Replace(islandsManifest(`{"s":["<p>","</p>"],"d":[{"t":"v","p":["note"],"esc":"text"}]}`), `"islands":`,
		`"layouts":[{"name":"site","ir":{"s":["<body>","","</body>"],"d":[{"t":"island","name":"C","client":"load","props":{}},{"t":"slot"}]}}],"islands":`, 1)
	layout = strings.Replace(layout, `"component":"Page"}`, `"component":"Page","layouts":["site"]}`, 1)
	if _, err := host.DecodeManifest([]byte(layout)); err == nil || !strings.Contains(err.Error(), "a layout places no islands") {
		t.Errorf("an island in a layout: %v", err)
	}
}

// The node is written back as the IR writes it.
func TestIslandMarshal(t *testing.T) {
	ir := `{"s":["",""],"d":[{"t":"island","name":"Counter","client":"visible","arg":"9px","props":{"count":{"p":["count"]},"label":{"lit":"x"}},"events":{"onPick":"Pick"},"once":true,"fallback":null,"children":{"s":["<b></b>"],"d":[]}}]}`
	m, err := host.DecodeManifest([]byte(islandsManifest(ir)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(m.Components[0].IR)
	if err != nil {
		t.Fatal(err)
	}
	var a, z any
	json.Unmarshal([]byte(ir), &a)
	json.Unmarshal(b, &z)
	ja, _ := json.Marshal(a)
	jz, _ := json.Marshal(z)
	if string(ja) != string(jz) {
		t.Fatalf("got  %s\nwant %s", jz, ja)
	}
	if m.Islands == nil || m.Islands.Dir != ".vuka/islands" {
		t.Fatalf("islands: %+v", m.Islands)
	}
}
