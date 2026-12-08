package host_test

import (
	"context"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
)

// An icon node is ui.Icon's markup.
func TestIconNodeIsTheKitsIcon(t *testing.T) {
	ir := `{"s":["<b>","","</b>"],"d":[{"t":"icon","name":"x"},{"t":"icon","name":"plus","class":"size-4"}]}`
	m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + ir + `,"state":{}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := host.RenderComponent(context.Background(), m.Components[0], map[string]any{}, "c1")
	if err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	if err := ui.Icon("x").Render(context.Background(), &want); err != nil {
		t.Fatal(err)
	}
	var want2 strings.Builder
	ui.Icon("plus", "size-4").Render(context.Background(), &want2)
	if got := html(tr); got != "<b>"+want.String()+want2.String()+"</b>" {
		t.Fatalf("got %s", got)
	}
	if _, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":{"s":["<b ",">x</b>"],"d":[{"t":"icon","name":"x"}]},"state":{}}]}`)); err == nil {
		t.Fatal("an icon inside a tag")
	}
}
