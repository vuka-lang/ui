package live_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// Host streams and presence (vuka-lang/ui#151, #152): a host result's
// stream operations travel as a Go stream's batches do — the rows a batch
// inserts and the keys it deletes, never the list — and its tracks make
// the members its presence lists render.

const streamsManifest = `{
  "v": 0,
  "name": "app",
  "routes": [
    {"path": "/feed", "component": "Feed"},
    {"path": "/room/{room}", "component": "Room"}
  ],
  "components": [
    {
      "name": "Feed",
      "ir": {
        "s": ["<section><ul class=\"log\"", ">", "</ul><p class=\"n\">", "</p></section>"],
        "d": [
          {"t": "stream", "p": ["messages"]},
          {"t": "rows", "over": ["messages"], "as": "m", "key": ["id"], "tree": {
            "s": ["<li data-vk-row=\"", "\"><span>", "</span><button class=\"rm\"", ">x</button></li>"],
            "d": [
              {"t": "v", "p": ["m", "id"], "esc": "attr"},
              {"t": "v", "p": ["m", "text"], "esc": "text"},
              {"t": "send", "event": "Remove", "args": [{"p": ["m", "id"]}]}
            ]
          }},
          {"t": "v", "p": ["n"], "esc": "text"}
        ]
      },
      "state": {
        "messages": {"kind": "stream", "key": ["id"], "limit": %LIMIT%},
        "n": {"kind": "int"}
      },
      "events": ["Add", "Remove", "Ops", "Bad"]
    },
    {
      "name": "Room",
      "ir": {
        "s": ["<main><ul class=\"online\">", "</ul><p class=\"diffs\">", "</p></main>"],
        "d": [
          {"t": "for", "over": ["online"], "as": "p", "key": ["key"], "tree": {
            "s": ["<li>", "</li>"], "d": [{"t": "v", "p": ["p", "key"], "esc": "text"}]
          }},
          {"t": "v", "p": ["diffs"], "esc": "text"}
        ]
      },
      "state": {
        "room": {"kind": "string", "url": "room"},
        "online": {"kind": "presence", "topic": {"path": ["room"]}},
        "diffs": {"kind": "int"}
      },
      "events": ["Leave"]
    }
  ]
}`

// fnBridge is a host whose calls are functions.
type fnBridge struct {
	mount  func(host.MountRequest) (host.MountResult, error)
	event  func(host.EventRequest) (host.StateResult, error)
	info   func(host.InfoRequest) (host.StateResult, error)
	mu     sync.Mutex
	infos  []host.InfoRequest
	events []host.EventRequest
}

func (b *fnBridge) Mount(_ context.Context, r host.MountRequest) (host.MountResult, error) {
	return b.mount(r)
}
func (b *fnBridge) Event(_ context.Context, r host.EventRequest) (host.StateResult, error) {
	b.mu.Lock()
	b.events = append(b.events, r)
	b.mu.Unlock()
	return b.event(r)
}
func (b *fnBridge) Info(_ context.Context, r host.InfoRequest) (host.StateResult, error) {
	b.mu.Lock()
	b.infos = append(b.infos, r)
	b.mu.Unlock()
	if b.info == nil {
		return host.StateResult{State: r.State}, nil
	}
	return b.info(r)
}
func (b *fnBridge) Unmount(context.Context, host.UnmountRequest) error { return nil }

func msgRows(from, to int) []any {
	var out []any
	for i := from; i < to; i++ {
		out = append(out, map[string]any{"id": i, "text": fmt.Sprintf("message %d", i)})
	}
	return out
}

func streamsApp(t *testing.T, limit int, b *fnBridge) *host.App {
	t.Helper()
	m, err := host.DecodeManifest([]byte(strings.Replace(streamsManifest, "%LIMIT%", fmt.Sprint(limit), 1)))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, b)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// feedBridge mounts the feed with rows 0..n; Add inserts the row its
