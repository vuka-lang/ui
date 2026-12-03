package live_test

import (
	"context"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// Another process's members (a serving engine's replicas, vuka-lang/web#186)
// join a topic's list after this process's own, a key's metas from both;
// Local is this process's alone.
func TestHostPresenceOthers(t *testing.T) {
	b := roomBridge()
	app := streamsApp(t, 0, b)
	h := &hub{}
	app.Publish = h.publish
	app.Presence().SetOthers(func(topic string) []host.PresenceEntry {
		if topic != "lobby" {
			return nil
		}
		return []host.PresenceEntry{{Key: "ada", Metas: []any{"elsewhere"}}, {Key: "carol", Metas: []any{"x"}}, {Key: "gone"}}
	})
	s, err := app.NewSession(context.Background(), "/room/lobby?user=ada")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	h.clients = append(h.clients, c)
	h.flush(t)
	if got := c.Text(".online"); got != "adacarol" {
		t.Fatalf("ada sees %q", got)
	}
	got := app.Presence().List("lobby")
	if len(got) != 2 || got[0].Key != "ada" || len(got[0].Metas) != 2 || got[0].Metas[1] != "elsewhere" || got[1].Key != "carol" {
		t.Fatalf("the list %+v", got)
	}
	local := app.Presence().Local()
	if len(local) != 1 || len(local["lobby"]) != 1 || local["lobby"][0].Key != "ada" || len(local["lobby"][0].Metas) != 1 {
		t.Fatalf("local %+v", local)
	}
}
