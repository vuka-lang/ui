package live_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// The ctx built-in (vuka-lang/web#217): a tree reads the signed-in visitor
// as {ctx.user.name}, tests a sign-in with if ctx.user and a perm with
// ctx.can("perm") — the operation "can", matched as the identity cap's
// gates match — from the value the engine gives (host.CtxValue), with no
// host call.

const ctxManifest = `{"v":0,"name":"app",
  "routes":[{"path":"/","component":"C","cache":{"ttl":5}}],
  "components":[{"name":"C","ir":{"s":["<main>","","","</main>"],"d":[
    {"t":"if","c":["ctx","user"],"then":{"s":["<p class=\"who\">","</p>"],"d":[{"t":"v","p":["ctx","user","name"],"esc":"text"}]},"else":{"s":["<a href=\"/login\">sign in</a>"],"d":[]}},
    {"t":"if","c":{"op":"can","args":[{"lit":"orders.read"}]},"then":{"s":["<b>orders</b>"],"d":[]},"else":null},
    {"t":"if","c":{"op":"can","args":[{"p":["perm"]}]},"then":{"s":["<i>by field</i>"],"d":[]},"else":null}]},
  "state":{"perm":{"kind":"string"}},"events":[],"key":{"const":""}}]}`

func ctxClient(t *testing.T, u *host.User, perm string) (*host.App, string) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(ctxManifest))
	if err != nil {
		t.Fatal(err)
	}
	fake := hosttest.NewFake(map[string]hosttest.Behavior{"C": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			return map[string]any{"perm": perm}, nil, nil
		},
	}})
	app, err := host.NewApp(m, fake)
	if err != nil {
		t.Fatal(err)
	}
	p := newProcs(map[string]func() any{host.CtxName: func() any { return host.CtxValue(u) }})
	c := contextClient(t, app, p)
	if _, _, ok := live.BroadcastKeyOf(c.S); ok {
		t.Fatal("a page reading ctx has a broadcast key: it shares renders across visitors")
	}
	return app, c.HTML()
}

func TestHostCtx(t *testing.T) {
	for _, tc := range []struct {
		name       string
		user       *host.User
		perm       string
		want, nope []string
	}{
		{"anonymous", nil, "orders.read", []string{`<a href="/login">sign in</a>`}, []string{"who", "<b>orders</b>", "by field"}},
		{"signed in, no perms", &host.User{ID: "8", Record: map[string]any{"name": "Bob"}}, "x", []string{`<p class="who">Bob</p>`}, []string{"sign in", "<b>orders</b>", "by field"}},
		{"a perm", &host.User{ID: "7", Perms: []string{"orders.read"}, Record: map[string]any{"name": "Ann"}}, "orders.write", []string{`<p class="who">Ann</p>`, "<b>orders</b>"}, []string{"by field"}},
		{"a wildcard", &host.User{ID: "7", Perms: []string{"orders.*"}, Record: map[string]any{"name": "Ann"}}, "orders.write", []string{"<b>orders</b>", "<i>by field</i>"}, nil},
		{"everything", &host.User{ID: "1", Perms: []string{"*"}}, "anything", []string{`<p class="who"></p>`, "<b>orders</b>", "<i>by field</i>"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, html := ctxClient(t, tc.user, tc.perm)
			for _, w := range tc.want {
				if !strings.Contains(html, w) {
					t.Errorf("no %s in %s", w, html)
				}
			}
			for _, n := range tc.nope {
				if strings.Contains(html, n) {
					t.Errorf("%s in %s", n, html)
				}
			}
		})
	}
}