// argument numbers, Remove deletes a key, Ops runs the operations it is
// given, Bad returns the rows in the state.
func feedBridge(n int) *fnBridge {
	return &fnBridge{
		mount: func(r host.MountRequest) (host.MountResult, error) {
			return host.MountResult{State: map[string]any{"n": n}, Streams: map[string][]host.StreamOp{"messages": {{Op: host.OpInsert, Rows: msgRows(0, n)}}}}, nil
		},
		event: func(r host.EventRequest) (host.StateResult, error) {
			st := maps.Clone(r.State)
			switch r.Event {
			case "Add":
				i := int(r.Args[0].(float64))
				st["n"] = st["n"].(float64) + 1
				return host.StateResult{State: st, Streams: map[string][]host.StreamOp{"messages": {{Op: host.OpInsert, Rows: msgRows(i, i+1)}}}}, nil
			case "Remove":
				st["n"] = st["n"].(float64) - 1
				return host.StateResult{State: st, Streams: map[string][]host.StreamOp{"messages": {{Op: host.OpDelete, Keys: r.Args}}}}, nil
			case "Ops":
				var ops []host.StreamOp
				j, _ := json.Marshal(r.Args[0])
				json.Unmarshal(j, &ops)
				return host.StateResult{State: st, Streams: map[string][]host.StreamOp{"messages": ops}}, nil
			case "Bad":
				st["messages"] = msgRows(0, 1)
				return host.StateResult{State: st}, nil
			}
			return host.StateResult{}, fmt.Errorf("no event %s", r.Event)
		},
	}
}

func rowKeys(rows []livetest.Row) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Key
	}
	return out
}

func keySpan(from, to int) []string {
	var out []string
	for i := from; i < to; i++ {
		out = append(out, fmt.Sprint(i))
	}
	return out
}

func streamOps(t *testing.T, c *livetest.Client, ops ...host.StreamOp) live.ServerMessage {
	t.Helper()
	m, err := c.Event(ui.Event{Target: "c1:Ops", Type: "click", Args: []json.RawMessage{json.RawMessage(js(ops))}})
	if err != nil || m.Type == live.Error || m.Error != "" {
		t.Fatalf("Ops %s: %+v %v", js(ops), m, err)
	}
	return m
}

