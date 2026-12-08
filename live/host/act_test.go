package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

// An action is an event binding the caller hands a component, which
// renders it as the attribute of the DOM event it forwards it to, with the
// caller's ids and arguments; one left out writes nothing.
const chipTemplate = `{"name":"components.Chip","params":[{"name":"Label","kind":"any"},{"name":"OnClick","kind":"slot"},{"name":"OnKey","kind":"slot"}],"children":false,
	"ir":{"s":["<button","","><b>","</b></button>"],"d":[
		{"t":"act","p":["OnClick"],"on":"click"},
		{"t":"act","p":["OnKey"],"on":"keydown"},
		{"t":"v","p":["Label"],"esc":"text"}]}}`

func TestActionRenders(t *testing.T) {
	ir := `{"s":["<main>","","</main>"],"d":[
		{"t":"call","component":"components.Chip","args":{"Label":{"lit":"Like"},
			"OnClick":{"slot":{"act":true,"tree":{"s":["",""],"d":[{"t":"send","event":"Like","on":"mouseover","args":[{"p":["title"]}]}]}}},
			"OnKey":{"lit":null}},"children":null},
		{"t":"call","component":"components.Chip","args":{"Label":{"lit":"Open"},
			"OnClick":{"lit":null},
			"OnKey":{"slot":{"act":true,"tree":{"s":["",""],"d":[{"t":"send","event":"Open","on":"click"}]}}}},"children":null}]}`
	m := templatesManifest(ir, `[`+chipTemplate+`]`)
	tr := renderPage(t, m, `{"title":"T"}`)
	want := `<main><button data-vk-on-click="c1:Like:&#34;T&#34;"><b>Like</b></button><button data-vk-on-keydown="c1:Open"><b>Open</b></button></main>`
	if got := html(tr); !strings.Contains(got, `data-vk-on-click="c1:Like`) || !strings.Contains(got, `data-vk-on-keydown="c1:Open"`) || strings.Contains(got, "mouseover") {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestActionRefused(t *testing.T) {
	for _, c := range []struct{ name, ir, want string }{
		{"an act outside a tag", `{"s":["<main>","</main>"],"d":[{"t":"act","p":["title"],"on":"click"}]}`, "between a start tag's attributes"},
		{"an action that isn't an event binding", `{"s":["<main>","</main>"],"d":[{"t":"call","component":"components.Chip","args":{"Label":{"lit":"x"},"OnKey":{"lit":null},"OnClick":{"slot":{"act":true,"tree":{"s":["<p>"],"d":[]}}}},"children":null}]}`, "start tag"},
	} {
		_, err := host.DecodeManifest([]byte(templatesManifest(c.ir, `[`+chipTemplate+`]`)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

// A prop of any holds an action too: the caller hands the same binding and
// the component forwards it as ui.On(Prop) does, with an act node.
const anyChipTemplate = `{"name":"components.AnyChip","params":[{"name":"Label","kind":"any"},{"name":"On","kind":"any"}],"children":false,
	"ir":{"s":["<button","><b>","</b></button>"],"d":[
		{"t":"act","p":["On"],"on":"click"},
		{"t":"v","p":["Label"],"esc":"text"}]}}`

func TestActionHeldByAnyProp(t *testing.T) {
	ir := `{"s":["<main>","","</main>"],"d":[
		{"t":"call","component":"components.AnyChip","args":{"Label":{"lit":"Go"},
			"On":{"slot":{"act":true,"tree":{"s":["",""],"d":[{"t":"send","event":"Like","on":"click"}]}}}},"children":null},
		{"t":"call","component":"components.AnyChip","args":{"Label":{"lit":"Plain"},"On":{"p":["title"]}},"children":null}]}`
	m := templatesManifest(ir, `[`+anyChipTemplate+`]`)
	got := html(renderPage(t, m, `{"title":"T"}`))
	want := `<main><button data-vk-on-click="c1:Like"><b>Go</b></button><button><b>Plain</b></button></main>`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
