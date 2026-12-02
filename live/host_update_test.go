package live_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// The update call and resubscribing on a result (vuka-lang/web#156): a
// patch to another URL of an instance's route keeps it when its host
// takes update, the URL fields bound again into the state the host is
// given; a host that doesn't mounts afresh, as protocol v0 has it; and a
// result listing topics moves the instance between them.

func hostAppOf(t *testing.T, bs map[string]hosttest.Behavior, wrap func(host.HostBridge) host.HostBridge) (*host.App, *hosttest.Fake) {
	t.Helper()
	f := hosttest.NewFake(bs)
	var b host.HostBridge = f
	if wrap != nil {
		b = wrap(b)
	}
	app, err := host.NewApp(hosttest.App(), b)
	if err != nil {
		t.Fatal(err)
	}
	return app, f
}

func methods(f *hosttest.Fake) string {
	var ms []string
	for _, c := range f.Calls() {
		ms = append(ms, c.Method)
	}
	return strings.Join(ms, ",")
}

// A patch keeps the instance: one update call, the state it had with the
// URL fields bound from the new URL (a parameter the URL drops gone), the
// route's path parameters, the host's new state rendered — no unmount, no
// mount.
func TestHostUpdateOnPatch(t *testing.T) {
	bs := hosttest.Behaviors()
	item := bs["Item"]
	item.Update = func(st map[string]any, url string, params map[string]string) (map[string]any, error) {
		st["seen"] = "updated " + params["id"]
		return st, nil
	}
	bs["Item"] = item
	app, f := hostAppOf(t, bs, nil)
	c := hostClient(t, app, "/items/5?category=books&flag=true")
	session := f.CallsOf("mount")[0].Session
	f.Reset()
	if _, err := c.Patch("/items/6?price=2.5"); err != nil {
		t.Fatal(err)
	}
	if got := methods(f); got != "update" {
		t.Fatalf("calls %s", got)
	}
	u := f.CallsOf("update")[0]
	if u.Session != session || u.Component != "Item" || u.URL != "/items/6?price=2.5" || !reflect.DeepEqual(u.Params, map[string]string{"id": "6"}) {
		t.Fatalf("update: %+v", u)
	}
	// seen and the URL fields as the page left them, bound again: id from
	// the path, price from the query, category and flag gone with theirs
	if js(u.State) != `{"id":6,"price":2.5,"seen":"/items/5?category=books\u0026flag=true"}` {
		t.Fatalf("update's state %s", js(u.State))
	}
	if got := c.HTML(); !strings.Contains(got, `data-id="6"`) || !strings.HasSuffix(got, ">toys</button>  2.5 updated 6</article>") {
		t.Fatalf("got %s", got)
	}
	if h := c.S.HTML(); h != c.HTML() {
		t.Fatalf("the client holds\n%s\nthe session renders\n%s", c.HTML(), h)
	}
	// the instance takes events as before
	f.Reset()
	if err := c.Click(".toys"); err != nil {
		t.Fatal(err)
	}
	if evs := f.CallsOf("event"); len(evs) != 1 || evs[0].Session != session || js(evs[0].State) != `{"id":6,"price":2.5,"seen":"updated 6"}` {
		t.Fatalf("event after the update: %+v", evs)
	}

	// a query-only patch updates too
	f.Reset()
	if _, err := c.Patch("/items/6?category=games"); err != nil {
		t.Fatal(err)
	}
	if u := f.CallsOf("update"); methods(f) != "update" || js(u[0].State) != `{"category":"games","id":6,"seen":"updated 6"}` {
		t.Fatalf("calls %s: %+v", methods(f), u)
	}

	// another route mounts its component, the one left unmounted
	f.Reset()
	if _, err := c.Patch("/"); err != nil {
		t.Fatal(err)
	}
	if got := methods(f); got != "mount,unmount" {
		t.Fatalf("calls %s", got)
	}
}

// A parameter of the new URL that doesn't convert fails the navigation
// before the host is called; an update the host fails fails it too. The
// page is left with nothing mounted, for the browser to load the URL.
func TestHostUpdateErrors(t *testing.T) {
	bs := hosttest.Behaviors()
	item := bs["Item"]
	item.Update = func(st map[string]any, url string, params map[string]string) (map[string]any, error) {
		if params["id"] == "13" {
			return nil, errors.New("unlucky")
		}
		return st, nil
	}
	bs["Item"] = item
	app, f := hostAppOf(t, bs, nil)
	for _, tc := range []struct{ url, want string }{
		{"/items/x", "isn't an int"},
		{"/items/7?flag=maybe", "isn't true or false"},
		{"/items/13", "unlucky"},
	} {
		c := hostClient(t, app, "/items/5")
		f.Reset()
		_, err := c.Patch(tc.url)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v", tc.url, err)
		}
		want := "unmount"
		if tc.want == "unlucky" {
			want = "update,unmount"
		}
		if got := methods(f); got != want {
			t.Fatalf("%s: calls %s", tc.url, got)
		}
	}
}

