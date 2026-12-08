package host_test

import (
	"context"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
)

// What a ModalOf is written with: a lazy region carrying attributes of its
// own, a reload naming its region by an expression, and a write of a
// struct built where the chain renders.
func modalManifest(ir string) string {
	return `{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + ir + `,
		"state":{"rows":{"kind":"any"},"id":{"kind":"string"},"s":{"kind":"signal","initial":null,"sync":true}}}]}`
}

func TestLazyRegionCarriesAttributes(t *testing.T) {
	ir := `{"s":["<main>","</main>"],"d":[{"t":"lazy","when":{"op":"!=","args":[{"sig":["s"]},{"lit":null}]},"each":true,"bare":true,
		"tree":{"s":["<p>x</p>"],"d":[]},
		"init":{"s":["",""],"d":[{"t":"js","on":"vkinit","ops":[["push_focus",{}]]}]}}]}`
	m, err := host.DecodeManifest([]byte(modalManifest(ir)))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := host.RenderComponent(context.Background(), m.Components[0], map[string]any{}, "c1")
	if err != nil {
		t.Fatal(err)
	}
	got := html(tr)
	i := strings.Index(got, "<vk-lazy")
	j := strings.Index(got[i:], ">")
	if i < 0 || !strings.Contains(got[i:i+j], ` data-vk-js-vkinit="[[&#34;push_focus&#34;,{}]]"`) {
		t.Fatalf("the region's start tag lacks its attributes: %s", got)
	}
}

func TestReloadNamesItsRegionByAnExpression(t *testing.T) {
	ir := `{"s":["<b",">x</b>"],"d":[{"t":"js","on":"click","ops":[["reload",{"sel":{"op":"+","args":[{"lit":"#"},{"p":["id"]}]}}]]}]}`
	m, err := host.DecodeManifest([]byte(modalManifest(ir)))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := host.RenderComponent(context.Background(), m.Components[0], map[string]any{"id": "m1"}, "c1")
	if err != nil {
		t.Fatal(err)
	}
	if got := html(tr); !strings.Contains(got, `[[&#34;reload&#34;,{&#34;sel&#34;:&#34;#m1&#34;}]]`) {
		t.Fatalf("got %s", got)
	}
}

func TestSignalWrittenWithAStructBuiltWhereItRenders(t *testing.T) {
	ir := `{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["rows"],"as":"r","key":null,"tree":{"s":["<li",">x</li>"],"d":[
		{"t":"js","on":"click","ops":[["state_set",{"sig":["s"],"v":{"op":"object","args":[{"lit":"ID"},{"p":["r","id"]}]}}]]}]}}]}`
	m, err := host.DecodeManifest([]byte(modalManifest(ir)))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := host.RenderComponent(context.Background(), m.Components[0], map[string]any{"rows": []any{map[string]any{"id": 7.0}}}, "c1")
	if err != nil {
		t.Fatal(err)
	}
	if got := html(tr); !strings.Contains(got, `&#34;v&#34;:{&#34;ID&#34;:7}`) {
		t.Fatalf("got %s", got)
	}
}

func TestWithStartAttrs(t *testing.T) {
	tr := &ui.Tree{Key: 1, Statics: []string{"", ""}, Dyn: []any{`<vk-lazy a="1"><i></i></vk-lazy>`}}
	got := ui.WithStartAttrs(tr, ` b="2"`)
	if got == tr || got.Dyn[0] != `<vk-lazy a="1" b="2"><i></i></vk-lazy>` || tr.Dyn[0] != `<vk-lazy a="1"><i></i></vk-lazy>` {
		t.Fatalf("got %v from %v", got.Dyn, tr.Dyn)
	}
}
