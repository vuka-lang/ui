package host_test

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/host/hosttest/kitpage"
	"github.com/vuka-lang/ui/v2/live/livetest"
	"github.com/vuka-lang/vuka/v2/transpile"
	"github.com/vuka-lang/vuka/v2/transpile/hostir"
)

var update = flag.Bool("update", false, "rewrite kitpage/kit.ir.json from the compiler")

// The kit's schema is what the vuka compiler reads (hostir.KitSchema):
// every kit component's props, of known kinds, each field of its Go type.
func TestKitSchema(t *testing.T) {
	s, err := hostir.DecodeKitSchema(host.KitSchema())
	if err != nil {
		t.Fatal(err)
	}
	b := s.Component("ui.Button")
	if b == nil || !b.Children {
		t.Fatalf("ui.Button: %+v", b)
	}
	kinds := map[string]string{}
	for _, p := range b.Props {
		kinds[p.Name] = p.Kind
		if p.Name == "variant" && !slices.Contains(p.Values, "primary") {
			t.Errorf("variant's values: %v", p.Values)
		}
	}
	for name, want := range map[string]string{"variant": "enum", "on": "event", "icon": "node", "disabled": "bool", "href": "string", "attrs": "go"} {
		if kinds[name] != want {
			t.Errorf("ui.Button's %s: kind %q, want %q", name, kinds[name], want)
		}
	}
	dt := s.Component("ui.DataTable")
	for _, p := range dt.Props {
		if p.Name == "columns" && (p.Kind != "slots" || p.Slot != "column" || p.Content != "cell") {
			t.Errorf("ui.DataTable's columns: %+v", p)
		}
	}
	if s.Unavailable["ui.ModalOf"] == "" {
		t.Error("ui.ModalOf isn't listed as unavailable")
	}
}