// A host without update (protocol v0): a patch to another URL of the
// route mounts afresh, the host never asked to update.
func TestHostPatchRemountsWithoutUpdate(t *testing.T) {
	app, f := hostAppOf(t, hosttest.Behaviors(), hosttest.WithoutUpdate)
	if _, ok := app.Bridge.(host.UpdateBridge); ok {
		t.Fatal("WithoutUpdate takes update")
	}
	if rt := app.Route(context.Background(), "/items/6"); rt.Updates != nil {
		t.Fatalf("a route of an app whose host takes no update: %+v", rt.Updates)
	}
	c := hostClient(t, app, "/items/5")
	first := f.CallsOf("mount")[0].Session
	f.Reset()
	if _, err := c.Patch("/items/6"); err != nil {
		t.Fatal(err)
	}
	if got := methods(f); got != "unmount,mount" {
		t.Fatalf("calls %s", got)
	}
	m := f.CallsOf("mount")[0]
	if m.Session == first || js(m.State) != `{"id":6}` || m.URL != "/items/6" {
		t.Fatalf("mount: %+v", m)
	}
	if got := c.HTML(); !strings.Contains(got, `data-id="6"`) || !strings.Contains(got, "/items/6</article>") {
		t.Fatalf("got %s", got)
	}
}

// A result listing topics replaces the instance's: the page leaves those
// it no longer lists and joins the new — an update moving the feed to
// another room, an event, an info — while a result without topics keeps
// them.
func TestHostResubscribe(t *testing.T) {
	bs := hosttest.Behaviors()
	feed := bs["Feed"]
	feed.Mount = func(st map[string]any, _ string) (map[string]any, []string, error) {
		st["items"] = []any{}
		return st, []string{"feed:" + st["room"].(string)}, nil
	}
	feed.Topics = func(st map[string]any) []string {
		if st["room"] == "quiet" {
			return nil // subscribes to nothing
		}
		return []string{"feed:" + st["room"].(string), "all"}
	}
	bs["Feed"] = feed
	app, f := hostAppOf(t, bs, nil)
	c := hostClient(t, app, "/feed/a")
	if got := c.S.Topics(); !reflect.DeepEqual(got, []string{"feed:a"}) {
		t.Fatalf("topics %v", got)
	}
	if _, err := c.Patch("/feed/b"); err != nil {
		t.Fatal(err)
	}
	if got := c.S.Topics(); !reflect.DeepEqual(got, []string{"all", "feed:b"}) {
		t.Fatalf("topics after the update %v", got)
	}
	// the old room's messages no longer reach it; the new room's do
	f.Reset()
	if err := c.Info("feed:a", map[string]any{"op": "add", "id": 1, "text": "old"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Info("feed:b", map[string]any{"op": "add", "id": 2, "text": "new"}); err != nil {
		t.Fatal(err)
	}
	if infos := f.CallsOf("info"); len(infos) != 1 || infos[0].Topic != "feed:b" {
		t.Fatalf("infos %+v", infos)
	}
	if got := c.HTML(); strings.Contains(got, "old") || !strings.Contains(got, "<span>new</span>") {
		t.Fatalf("got %s", got)
	}
	// an info's result lists them too: the same topics change nothing
	if got := c.S.Topics(); !reflect.DeepEqual(got, []string{"all", "feed:b"}) {
		t.Fatalf("topics after the info %v", got)
	}
	// a result listing none leaves every topic
	if _, err := c.Patch("/feed/quiet"); err != nil {
		t.Fatal(err)
	}
	if got := c.S.Topics(); len(got) != 0 {
		t.Fatalf("topics %v", got)
	}

	// a host whose results never list topics keeps the mount's
	bs = hosttest.Behaviors()
	app, _ = hostAppOf(t, bs, nil)
	c = hostClient(t, app, "/feed/a")
	if _, err := c.Patch("/feed/b"); err != nil {
		t.Fatal(err)
	}
	if err := c.Info("feed", map[string]any{"op": "add", "id": 1, "text": "x"}); err != nil {
		t.Fatal(err)
	}
	if got := c.S.Topics(); !reflect.DeepEqual(got, []string{"feed"}) {
		t.Fatalf("topics %v", got)
	}
}

// An event's result moves the counter between topics.
func TestHostResubscribeOnEvent(t *testing.T) {
	bs := hosttest.Behaviors()
	counter := bs["Counter"]
	counter.Topics = func(st map[string]any) []string {
		if tone, _ := st["tone"].(string); tone != "" {
			return []string{"counts", "tone:" + tone}
		}
		return []string{"counts"}
	}
	bs["Counter"] = counter
	app, f := hostAppOf(t, bs, nil)
	c := hostClient(t, app, "/")
	if err := c.Click(".tone"); err != nil {
		t.Fatal(err)
	}
	if got := c.S.Topics(); !reflect.DeepEqual(got, []string{"counts", "tone:warm"}) {
		t.Fatalf("topics %v", got)
	}
	f.Reset()
	if err := c.Info("tone:warm", 4); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); !strings.Contains(got, `<p class="count">4</p>`) {
		t.Fatalf("got %s", got)
	}
}