// A stream's rows are the browser's: the first render sends the mounted
// rows, an insert sends its one row, a delete its key — never the list —
// and a row's push names the owner's event.
func TestHostStreamOps(t *testing.T) {
	b := feedBridge(50)
	app := streamsApp(t, 0, b)
	c := hostClient(t, app, "/feed")

	if got := rowKeys(c.Stream("c1", "messages")); !slices.Equal(got, keySpan(0, 50)) {
		t.Fatalf("first render rows %v", got)
	}
	html := c.HTML()
	for _, want := range []string{`<ul class="log" data-vk-stream="messages" data-vk-batch="`, `<li data-vk-row="7"><span>message 7</span><button class="rm" data-vk-on-click="c1:Remove:7">`} {
		if !strings.Contains(html, want) {
			t.Fatalf("first render lacks %s:\n%s", want, html)
		}
	}

	// an insert: the patch carries the one row
	before := c.Bytes
	m, err := c.Event(ui.Event{Target: "c1:Add", Type: "click", Args: []json.RawMessage{json.RawMessage(`50`)}})
	if err != nil || m.Type == live.Error || m.Error != "" {
		t.Fatalf("Add: %+v %v", m, err)
	}
	size := c.Bytes - before
	patch := js(m)
	if !strings.Contains(patch, "message 50") || strings.Count(patch, "message ") != 1 {
		t.Fatalf("the insert's patch carries other rows than its one: %s", patch)
	}
	if size > 400 {
		t.Fatalf("the insert's patch is %d bytes, for one row among 51: %s", size, patch)
	}
	t.Logf("insert of one row into 50: a %d-byte patch: %s", size, patch)
	if got := rowKeys(c.Stream("c1", "messages")); !slices.Equal(got, keySpan(0, 51)) || c.Text(".n") != "51" {
		t.Fatalf("after Add rows %v, n %s", got, c.Text(".n"))
	}

	// a row's button pushes Remove with its key: a delete, its key alone
	before = c.Bytes
	if err := c.Click(`li[data-vk-row="7"] .rm`); err != nil {
		t.Fatal(err)
	}
	if got := rowKeys(c.Stream("c1", "messages")); slices.Contains(got, "7") || len(got) != 50 {
		t.Fatalf("after Remove rows %v", got)
	}
	if last := b.events[len(b.events)-1]; last.Event != "Remove" || js(last.Args) != `[7]` {
		t.Fatalf("Remove: %+v", last)
	}
	if size := c.Bytes - before; size > 200 {
		t.Fatalf("the delete's patch is %d bytes", size)
	}

	// the op set: prepend, insert_at, an insert of a key held (morphed in
	// place), a delete, then a reset
	streamOps(t, c, host.StreamOp{Op: host.OpPrepend, Rows: msgRows(100, 102)})
	if got := rowKeys(c.Stream("c1", "messages"))[:3]; !slices.Equal(got, []string{"100", "101", "0"}) {
		t.Fatalf("after prepend %v", got)
	}
	streamOps(t, c, host.StreamOp{Op: host.OpInsertAt, At: 1, Rows: msgRows(200, 201)})
	if got := rowKeys(c.Stream("c1", "messages"))[:3]; !slices.Equal(got, []string{"100", "200", "101"}) {
		t.Fatalf("after insert_at %v", got)
	}
	streamOps(t, c, host.StreamOp{Op: host.OpInsert, Rows: []any{map[string]any{"id": 200, "text": "edited"}}})
	if got := c.Stream("c1", "messages"); got[1].Key != "200" || !strings.Contains(got[1].Text, "edited") {
		t.Fatalf("an insert of a held key: %+v", got[:3])
	}
	streamOps(t, c, host.StreamOp{Op: host.OpDelete, Keys: []any{100, "101"}})
	if got := rowKeys(c.Stream("c1", "messages"))[:2]; !slices.Equal(got, []string{"200", "0"}) {
		t.Fatalf("after delete %v", got)
	}
	streamOps(t, c, host.StreamOp{Op: host.OpReset, Rows: msgRows(5, 7)})
	if got := rowKeys(c.Stream("c1", "messages")); !slices.Equal(got, []string{"5", "6"}) {
		t.Fatalf("after reset %v", got)
	}
	streamOps(t, c, host.StreamOp{Op: host.OpReset})
	if got := c.Stream("c1", "messages"); len(got) != 0 {
		t.Fatalf("after an empty reset %v", got)
	}
}

// A limit — the manifest's, then an op's — bounds what the browser keeps,
// trimming as a Go stream's limit does.
func TestHostStreamLimit(t *testing.T) {
	app := streamsApp(t, 3, feedBridge(5))
	c := hostClient(t, app, "/feed")
	if got := rowKeys(c.Stream("c1", "messages")); !slices.Equal(got, []string{"2", "3", "4"}) {
		t.Fatalf("mounted 5 rows at limit 3: %v", got)
	}
	streamOps(t, c, host.StreamOp{Op: host.OpInsert, Rows: msgRows(10, 12)})
	if got := rowKeys(c.Stream("c1", "messages")); !slices.Equal(got, []string{"4", "10", "11"}) {
		t.Fatalf("an insert trims the start: %v", got)
	}
	streamOps(t, c, host.StreamOp{Op: host.OpPrepend, Rows: msgRows(20, 21)})
	if got := rowKeys(c.Stream("c1", "messages")); !slices.Equal(got, []string{"20", "4", "10"}) {
		t.Fatalf("a prepend trims the end: %v", got)
	}
	streamOps(t, c, host.StreamOp{Op: host.OpLimit, Limit: 2, Trim: host.TrimEnd}, host.StreamOp{Op: host.OpInsert, Rows: msgRows(30, 31)})
	if got := rowKeys(c.Stream("c1", "messages")); !slices.Equal(got, []string{"20", "4"}) {
		t.Fatalf("limit 2 trimming the end drops what is inserted past it: %v", got)
	}
}

