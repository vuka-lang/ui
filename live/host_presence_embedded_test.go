package live_test

import (
	"context"
	"maps"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// A presence field in an embedded live component: each placement is an
// instance of its own, tracked on the topic its prop names and listing it;
// one going away (its tag gone, its page closed) leaves the topic.
const presenceEmbeddedManifest = `{
  "v": 0,
  "name": "app",
  "routes": [{"path": "/hall", "component": "Hall"}],
  "components": [{
    "name": "Hall",
    "ir": {
      "s": ["<main>", "<button class=\"hide\"", ">hide</button></main>"],
      "d": [
        {"t": "for", "over": ["rooms"], "as": "r", "key": ["id"], "tree": {"s": ["", ""], "d": [
          {"t": "call", "component": "Roster", "args": {"room": {"p": ["r", "id"]}}, "key": {"p": ["r", "id"]}, "children": null}]}},
        {"t": "send", "event": "Hide"}
      ]
    },
    "state": {"rooms": {"kind": "any"}},
    "events": ["Hide"]
  }, {
    "name": "Roster",
    "embedded": true,
    "ir": {
      "s": ["<ul class=\"", "\">", "</ul>"],
      "d": [
        {"t": "v", "p": ["room"], "esc": "attr"},
        {"t": "for", "over": ["online"], "as": "p", "key": ["key"], "tree": {
          "s": ["<li>", ":", "</li>"], "d": [{"t": "v", "p": ["p", "key"], "esc": "text"}, {"t": "for", "over": ["p", "metas"], "as": "m", "tree": {"s": ["*"], "d": []}}]
        }}
      ]
    },
    "state": {"room": {"kind": "string", "prop": true}, "online": {"kind": "presence", "topic": {"path": ["room"]}}}
  }]
}`

func TestHostPresenceEmbedded(t *testing.T) {
	m, err := host.DecodeManifest([]byte(presenceEmbeddedManifest))
	if err != nil {
		t.Fatal(err)
	}
	b := &fnBridge{
		mount: func(r host.MountRequest) (host.MountResult, error) {
			st := maps.Clone(r.State)
			if r.Component == "Hall" {
				return host.MountResult{State: map[string]any{"rooms": []any{map[string]any{"id": "a"}, map[string]any{"id": "b"}}}}, nil
			}
			return host.MountResult{State: st, Track: []host.Track{{Topic: st["room"].(string), Key: "guest", Meta: r.Session}}}, nil
		},
		event: func(r host.EventRequest) (host.StateResult, error) {
			return host.StateResult{State: map[string]any{"rooms": []any{map[string]any{"id": "a"}}}}, nil
		},
	}
	app, err := host.NewApp(m, b)
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{}
	app.Publish = h.publish
	open := func() (*live.Session, *livetest.Client) {
		s, err := app.NewSession(context.Background(), "/hall")
		if err != nil {
			t.Fatal(err)
		}
		c, err := livetest.Join(s, 2)
		if err != nil {
			t.Fatal(err)
		}
		h.clients = append(h.clients, c)
		h.flush(t)
		return s, c
	}
	s1, c1 := open()
	if got := app.Presence().List("a"); len(got) != 1 || len(got[0].Metas) != 1 {
		t.Fatalf("room a after one page: %+v", got)
	}
	s2, c2 := open()
	defer s2.Close()
	for _, c := range []*livetest.Client{c1, c2} {
		if got := c.Text(".a"); got != "guest:**" {
			t.Fatalf("room a shows %q", got)
		}
		if got := c.Text(".b"); got != "guest:**" {
			t.Fatalf("room b shows %q", got)
		}
	}
	// the first page's b roster goes away with its tag
	if m, err := c1.Event(ui.Event{Target: "c1:Hide", Type: "click"}); err != nil || m.Error != "" {
		t.Fatal(m.Error, err)
	}
	h.flush(t)
	if got := c2.Text(".b"); got != "guest:*" {
		t.Fatalf("after a roster left, room b shows %q", got)
	}
	if got := c2.Text(".a"); got != "guest:**" {
		t.Fatalf("room a shows %q", got)
	}
	// the first page closes: its a roster leaves too
	s1.Close()
	h.clients[0] = nil
	h.flush(t)
	if got := c2.Text(".a"); got != "guest:*" {
		t.Fatalf("after the page closed, room a shows %q", got)
	}
}
