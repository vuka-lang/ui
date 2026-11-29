package ui_test

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/uigen"
)

// ciTag is a client component its outer's rows make: its program carries
// its own markup (r), so the browser can make an instance.
type ciTag struct {
	Name string `json:"name"`
	N    int    `json:"n"`
	on   ui.State[bool]
}

const ciTagSrc = `<span data-vk-c={uigen.ClientMount(ciTagProgram, t.Name, t.N, t.on)} hidden={uigen.ClientSpot(1, !t.on.Get())}>{uigen.ClientSpot(0, t.Name)}<button onClick={uigen.Toggle(ui.JS, t.on)}>x</button></span>`

var ciTagProgram = uigen.ClientProgram(`{"v":1,"p":["name","n"],"st":["on"],"h":[],"s":[["x",["p","name"]],["x",["!",["st","on"]]]],"r":{"tpl":0,"h":[["m"],["x",1],["x",0],["k",0]]}}`, ciTagSrc)

func (t *ciTag) View() ui.Node {
	uigen.States(t)
	return ui.HTML(ciTagSrc, uigen.ClientMount(ciTagProgram, t.Name, t.N, t.on), uigen.ClientSpot(1, !t.on.Get()), uigen.ClientSpot(0, t.Name), uigen.Toggle(ui.JS, t.on))
}

func (t *ciTag) Render(ctx context.Context, w io.Writer) error { return t.View().Render(ctx, w) }

type ciRow struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ciList ranges over its rows, each holding a ciTag.
type ciList struct{ Rows []ciRow }

const ciRowSrc = `<li key={uigen.ClientHole(0, r.ID)} data-vk-key={uigen.ClientHole(1, r.ID)}>{uigen.ClientIn(vkScope, 1, &ciTag{Name: r.Name}, r.ID)}</li>`

var ciListProgram = uigen.ClientProgram(`{"v":1,"p":["Rows"],"st":[],"h":[],"s":[["for",["p","Rows"],null,"r#0",{"tpl":0,"h":[["h",[".",["l","r#0"],"id",0]],["h",[".",["l","r#0"],"id",0]],["c",1]]}],["comp",{"name":[".",["l","r#0"],"name",""]},[[".",["l","r#0"],"id",0]]]]}`, ciRowSrc)

func (l *ciList) View() ui.Node {
	scope := uigen.ClientScope()
	var lis []ui.Node
	for _, r := range l.Rows {
		lis = append(lis, ui.HTML(ciRowSrc, uigen.ClientHole(0, r.ID), uigen.ClientHole(1, r.ID), uigen.ClientIn(scope, 1, &ciTag{Name: r.Name}, r.ID)))
	}
	m := uigen.ClientMount(ciListProgram, scope, l.Rows, uigen.ClientProto(1, &ciTag{}))
	return ui.HTML(`<ul data-vk-c={m}>{uigen.ClientFrame(0, lis)}</ul>`, m, uigen.ClientFrame(0, lis))
}

func mounts(t *testing.T, out string) []map[string]any {
	t.Helper()
	var ms []map[string]any
	for _, m := range regexp.MustCompile(`data-vk-c="([^"]*)"`).FindAllStringSubmatch(out, -1) {
		var v map[string]any
		if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &v); err != nil {
			t.Fatal(err)
		}
		ms = append(ms, v)
	}
	return ms
}

// A client component inside a frame: its states are named by its place —
// the outer's scope, the tag's slot, its row's key — and the outer's mount
// carries its prototype, its states named under the placeholder.
func TestClientIn(t *testing.T) {
	out, err := ui.String(context.Background(), (&ciList{Rows: []ciRow{{7, "a/b"}, {9, "c"}}}).View())
	if err != nil {
		t.Fatal(err)
	}
	ms := mounts(t, out)
	if len(ms) != 3 {
		t.Fatalf("mounts in %s", out)
	}
	scope, _ := ms[0]["i"].(string)
	if scope == "" || strings.ContainsAny(scope, ":/") {
		t.Errorf("outer's place %q", scope)
	}
	for i, id := range []string{"7", "9"} {
		in := ms[i+1]
		on := in["st"].(map[string]any)["on"].(map[string]any)["s"].(string)
		if in["i"] != scope+"/1/"+id || in["o"] != 1.0 || !strings.HasPrefix(on, scope+"/1/"+id+":") {
			t.Errorf("instance %d: %v", i, in)
		}
	}
	z := ms[0]["z"].(map[string]any)["1"].(map[string]any)
	pm := z["m"].(map[string]any)
	on := pm["st"].(map[string]any)["on"].(map[string]any)["s"].(string)
	if pm["i"] != "~vkp~" || !strings.HasPrefix(on, "~vkp~:") || pm["p"].(map[string]any)["name"] != "" || pm["o"] != 1.0 {
		t.Errorf("prototype mount %v", pm)
	}
	if r := z["r"].([]any); len(r) != 1 || !strings.Contains(r[0].(string), "data-vk-js-click") || !strings.Contains(r[0].(string), html.EscapeString(`"s":"`+on+`"`)) {
		t.Errorf("prototype values %v", r)
	}
	if !strings.Contains(out, `<li data-vk-key="7"><span data-vk-c=`) {
		t.Errorf("render %s", out)
	}
	src, _ := ui.ClientProgram(ms[1]["c"].(string))
	var prog struct{ R map[string]any }
	json.Unmarshal(src, &prog)
	d, _ := json.Marshal(prog.R["d"])
	if want := `[["m"],["b","hidden",1,0,0],["s",0],["k",0]]`; string(d) != want {
		t.Errorf("root template's dynamics %s, want %s (%s)", d, want, src)
	}
	again, _ := ui.String(context.Background(), (&ciList{Rows: []ciRow{{9, "c"}}}).View())
	if am := mounts(t, again); am[1]["st"].(map[string]any)["on"].(map[string]any)["s"] != strings.Replace(ms[2]["st"].(map[string]any)["on"].(map[string]any)["s"].(string), scope, am[0]["i"].(string), 1) {
		t.Errorf("the row of key 9 named its state otherwise once alone: %v vs %v", am[1], ms[2])
	}
}

// A component that can't be made by the browser is refused where its
// prototype renders, naming why.
func TestClientInRefused(t *testing.T) {
	_, err := ui.String(context.Background(), uigen.ClientMount(ciListProgram, uigen.ClientScope(), []ciRow{}, uigen.ClientProto(1, &clientTotals{})))
	if err == nil || !strings.Contains(err.Error(), "can't be inside a client component's frame") {
		t.Errorf("err %v", err)
	}
}