// A host's stream mistakes fail its call, the instance keeping its state
// and its rows.
func TestHostStreamErrors(t *testing.T) {
	app := streamsApp(t, 0, feedBridge(2))
	c := hostClient(t, app, "/feed")
	for _, tc := range []struct {
		ev   ui.Event
		want string
	}{
		{ui.Event{Target: "c1:Bad", Type: "click"}, "its rows are the engine's"},
		{ui.Event{Target: "c1:Ops", Type: "click", Args: []json.RawMessage{json.RawMessage(`[{"op":"insert","rows":[{"text":"no id"}]}]`)}}, "row 0 has no key at id"},
		{ui.Event{Target: "c1:Ops", Type: "click", Args: []json.RawMessage{json.RawMessage(`[{"op":"append","rows":[]}]`)}}, `no operation "append"`},
		{ui.Event{Target: "c1:Ops", Type: "click", Args: []json.RawMessage{json.RawMessage(`[{"op":"limit","limit":-1}]`)}}, "a limit is 0"},
	} {
		m, err := c.Event(tc.ev)
		if err != nil {
			t.Fatal(err)
		}
		if m.Error == "" || !strings.Contains(m.Error, tc.want) {
			t.Fatalf("%s: %+v, want an error with %q", tc.ev.Target, m, tc.want)
		}
	}
	if got := rowKeys(c.Stream("c1", "messages")); !slices.Equal(got, []string{"0", "1"}) {
		t.Fatalf("rows after failed calls: %v", got)
	}
}

