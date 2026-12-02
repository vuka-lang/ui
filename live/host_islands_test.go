package live_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// Islands in a live session: a page placing a Counter island whose count
// is the page's state, with a fallback, the component's content and a
// function prop that is the page's Pick event.
const islandsApp = `{
  "v": 0,
  "name": "app",
  "routes": [{"path": "/", "component": "Board"}],
  "components": [{
    "name": "Board",
    "ir": {
      "s": ["<main><h1>", "</h1>", "<button class=\"inc\"", ">inc</button></main>"],
      "d": [
        {"t": "v", "p": ["title"], "esc": "text"},
        {"t": "island", "name": "Counter", "client": "load", "props": {"count": {"p": ["count"]}, "label": {"lit": "Clicks"}},
         "events": {"onPick": "Pick"},
         "fallback": {"s": ["<p class=\"fallback\">Loading ", "</p>"], "d": [{"t": "v", "p": ["title"], "esc": "text"}]},
         "children": {"s": ["<small>", "</small>"], "d": [{"t": "v", "p": ["title"], "esc": "text"}]}},
        {"t": "send", "event": "Inc"}
      ]
    },
    "state": {"title": {"kind": "string"}, "count": {"kind": "int"}, "picked": {"kind": "any"}},
    "events": ["Inc", "Pick"]
  }],
  "islands": {"dir": ".vuka/islands"}
}`

// The first render is the host element ui.MountIsland renders; a re-render
// changing the island's props patches its props alone — none of the host
// element's statics, its fallback or its content go again, so the browser
// runtime keeps the mounted component and hands it the new props; a call
// of a function prop is the page's event, its argument the call's.
func TestHostIslands(t *testing.T) {
	m, err := host.DecodeManifest([]byte(islandsApp))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Board": {
		Mount: func(map[string]any, string) (map[string]any, []string, error) {
			return map[string]any{"title": "Board", "count": 1}, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Inc": func(st map[string]any, _ []any) (map[string]any, error) {
				st["count"] = st["count"].(float64) + 1
				return st, nil
			},
			"Pick": func(st map[string]any, args []any) (map[string]any, error) {
				st["picked"] = args[0]
				return st, nil
			},
		},
	}})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/")
	island := func(n string) string {
		return `<vk-island data-vk-s="host:Board#i0" data-vk-island="Counter" data-vk-client="load" data-vk-props="{&#34;count&#34;:` + n +
			`,&#34;label&#34;:&#34;Clicks&#34;,&#34;onPick&#34;:{&#34;$vk&#34;:&#34;fn&#34;,&#34;e&#34;:&#34;onpick&#34;}}" data-vk-on-onpick="c1:Pick">` +
			`<p class="fallback">Loading Board</p><template data-vk-slot><small>Board</small></template></vk-island>`
	}
	page := func(n string) string {
		return `<main data-vk-id="c1"><h1>Board</h1>` + island(n) + `<button class="inc" data-vk-on-click="c1:Inc">inc</button></main>`
	}
	if got, want := c.HTML(), page("1"); got != want {
		t.Fatalf("first render\ngot  %s\nwant %s", got, want)
	}

	reply, err := c.Event(ui.Event{Target: "c1:Inc", Type: "click"})
	if err != nil || reply.Error != "" {
		t.Fatalf("Inc: %+v %v", reply, err)
	}
	patch := js(reply)
	if !strings.Contains(patch, `{"u":{"0":{`) || !strings.Contains(patch, `count\u0026#34;:2,`) {
		t.Fatalf("the patch doesn't carry the new props: %s", patch)
	}
	for _, static := range []string{"vk-island", "data-vk-s", "data-vk-island", "data-vk-client", "fallback", "data-vk-slot", "small", "data-vk-on-onpick"} {
		if strings.Contains(patch, static) {
			t.Fatalf("the patch sends %q, which a props update leaves as it is: %s", static, patch)
		}
	}
	if got, want := c.HTML(), page("2"); got != want {
		t.Fatalf("after Inc\ngot  %s\nwant %s", got, want)
	}
	if props, _ := c.Attr("vk-island", "data-vk-props"); props != `{"count":2,"label":"Clicks","onPick":{"$vk":"fn","e":"onpick"}}` {
		t.Fatalf("the client's island props: %s", props)
	}

	// the island calls onPick({day: "mon"}): the runtime sends the host
	// element's handler with the argument as the event's data
	h, _ := c.Attr("vk-island", "data-vk-on-onpick")
	reply, err = c.Event(ui.Event{Target: h, Type: "island", Data: json.RawMessage(`{"day":"mon"}`)})
	if err != nil || reply.Error != "" {
		t.Fatalf("Pick: %+v %v", reply, err)
	}
	evs := f.CallsOf("event")
	if last := evs[len(evs)-1]; last.Event != "Pick" || !reflect.DeepEqual(last.Args, []any{map[string]any{"day": "mon"}}) {
		t.Fatalf("Pick's call: %+v", last)
	}
	if h := c.S.HTML(); h != c.HTML() {
		t.Fatalf("the client holds\n%s\nthe session renders\n%s", c.HTML(), h)
	}
}