// The fixture's markup, compiled by the vuka compiler against the kit's
// schema, is kit.ir.json.
func TestKitPageIR(t *testing.T) {
	k, err := hostir.DecodeKitSchema(host.KitSchema())
	if err != nil {
		t.Fatal(err)
	}
	transpile.HostKit = k
	defer func() { transpile.HostKit = nil }()
	tr, err := transpile.EmitIR("kit.vuka.html", []byte(kitpage.Markup()))
	if err != nil {
		t.Fatal(err)
	}
	got, err := hostir.Marshal(tr, "  ")
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile("hosttest/kitpage/kit.ir.json", got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if string(got) != string(kitpage.IR()) {
		t.Fatalf("kitpage/kit.ir.json isn't what the compiler emits (go test -run TestKitPageIR -update):\n%s", got)
	}
}

// kitManifest is the fixture as a host app: its IR, its state, its events.
func kitManifest(t *testing.T) *host.Manifest {
	t.Helper()
	m := map[string]any{
		"v":      0,
		"name":   "kit",
		"routes": []any{map[string]any{"path": "/", "component": "Kit"}},
		"components": []any{map[string]any{
			"name": "Kit", "ir": json.RawMessage(kitpage.IR()),
			"state": map[string]any{
				"status": map[string]any{"kind": "string"}, "title": map[string]any{"kind": "string"},
				"count": map[string]any{"kind": "int"}, "note": map[string]any{"kind": "string"},
				"email": map[string]any{"kind": "string"}, "ageError": map[string]any{"kind": "string"},
				"editing": map[string]any{"kind": "bool"}, "page": map[string]any{"kind": "any"},
			},
			"events": kitpage.EventNames(),
		}},
	}
	b, _ := json.Marshal(m)
	man, err := host.DecodeManifest(b)
	if err != nil {
		t.Fatal(err)
	}
	return man
}

// kitFake is an in-memory host running the fixture's events.
func kitFake() *hosttest.Fake {
	events := map[string]func(map[string]any, []any) (map[string]any, error){}
	for name, fn := range kitpage.Events {
		events[name] = func(st map[string]any, args []any) (map[string]any, error) { return fn(st, args), nil }
	}
	return hosttest.NewFake(map[string]hosttest.Behavior{"Kit": {
		Mount:  func(map[string]any, string) (map[string]any, []string, error) { return kitpage.State(), nil, nil },
		Events: events,
	}})
}

func goKitClient(t *testing.T) *livetest.Client {
	t.Helper()
	s := live.NewSession(context.Background(), func(context.Context) ui.Node {
		return &ui.ComponentNode{Site: "kit", Props: kitpage.New(), Routed: true}
	})
	t.Cleanup(s.Close)
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func hostKitClient(t *testing.T) (*livetest.Client, *hosttest.Fake) {
	t.Helper()
	f := kitFake()
	app, err := host.NewApp(kitManifest(t), f)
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

func sameHTML(t *testing.T, step string, goc, hc *livetest.Client) {
	t.Helper()
	g, h := goc.HTML(), hc.HTML()
	if g == h {
		return
	}
	i := 0
	for i < len(g) && i < len(h) && g[i] == h[i] {
		i++
	}
	from := max(0, i-120)
	t.Fatalf("%s: the host page's HTML isn't the Go page's, from byte %d:\ngo   …%s\nhost …%s", step, i, g[from:min(len(g), i+200)], h[from:min(len(h), i+200)])
}

// The parity proof: the fixture's markup, compiled once by the vuka
// compiler, renders byte-identical HTML as a Go page (the kit's Go code
// called by generated Go) and as a host page (the engine rendering the IR,
// the kit's Go code called with props the IR gives) — at mount, and after
// the same events: a modal opening by its button's callback and closing by
// its own close button (its onClose), a table moving to its second page by
// its pager (its onPage). The host takes exactly one event call per
// callback.
func TestKitParity(t *testing.T) {
	goc := goKitClient(t)
	hc, f := hostKitClient(t)
	sameHTML(t, "mount", goc, hc)
	// kit.html is the Go page's HTML at mount: what a host in any language
	// (the Python SDK's e2e, over the real engine) holds its page to
	if *update {
		if err := os.WriteFile("hosttest/kitpage/kit.html", []byte(goc.HTML()), 0o644); err != nil {
			t.Fatal(err)
		}
	} else if string(kitpage.HTML()) != goc.HTML() {
		t.Fatalf("kitpage/kit.html isn't the Go page's HTML (go test -run TestKitParity -update):\n%s", goc.HTML())
	}
	for _, want := range []string{`class="vk-btn vk-btn--primary"`, `vk-btn--danger vk-btn--sm`, `vk-badge--soft`, `vk-card__title`, `Three &lt;people&gt; &amp; counting`, `vk-input`, `type="number"`, `vk-modal-root`, `vk-datatable`, `Person 5`, `aria-label="Page 2"`} {
		if !strings.Contains(hc.HTML(), want) {
			t.Errorf("the host page lacks %s", want)
		}
	}
	if strings.Contains(hc.HTML(), "Person 6") {
		t.Error("the first page shows the sixth row")
	}

	click := func(sel string) {
		t.Helper()
		for _, c := range []*livetest.Client{goc, hc} {
			if err := c.Click(sel); err != nil {
				t.Fatalf("click %s: %v", sel, err)
			}
		}
	}
	events := func() []string {
		var out []string
		for _, c := range f.CallsOf("event") {
			out = append(out, c.Event)
		}
		return out
	}

	// a Button's on: the page's open
	click("#edit")
	sameHTML(t, "open", goc, hc)
	if got := events(); !slices.Equal(got, []string{"open"}) {
		t.Fatalf("after the Edit button the host had events %v", got)
	}
	if !hc.Visible(".vk-modal-root") {
		t.Fatal("the modal isn't shown")
	}

	// the Modal's close button: its onClose, the page's cancel
	click(".vk-modal__close")
	sameHTML(t, "close", goc, hc)
	if got := events(); !slices.Equal(got, []string{"open", "cancel"}) {
		t.Fatalf("after the modal's close the host had events %v", got)
	}

	// the DataTable's pager: its onPage, the page's goTo, given 2
	click(`[aria-label="Page 2"]`)
	sameHTML(t, "page 2", goc, hc)
	evs := f.CallsOf("event")
	if last := evs[len(evs)-1]; last.Event != "goTo" || len(last.Args) != 1 || last.Args[0] != "2" || len(evs) != 3 {
		t.Fatalf("after the pager the host had %+v", evs)
	}
	if !strings.Contains(hc.HTML(), "Person 6") || strings.Contains(hc.HTML(), "Person 5<") {
		t.Fatalf("page 2: %s", hc.HTML())
	}
}

// toggle is a stateful kit component — one embedding ui.Live, as a kit
// component with events of its own would — for the test below: Toggle is
// its own event, run by its Go code; OnChange is a callback prop.
type toggle struct {
	ui.Live
	Label    string
	OnChange any
	open     bool
}

func (t *toggle) Toggle() { t.open = !t.open }

func (t *toggle) Render() ui.Node {
	state := "closed"
	if t.open {
		state = "open"
	}
	return ui.El("div", []ui.Attr{{Name: "class", Value: "toggle"}},
		ui.El("button", []ui.Attr{{Name: "class", Value: "flip"}, {Name: "onClick", Value: ui.On(t.Toggle)}}, ui.Text(t.Label)),
		ui.El("span", []ui.Attr{{Name: "class", Value: "state"}}, ui.Text(state)),
		ui.El("button", []ui.Attr{{Name: "class", Value: "tell"}, {Name: "onClick", Value: ui.On(t.OnChange)}}, ui.Text("tell")))
}

// A stateful kit component is an instance of its own under the host
// component's: its own events run its Go code and never reach the host —
// zero host calls, its state kept across the host's renders — and its
// callback prop is exactly one host event call.
func TestKitStateful(t *testing.T) {
	host.AddKit("ui.TestToggle", reflect.TypeFor[toggle](), false,
		host.KitProp{Name: "label", Field: "Label", Kind: "string"},
		host.KitProp{Name: "onChange", Field: "OnChange", Kind: "event"})
	m := `{"v":0,"name":"t","routes":[{"path":"/","component":"Page"}],"components":[{"name":"Page",
	  "ir":{"s":["<main><p class=\"n\">","</p>","</main>"],"d":[{"t":"v","p":["n"],"esc":"text"},
	    {"t":"kit","component":"ui.TestToggle","props":{"label":{"lit":"Flip"},"onChange":{"event":"changed"}}}]},
	  "state":{"n":{"kind":"int"}},"events":["changed"]}]}`
	man, err := host.DecodeManifest([]byte(m))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Page": {
		Mount: func(map[string]any, string) (map[string]any, []string, error) {
			return map[string]any{"n": 0}, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"changed": func(st map[string]any, _ []any) (map[string]any, error) {
				st["n"] = st["n"].(float64) + 1
				return st, nil
			},
		},
	}})
	app, err := host.NewApp(man, f)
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
	calls := func() int { return len(f.Calls()) }
	if c.Text(".state") != "closed" || calls() != 1 {
		t.Fatalf("mount: %s, %d calls", c.HTML(), calls())
	}
	if err := c.Click(".flip"); err != nil {
		t.Fatal(err)
	}
	if c.Text(".state") != "open" || calls() != 1 {
		t.Fatalf("its own event: %s, calls %+v", c.HTML(), f.Calls())
	}
	if err := c.Click(".tell"); err != nil {
		t.Fatal(err)
	}
	if evs := f.CallsOf("event"); len(evs) != 1 || evs[0].Event != "changed" || c.Text(".n") != "1" || c.Text(".state") != "open" {
		t.Fatalf("its callback: %s, calls %+v", c.HTML(), f.Calls())
	}
	if err := c.Click(".flip"); err != nil {
		t.Fatal(err)
	}
	if c.Text(".state") != "closed" || len(f.CallsOf("event")) != 1 {
		t.Fatalf("its own event again: %s, calls %+v", c.HTML(), f.Calls())
	}
}