// CtxValue: the record's members with its id, a user with no record its
// id alone, the perms beside it; an anonymous visitor's user is null.
func TestCtxValue(t *testing.T) {
	if v := host.CtxValue(nil); v["user"] != nil {
		t.Fatalf("anonymous: %v", v)
	}
	v := host.CtxValue(&host.User{ID: "7", Perms: []string{"a"}, Record: map[string]any{"name": "Ann"}})
	if u := v["user"].(map[string]any); u["id"] != "7" || u["name"] != "Ann" {
		t.Fatalf("user %v", v)
	}
	v = host.CtxValue(&host.User{ID: "7", Record: map[string]any{"id": 7}})
	if u := v["user"].(map[string]any); u["id"] != float64(7) {
		t.Fatalf("the record's own id: %v", v)
	}
	if u := host.CtxValue(&host.User{ID: "9"})["user"].(map[string]any); u["id"] != "9" || len(u) != 1 {
		t.Fatalf("no record: %v", u)
	}
}

// The page reading ctx is cached per visitor: ctx is personal, though the
// other built-ins aren't. So is a page whose only read is a can.
func TestCtxCachedPerVisitor(t *testing.T) {
	m, err := host.DecodeManifest([]byte(ctxManifest))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.PersonalVars(m.Routes[0]), ","); got != "ctx" || !m.CachedPerVisitor(m.Routes[0]) {
		t.Fatalf("personal %q, per visitor %v", got, m.CachedPerVisitor(m.Routes[0]))
	}
	canOnly := `{"v":0,"name":"app","routes":[{"path":"/","component":"C","cache":{"ttl":5}}],
	  "components":[{"name":"C","ir":{"s":["<p>","</p>"],"d":[{"t":"if","c":{"op":"can","args":[{"lit":"x"}]},"then":{"s":["y"],"d":[]},"else":null}]},"state":{},"events":[]}]}`
	if m, err = host.DecodeManifest([]byte(canOnly)); err != nil {
		t.Fatal(err)
	}
	if !m.CachedPerVisitor(m.Routes[0]) {
		t.Fatal("a page reading ctx.can alone isn't cached per visitor")
	}
}

// ctx is reserved: no state field, loop's item or variable of the host's
// takes its name; a read names its one field, user; can takes one string
// and is the server's alone, never a signal binding's.
func TestCtxManifestErrors(t *testing.T) {
	page := func(ir, state, extra string) string {
		return `{"v":0,"name":"app","routes":[{"path":"/","component":"C"}]` + extra + `,"components":[{"name":"C","ir":` + ir + `,"state":` + state + `,"events":[]}]}`
	}
	p := `{"s":["<p>","</p>"],"d":[{"t":"v","p":["n"],"esc":"text"}]}`
	for _, c := range []struct{ name, m, want string }{
		{"state field", page(p, `{"ctx":{"kind":"string"},"n":{"kind":"int"}}`, ""), "state.ctx: ctx is the engine's template built-in"},
		{"loop item", page(`{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["n"],"as":"ctx","tree":{"s":["<li></li>"],"d":[]}}]}`, `{"n":{"kind":"any"}}`, ""), "no loop's item takes its name"},
		{"variable", page(p, `{"n":{"kind":"int"}}`, `,"context":[{"name":"ctx"}]`), "ctx is a built-in variable"},
		{"member", page(`{"s":["<p>","</p>"],"d":[{"t":"v","p":["ctx","perms"],"esc":"text"}]}`, `{}`, ""), `has no field "perms"`},
		{"near member", page(`{"s":["<p>","</p>"],"d":[{"t":"v","p":["ctx","usr","name"],"esc":"text"}]}`, `{}`, ""), "user"},
		{"whole", page(`{"s":["<p>","</p>"],"d":[{"t":"v","p":["ctx"],"esc":"text"}]}`, `{}`, ""), "ctx is read by its members"},
		{"operands", page(`{"s":["<p>","</p>"],"d":[{"t":"expr","x":{"op":"can","args":[]},"esc":"text"}]}`, `{}`, ""), "can takes a perm, or an ability and a record"},
		{"signal", page(`{"s":["<p>","</p>"],"d":[{"t":"bind","x":{"op":"can","args":[{"lit":"x"}]}}]}`, `{"on":{"kind":"signal","initial":false}}`, ""), "ctx.can is the server's"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := host.DecodeManifest([]byte(c.m))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want an error holding %q", err, c.want)
			}
		})
	}

}
