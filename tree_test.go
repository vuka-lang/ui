package ui_test

import (
	"context"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
)

func TestBuildTree(t *testing.T) {
	ctx := context.Background()
	rows := func(n int) ui.Node {
		return ui.Nodes(func(add func(ui.Node)) {
			for i := range n {
				add(ui.F(2, "Ed(h)", ui.El("li", []ui.Attr{{Name: "key", Value: i}}, ui.Child(i))))
			}
		})
	}
	n := ui.F(1, "Esd(tbE(h))tE()", ui.El("ul", []ui.Attr{{Name: "className", Value: "x"}, {Name: "id", Value: 7}},
		ui.Text("a<"), rows(3), ui.El("script", nil, ui.Child("</script>"))), ui.Text(" "), ui.El("br", nil))
	tr, err := ui.BuildTree(ctx, n, true)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	tr.HTML(&b, nil)
	want, _ := ui.String(ctx, n)
	if b.String() != want {
		t.Fatalf("tree html\n%s\nwant\n%s", b.String(), want)
	}
	if len(tr.Statics) != len(tr.Dyn)+1 || len(tr.Dyn) != 3 {
		t.Fatalf("statics %q dyn %#v", tr.Statics, tr.Dyn)
	}
	if l := tr.Dyn[1].(*ui.TreeList); len(l.Items) != 3 || l.Keys[2] != "int=2" {
		t.Fatalf("list %#v", l)
	}
	bad := ui.F(3, "E(h)", ui.Text("not an element"))
	tr, err = ui.BuildTree(ctx, bad, true)
	if err != nil || len(tr.Dyn) != 1 || tr.Dyn[0] != "not an element" {
		t.Fatalf("a frame its shape doesn't fit is opaque: %#v %v", tr, err)
	}
}

// TestBuildTreeTeleport: a Teleport is a tree of its own whose HTML is the
// element's, byte for byte, and whose children keep their frames.
func TestBuildTreeTeleport(t *testing.T) {
	ctx := context.Background()
	for _, tp := range []ui.Teleport{{}, {To: "#overlays", ID: `m"<&'1`}} {
		tp.Children = ui.F(11, "Esd(h)", ui.El("div", []ui.Attr{{Name: "class", Value: "x"}, {Name: "title", Value: "a&b"}}, ui.Child("hi<")))
		in := ui.F(12, "E(c)", ui.El("main", nil, tp))
		tr, err := ui.BuildTree(ctx, in, true)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		tr.HTML(&b, nil)
		want, _ := ui.String(ctx, in)
		if b.String() != want {
			t.Fatalf("tree html\n%s\nwant\n%s", b.String(), want)
		}
		tt, ok := tr.Dyn[0].(*ui.Tree)
		if !ok || len(tt.Dyn) != 1 || !strings.HasPrefix(tt.Statics[0], "<vk-teleport") {
			t.Fatalf("the Teleport isn't a tree: %#v", tr.Dyn[0])
		}
		if kids, ok := tt.Dyn[0].(*ui.Tree); !ok || len(kids.Dyn) != 2 {
			t.Fatalf("the children lost their frame: %#v", tt.Dyn[0])
		}
		again, _ := ui.BuildTree(ctx, in, true)
		if a := again.Dyn[0].(*ui.Tree); a.Key != tt.Key || &a.Statics[0] != &tt.Statics[0] {
			t.Fatal("a Teleport's statics aren't interned")
		}
	}
	bad := ui.F(13, "E(c)", ui.El("main", nil, ui.Teleport{To: "nowhere", Children: ui.Text("x")}))
	if _, err := ui.BuildTree(ctx, bad, true); err == nil || !strings.Contains(err.Error(), "Teleport's to") {
		t.Fatalf("a bad To: %v", err)
	}
}
