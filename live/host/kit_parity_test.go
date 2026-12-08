package host_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// goKit is a Go page: its render is the Go twin of a host page's IR.
type goKit struct {
	ui.Live
	render func(p *goKit) ui.Node
	log    *[]string
}

func (p *goKit) Render() ui.Node { return p.render(p) }

func (p *goKit) note(name string) func() { return func() { *p.log = append(*p.log, name) } }

// kitTwin renders the IR tree (one component, state state) as a host page
// and render as a Go page, and holds their HTML byte for byte, at mount
// and after each click.
func kitTwin(t *testing.T, tree string, state map[string]any, events []string, render func(p *goKit) ui.Node, clicks ...string) {
	t.Helper()
	m := `{"v":0,"name":"t","routes":[{"path":"/","component":"Page"}],"components":[{"name":"Page","ir":` + tree + `,"state":{`
	var decl []string
	for k := range state {
		decl = append(decl, `"`+k+`":{"kind":"any"}`)
	}
	ev, _ := json.Marshal(events)
	m += strings.Join(decl, ",") + `},"events":` + string(ev) + `}]}`
	man, err := host.DecodeManifest([]byte(m))
	if err != nil {
		t.Fatal(err)
	}
	evs := map[string]func(map[string]any, []any) (map[string]any, error){}
	for _, e := range events {
		evs[e] = func(st map[string]any, _ []any) (map[string]any, error) { return st, nil }
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Page": {
		Mount:  func(map[string]any, string) (map[string]any, []string, error) { return state, nil, nil },
		Events: evs,
	}})
	app, err := host.NewApp(man, f)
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
	var log []string
	gs := live.NewSession(context.Background(), func(context.Context) ui.Node {
		return &ui.ComponentNode{Site: "p", Props: &goKit{render: render, log: &log}, Routed: true}
	})
	t.Cleanup(gs.Close)
	gc, err := livetest.Join(gs, 2)
	if err != nil {
		t.Fatal(err)
	}
	sameHTML(t, "mount", gc, hc)
	for _, sel := range clicks {
		for _, c := range []*livetest.Client{gc, hc} {
			if err := c.Click(sel); err != nil {
				t.Fatalf("click %s: %v", sel, err)
			}
		}
		sameHTML(t, "click "+sel, gc, hc)
	}
}

func TestKitCoverageTwins(t *testing.T) {
	p := func(s string) ui.Node { return ui.El("p", nil, ui.Text(s)) }
	para := `{"s":["<p>hi</p>"],"d":[]}`
	t.Run("drawer", func(t *testing.T) {
		kitTwin(t, `{"s":["<div>","</div>"],"d":[{"t":"kit","component":"ui.Drawer","props":{"title":{"lit":"Order"},"side":{"lit":"left"},"class":{"lit":"wide"}},"children":`+para+`}]}`,
			map[string]any{}, nil, func(*goKit) ui.Node {
				return ui.El("div", nil, ui.Drawer{Title: ui.Text("Order"), Side: "left", Class: "wide", Children: p("hi")})
			})
	})
	t.Run("popover", func(t *testing.T) {
		kitTwin(t, `{"s":["<div>","</div>"],"d":[{"t":"kit","component":"ui.Popover","props":{"title":{"p":["t"]}},"children":`+para+`}]}`,
			map[string]any{"t": "Help"}, nil, func(*goKit) ui.Node {
				return ui.El("div", nil, ui.Popover{Title: ui.Text("Help"), Children: p("hi")})
			})
	})
	t.Run("icon prop", func(t *testing.T) {
		kitTwin(t, `{"s":["<div>","</div>"],"d":[{"t":"kit","component":"ui.Modal","props":{"ref":{"lit":"m"},"title":{"lit":"T"},"icon":{"icon":"plus","class":"size-4"},"open":{"lit":true}}}]}`,
			map[string]any{}, nil, func(*goKit) ui.Node {
				return ui.El("div", nil, ui.Modal{Ref: "m", Title: ui.Text("T"), Icon: ui.Icon("plus", "size-4"), Open: true})
			})
	})
	t.Run("tabs slots", func(t *testing.T) {
		kitTwin(t, `{"s":["<div>","</div>"],"d":[{"t":"kit","component":"ui.Tabs","props":{"tabs":{"items":[`+
			`{"props":{"label":{"lit":"A"},"on":{"event":"pick"},"active":{"lit":true},"count":{"lit":3}}},`+
			`{"props":{"label":{"lit":"B"},"href":{"lit":"/b"},"icon":{"lit":"users"}}}]}}}]}`,
			map[string]any{}, []string{"pick"}, func(p *goKit) ui.Node {
				return ui.El("div", nil, ui.Tabs{Tabs: []ui.Tab{
					{Label: "A", On: p.note("pick"), Active: true, Count: ui.Count(3)},
					{Label: "B", Href: "/b", Icon: "users"},
				}})
			}, ".vk-tab")
	})
	t.Run("tabs list", func(t *testing.T) {
		kitTwin(t, `{"s":["<div>","</div>"],"d":[{"t":"kit","component":"ui.Tabs","props":{"tabs":{"lit":[{"Label":"A","Href":"/a"}]}}}]}`,
			map[string]any{}, nil, func(*goKit) ui.Node {
				return ui.El("div", nil, ui.Tabs{Tabs: []ui.Tab{{Label: "A", Href: "/a"}}})
			})
	})
	t.Run("keyed handler ids", func(t *testing.T) {
		item := `{"s":["<li data-vk-key=\"","\">","","</li>"],"d":[{"t":"v","p":["r","id"],"esc":"attr"},` +
			`{"t":"kit","component":"ui.Button","props":{"on":{"event":"remove"}},"children":{"s":["x"],"d":[]}},` +
			`{"t":"kit","component":"ui.Button","props":{"on":{"event":"edit"}},"children":{"s":["y"],"d":[]}}]}`
		kitTwin(t, `{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["rows"],"as":"r","key":["id"],"tree":`+item+`}]}`,
			map[string]any{"rows": []any{map[string]any{"id": 7}, map[string]any{"id": "a b"}}}, []string{"remove", "edit"},
			func(p *goKit) ui.Node {
				var lis []ui.Node
				for _, id := range []any{7, "a b"} {
					lis = append(lis, ui.El("li", []ui.Attr{{Name: "key", Value: id}},
						ui.Button{On: p.note("remove"), Children: ui.Text("x")},
						ui.Button{On: p.note("edit"), Children: ui.Text("y")}))
				}
				return ui.El("ul", nil, lis...)
			}, ".vk-btn")
	})
}