// The manifest's checks of a stream's markup and fields.
func TestHostStreamManifestChecks(t *testing.T) {
	base := strings.Replace(streamsManifest, "%LIMIT%", "0", 1)
	for _, tc := range []struct{ name, from, to, want string }{
		{"content beside the rows", `"s": ["<section><ul class=\"log\"", ">", "</ul>`, `"s": ["<section><ul class=\"log\"", "><li>x</li>", "</ul>`, "are the only content of their container"},
		{"rows without the stream node", `{"t": "stream", "p": ["messages"]},`, `{"t": "send", "event": "Add"},`, "whose start tag ends with its stream node"},
		{"a loop over a stream", `{"t": "rows", "over": ["messages"], "as": "m", "key": ["id"]`, `{"t": "for", "over": ["messages"], "as": "m", "key": ["id"]`, "is a stream, whose rows are the engine's"},
		{"a row without data-vk-row", `"<li data-vk-row=\"", "\"><span>"`, `"<li data-id=\"", "\"><span>"`, "renders its key in data-vk-row"},
		{"a row of two elements", `">x</button></li>"]`, `">x</button></li><li></li>"]`, "a stream row is one element"},
		{"a key not the manifest's", `"as": "m", "key": ["id"]`, `"as": "m", "key": ["text"]`, "keys its rows by id"},
		{"a stream without a key", `"messages": {"kind": "stream", "key": ["id"], "limit": 0}`, `"messages": {"kind": "stream"}`, "names the path of its rows' key"},
		{"a trim without a limit", `"messages": {"kind": "stream", "key": ["id"], "limit": 0}`, `"messages": {"kind": "stream", "key": ["id"], "trim": "end"}`, "a trim is a limit's"},
		{"a presence without a topic", `"online": {"kind": "presence", "topic": {"path": ["room"]}}`, `"online": {"kind": "presence"}`, "names its topic"},
		{"a value reading a stream", `{"t": "v", "p": ["n"], "esc": "text"}
        ]`, `{"t": "v", "p": ["messages"], "esc": "text"}
        ]`, "is a stream"},
	} {
		src := strings.Replace(base, tc.from, tc.to, 1)
		if src == base {
			t.Fatalf("%s: the replacement matched nothing", tc.name)
		}
		_, err := host.DecodeManifest([]byte(src))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

// roomBridge tracks each Room instance as the user its URL's query names,
// and counts the presence diffs it is told of.
func roomBridge() *fnBridge {
	return &fnBridge{
		mount: func(r host.MountRequest) (host.MountResult, error) {
			u, _ := url.Parse(r.URL)
			st := maps.Clone(r.State)
			st["diffs"] = 0
			room := st["room"].(string)
			return host.MountResult{State: st, Subscribe: []string{room}, Track: []host.Track{{Topic: room, Key: u.Query().Get("user"), Meta: map[string]any{"at": r.Session}}}}, nil
		},
		event: func(r host.EventRequest) (host.StateResult, error) {
			return host.StateResult{State: r.State, Untrack: []string{r.State["room"].(string)}}, nil
		},
		info: func(r host.InfoRequest) (host.StateResult, error) {
			st := maps.Clone(r.State)
			if r.Presence != nil {
				st["diffs"] = st["diffs"].(float64) + 1
			}
			return host.StateResult{State: st}, nil
		},
	}
}

// hub delivers what an app publishes to the clients subscribed, as a
// serving engine's broadcast does.
type hub struct {
	mu      sync.Mutex
	queue   []live.Delivery
	clients []*livetest.Client
}

func (h *hub) publish(_ context.Context, topic string, msg any) error {
	h.mu.Lock()
	h.queue = append(h.queue, live.Delivery{Topic: topic, Msg: msg})
	h.mu.Unlock()
	return nil
}

func (h *hub) flush(t *testing.T) {
	t.Helper()
	for {
		h.mu.Lock()
		q := h.queue
		h.queue = nil
		h.mu.Unlock()
		if len(q) == 0 {
			return
		}
		for _, d := range q {
			for _, c := range h.clients {
				if c != nil && slices.Contains(c.S.Topics(), d.Topic) {
					if err := c.Info(d.Topic, d.Msg); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
}

// Two sessions on a room each see both members; one leaving drops it from
// the other's list, which is told of each diff as an info call.
func TestHostPresence(t *testing.T) {
	b := roomBridge()
	app := streamsApp(t, 0, b)
	h := &hub{}
	app.Publish = h.publish

	open := func(user string) *live.Session {
		s, err := app.NewSession(context.Background(), "/room/lobby?user="+user)
		if err != nil {
			t.Fatal(err)
		}
		c, err := livetest.Join(s, 2)
		if err != nil {
			t.Fatal(err)
		}
		h.clients = append(h.clients, c)
		return s
	}
	adaS := open("ada")
	defer adaS.Close()
	h.flush(t)
	bobS := open("bob")
	h.flush(t)
	ada, bob := h.clients[0], h.clients[1]

	if got := ada.Text(".online"); got != "adabob" {
		t.Fatalf("ada sees %q", got)
	}
	if got := bob.Text(".online"); got != "adabob" {
		t.Fatalf("bob sees %q", got)
	}
	if !slices.Contains(ada.S.Topics(), host.PresenceTopic("lobby")) {
		t.Fatalf("ada's topics %q", ada.S.Topics())
	}
	if got := app.Presence().List("lobby"); len(got) != 2 || got[0].Key != "ada" || len(got[0].Metas) != 1 {
		t.Fatalf("the list %+v", got)
	}
	// ada was told of her own join and bob's, bob of his
	if ada.Text(".diffs") != "2" || bob.Text(".diffs") != "1" {
		t.Fatalf("diffs told: ada %s, bob %s", ada.Text(".diffs"), bob.Text(".diffs"))
	}
	last := b.infos[len(b.infos)-1]
	if last.Presence == nil || last.Topic != "lobby" || last.Data != nil || !strings.HasPrefix(js(last.Presence), `{"joins":{"bob":{"metas":[{"at":"`) || !strings.HasSuffix(js(last.Presence), `"leaves":{}}`) {
		t.Fatalf("the last diff told: %+v %s", last, js(last.Presence))
	}

	// bob's page closes: his membership ends with his instance
	bobS.Close()
	h.clients[1] = nil
	h.flush(t)
	if got := ada.Text(".online"); got != "ada" {
		t.Fatalf("after bob left ada sees %q", got)
	}

	// untrack in a result
	if m, err := ada.Event(ui.Event{Target: "c1:Leave", Type: "click"}); err != nil || m.Error != "" {
		t.Fatal(m.Error, err)
	}
	h.flush(t)
	if got := ada.Text(".online"); got != "" {
		t.Fatalf("after untrack ada sees %q", got)
	}
	if got := app.Presence().List("lobby"); len(got) != 0 {
		t.Fatalf("the list after both left %+v", got)
	}
}
