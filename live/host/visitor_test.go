package host

import (
	"encoding/json"
	"testing"
)

// The visitor and the session write ride the calls' params and results
// only when present: a host without the "session" capability sees the
// frames it saw before.
func TestVisitorWire(t *testing.T) {
	b, _ := json.Marshal(EventRequest{Component: "Cart", Session: "s", State: map[string]any{}, Event: "Add", Args: []any{}})
	if string(b) != `{"component":"Cart","session":"s","state":{},"event":"Add","args":[]}` {
		t.Fatalf("without: %s", b)
	}
	b, _ = json.Marshal(EventRequest{Component: "Cart", Session: "s", Event: "Add", Visitor: &Visitor{ID: "v1", Values: map[string]any{"cart": 1}}})
	if want := `{"component":"Cart","session":"s","state":null,"event":"Add","args":null,"visitor":{"id":"v1","values":{"cart":1},"user":null}}`; string(b) != want {
		t.Fatalf("with: %s", b)
	}
	var res StateResult
	if err := json.Unmarshal([]byte(`{"state":{},"session":{"set":{"cart":2},"delete":["x"],"cycle":true}}`), &res); err != nil {
		t.Fatal(err)
	}
	if res.Session.Empty() || res.Session.Set["cart"] != 2.0 || res.Session.Delete[0] != "x" || !res.Session.Cycle {
		t.Fatalf("result: %+v", res.Session)
	}
	if !(*SessionWrite)(nil).Empty() || !(&SessionWrite{}).Empty() {
		t.Fatal("Empty")
	}
}