// A kit node is checked when its tree decodes: a component of the kit,
// props it has with values their kinds take, events the component
// declares, content and forwarded attributes only where taken.
func TestKitDecodeErrors(t *testing.T) {
	tree := func(kit string) string { return `{"s":["<div>","</div>"],"d":[` + kit + `]}` }
	for _, tc := range []struct{ kit, want string }{
		{`{"t":"kit","component":"ui.Buton","props":{}}`, `ui.Buton isn't a component of the ui kit, did you mean ui.Button?`},
		{`{"t":"kit","component":"ui.ModalOf","props":{}}`, `doesn't render on a host page`},
		{`{"t":"kit","component":"ui.Button","props":{"varient":{"lit":"primary"}}}`, `has no prop "varient", did you mean variant?`},
		{`{"t":"kit","component":"ui.Button","props":{"variant":{"lit":"primay"}}}`, `"primay" isn't`},
		{`{"t":"kit","component":"ui.Button","props":{"disabled":{"lit":"yes"}}}`, `is a bool`},
		{`{"t":"kit","component":"ui.Button","props":{"attrs":{"lit":[]}}}`, `takes a Go value`},
		{`{"t":"kit","component":"ui.Button","props":{"on":{"lit":"save"}}}`, `is an event`},
		{`{"t":"kit","component":"ui.Input","props":{},"children":{"s":["x"],"d":[]}}`, `takes no content`},
		{`{"t":"kit","component":"ui.Button","props":{},"attrs":[{"name":"data-x","value":{"lit":"1"}}]}`, `forwards no attributes`},
		{`{"t":"kit","component":"ui.Button","props":{"on":{"event":"save"},"x":{"p":["a"]}}}`, `has no prop "x"`},
		{`{"t":"kit","component":"ui.Modal","props":{"icon":{"icon":""}}}`, `isn't an icon's name`},
		{`{"t":"kit","component":"ui.Modal","props":{"subtitle":{"icon":"plus"}}}`, `is a value`},
		{`{"t":"kit","component":"ui.DataTable","props":{"columns":{"items":[{"props":{"hedaer":{"lit":"A"}}}]}}}`, `did you mean header?`},
	} {
		_, err := host.DecodeTree([]byte(tree(tc.kit)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.kit, err, tc.want)
		}
	}
	tr, err := host.DecodeTree([]byte(tree(`{"t":"kit","component":"ui.Modal","props":{"icon":{"icon":"plus","class":"size-4"}}}`)))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := json.Marshal(tr); err != nil || !strings.Contains(string(b), `"icon":{"icon":"plus","class":"size-4"}`) {
		t.Errorf("an icon marshals as %s %v", b, err)
	}
	// in a manifest: an event the component doesn't declare
	m := `{"v":0,"name":"t","routes":[{"path":"/","component":"P"}],"components":[{"name":"P",
	  "ir":` + tree(`{"t":"kit","component":"ui.Modal","props":{"onClose":{"event":"shut"}}}`) + `,"state":{},"events":["close"]}]}`
	if _, err := host.DecodeManifest([]byte(m)); err == nil || !strings.Contains(err.Error(), `event "shut" isn't one the component declares`) {
		t.Errorf("an undeclared event: %v", err)
	}
	// and a forwarded attribute, a node prop's text and a list prop render
	tr, err = host.DecodeTree([]byte(tree(`{"t":"kit","component":"ui.Card","props":{"title":{"lit":"Hi <you>"}},"attrs":[{"name":"data-id","value":{"p":["id"]}}]}`)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := host.Render(tr, map[string]any{"id": float64(7)}, "")
	if err != nil {
		t.Fatal(err)
	}
	if h := html(got); !strings.Contains(h, `data-id="7"`) || !strings.Contains(h, `Hi &lt;you&gt;`) {
		t.Errorf("a Card: %s", h)
	}
	// the IR it decoded marshals back as it was
	b, err := json.Marshal(tr)
	if err != nil || !strings.Contains(string(b), `"t":"kit","component":"ui.Card"`) || !strings.Contains(string(b), `"attrs":[{"name":"data-id","value":{"p":["id"]}}]`) {
		t.Errorf("marshal: %s %v", b, err)
	}
}

func TestUsesKit(t *testing.T) {
	if !kitManifest(t).UsesKit() {
		t.Error("the kit fixture's manifest uses no kit")
	}
	if app := hosttest.App(); app.UsesKit() {
		t.Error("the counter app uses the kit")
	}
	if !strings.Contains(host.KitStyles(), ".vk-btn") {
		t.Error("KitStyles isn't the kit's stylesheet")
	}
}
