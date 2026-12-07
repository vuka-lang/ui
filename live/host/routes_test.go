package host_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

// Routes are named as a Go app's folder routes are: their segments with
// dots, parameters left out unless two paths need them to differ.
func TestDefaultRouteNames(t *testing.T) {
	got := host.DefaultRouteNames([]string{"/", "/orders", "/orders/new", "/orders/{order}", "/orders/{order}/edit", "/api/orders/{order}", "/{slug}", "/rooms/"})
	want := map[string]string{
		"/":                    "index",
		"/orders":              "orders",
		"/orders/new":          "orders.new",
		"/orders/{order}":      "orders.order",
		"/orders/{order}/edit": "orders.edit",
		"/api/orders/{order}":  "api.orders",
		"/{slug}":              "slug",
		"/rooms/":              "rooms",
	}
	for p, n := range want {
		if got[p] != n {
			t.Errorf("%s: %q, want %q", p, got[p], n)
		}
	}
}

// routesApp is a manifest of an orders app whose list page links with ir.
func routesApp(ir string, extra ...string) string {
	routes := `{"path":"/orders","component":"List"},{"path":"/orders/{order}","component":"Show"},{"path":"/","component":"Home","name":"home"}`
	eps := `[{"method":"POST","path":"/orders/{order}","params":{"order":"int"}},{"method":"GET","path":"/api/export"}]`
	if len(extra) > 0 {
		routes += "," + extra[0]
	}
	return `{"v":0,"name":"app","routes":[` + routes + `],"endpoints":` + eps + `,"components":[
		{"name":"List","ir":` + ir + `,"state":{"id":{"kind":"int"},"s":{"kind":"string"},"l":{"kind":"any"},"o":{"kind":"any"},"f":{"kind":"float"}},"events":[]},
		{"name":"Show","ir":{"s":["x"],"d":[]},"state":{"order":{"kind":"int","url":"order"},"tab":{"kind":"string","url":"tab"},"page":{"kind":"int","url":"page"}},"events":[]},
		{"name":"Home","ir":{"s":["h"],"d":[]},"state":{},"events":[]}]}`
}

func linkIR(x string) string {
	return `{"s":["<a","></a>"],"d":[{"t":"attr","name":"href","x":` + x + `}]}`
}

// The check names every route and endpoint, the declared names kept.
func TestRouteNamesChecked(t *testing.T) {
	m, err := host.DecodeManifest([]byte(routesApp(`{"s":["x"],"d":[]}`)))
	if err != nil {
		t.Fatal(err)
	}
	got := m.RouteNames()
	want := map[string]string{"orders": "/orders", "orders.order": "/orders/{order}", "home": "/", "api.export": "/api/export"}
	if len(got) != len(want) {
		t.Errorf("names %v, want %v", got, want)
	}
	for n, p := range want {
		if got[n] != p {
			t.Errorf("%s names %q, want %q", n, got[n], p)
		}
	}
	if m.Endpoints[0].Name != "orders.order" || m.Routes[0].Name != "orders" {
		t.Errorf("the endpoint at a page's path is the page's: %q, %q", m.Endpoints[0].Name, m.Routes[0].Name)
	}
}

// A name two paths have, declared or not, and a name that isn't one, fail
// the manifest.
func TestRouteNameErrors(t *testing.T) {
	empty := `{"s":["x"],"d":[]}`
	for _, tc := range []struct{ extra, want string }{
		{`{"path":"/b","component":"Home","name":"home"}`, `routes[3] (/b): the route name "home" is /'s (routes[2] (/)) too: two routes declare it`},
		{`{"path":"/b","component":"Home","name":"orders"}`, `the route name "orders" is /orders's`},
		{`{"path":"/b","component":"Home","name":"a b"}`, `name "a b": a route's name is a word or words with dots`},
		{`{"path":"/b","component":"Home","name":"x/y"}`, `isn't`},
	} {
		_, err := host.DecodeManifest([]byte(routesApp(empty, tc.extra)))
		if tc.want == "isn't" {
			if err == nil {
				t.Errorf("%s: no error", tc.extra)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\n  got  %v\n  want …%s…", tc.extra, err, tc.want)
		}
	}
}

// A link's name must be a route's, its arguments the path's parameters,
// its query keys those the route's page binds: each failure names the
// closest name or the parameters the path takes.
func TestLinkErrors(t *testing.T) {
	for _, tc := range []struct{ x, want string }{
		{`{"url":"order.order","args":[{"lit":1}]}`, `(attr).x: a link to route "order.order": no route is named so, did you mean orders.order?`},
		{`{"url":"orders.order"}`, `a link to orders.order (/orders/{order}) gives 0 path parameters, and the path takes 1 (order)`},
		{`{"url":"orders","args":[{"lit":1}]}`, `gives 1 path parameters, and the path takes no path parameters`},
		{`{"url":"orders.order","args":[{"lit":1}],"query":{"tabs":{"lit":"x"}}}`, `gives the query key "tabs", and its page binds no field from it (it binds page, tab), did you mean tab?`},
		{`{"url":"orders.order","args":[{"lit":1}],"query":{"order":{"lit":2}}}`, `the query key "order"`},
		{`{"url":"orders","args":[{"sig":["x"]}]}`, `.args[0].sig: a signal is read by the browser`},
		{`{"url":"orders","args":[{"p":["nope"]}]}`, `path nope`},
	} {
		_, err := host.DecodeManifest([]byte(routesApp(linkIR(tc.x))))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\n  got  %v\n  want …%s…", tc.x, err, tc.want)
		}
	}
	for _, tc := range []struct{ x, want string }{
		{`{"url":""}`, `.url: a route's name`},
		{`{"url":"a","args":{}}`, `.args: want a list`},
		{`{"url":"a","query":[]}`, `.query: want an object`},
		{`{"url":"a","path":1}`, `.path: want a bool`},
		{`{"query":{}}`, `query and path are a link's`},
		{`{"url":"a","lit":1}`, `a link is`},
	} {
		_, err := host.DecodeManifest([]byte(routesApp(linkIR(tc.x))))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\n  got  %v\n  want …%s…", tc.x, err, tc.want)
		}
	}
}

// Links render as web.Route writes the same values: path parameters
// escaped, whole numbers as integers, the query sorted with zero values
// left out, the mount prefix in front unless the link is a routePath; a
// value the URL can't hold is "#".
func TestLinkRender(t *testing.T) {
	prev := host.MountPrefix
	t.Cleanup(func() { host.MountPrefix = prev })
	st := `{"id":7,"s":"a b/ç?","l":["x","y"],"o":{"a":1},"f":2.5}`
	for _, tc := range []struct{ x, prefix, want string }{
		{`{"url":"orders"}`, "", `/orders`},
		{`{"url":"home"}`, "", `/`},
		{`{"url":"orders.order","args":[{"p":["id"]}]}`, "", `/orders/7`},
		{`{"url":"orders.order","args":[{"p":["s"]}]}`, "", `/orders/a%20b%2F%C3%A7%3F`},
		{`{"url":"orders.order","args":[{"op":"+","args":[{"p":["id"]},{"lit":1}]}],"query":{"tab":{"p":["s"]},"page":{"lit":2}}}`, "", `/orders/8?page=2&amp;tab=a+b%2F%C3%A7%3F`},
		{`{"url":"orders.order","args":[{"lit":1}],"query":{"tab":{"lit":""},"page":{"lit":0}}}`, "", `/orders/1`},
		{`{"url":"orders.order","args":[{"lit":1}],"query":{"tab":{"p":["l"]}}}`, "", `/orders/1?tab=x&amp;tab=y`},
		{`{"url":"orders.order","args":[{"lit":1}],"query":{"page":{"p":["f"]}}}`, "", `/orders/1?page=2.5`},
		{`{"url":"orders.order","args":[{"p":["id"]}]}`, "/gw", `/gw/orders/7`},
		{`{"url":"orders.order","args":[{"p":["id"]}],"path":true}`, "/gw", `/orders/7`},
		{`{"url":"orders.order","args":[{"p":["f"]}]}`, "", `#`},
		{`{"url":"orders.order","args":[{"p":["o"]}]}`, "", `#`},
		{`{"url":"orders.order","args":[{"lit":null}]}`, "", `#`},
		{`{"url":"orders.order","args":[{"lit":1}],"query":{"tab":{"p":["o"]}}}`, "", `#`},
	} {
		prefix := tc.prefix
		host.MountPrefix = func(context.Context) string { return prefix }
		m, err := host.DecodeManifest([]byte(routesApp(linkIR(tc.x))))
		if err != nil {
			t.Errorf("%s: %v", tc.x, err)
			continue
		}
		tr, err := host.Render(m.Components[0].IR, state(t, st), "")
		if err != nil {
			t.Errorf("%s: %v", tc.x, err)
			continue
		}
		if got, want := html(tr), `<a href="`+tc.want+`"></a>`; got != want {
			t.Errorf("%s under %q:\n  got  %s\n  want %s", tc.x, tc.prefix, got, want)
		}
	}
}

// A link holds as a hole between tags, as an operand and in a browser
// binding's expression, which the server resolves before the browser
// sees it.
func TestLinkPlaces(t *testing.T) {
	ir := `{"s":["<p>","</p><a href=\"","\">x</a><b>","</b>"],"d":[
		{"t":"expr","x":{"url":"orders.order","args":[{"p":["id"]}]},"esc":"text"},
		{"t":"cat","parts":[{"op":"+","args":[{"url":"orders"},{"lit":"#top"}]}]},
		{"t":"bind","x":{"op":"+","args":[{"url":"orders"},{"lit":"!"}]}}]}`
	m, err := host.DecodeManifest([]byte(routesApp(ir)))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := host.Render(m.Components[0].IR, state(t, `{"id":3}`), "c1")
	if err != nil {
		t.Fatal(err)
	}
	got := html(tr)
	for _, want := range []string{`<p>/orders/3</p>`, `<a href="/orders#top">`, `/orders!</vk-t>`, `&#34;/orders&#34;`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s: no %s", got, want)
		}
	}
}

// A link marshals back to the IR it was.
func TestLinkRoundTrip(t *testing.T) {
	src := linkIR(`{"url":"orders.order","args":[{"p":["id"]}],"query":{"tab":{"lit":"x"},"page":{"lit":2}},"path":true}`)
	tr := decode(t, src)
	out, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"x":{"url":"orders.order","args":[{"p":["id"]}],"query":{"page":{"lit":2},"tab":{"lit":"x"}},"path":true}`; !strings.Contains(string(out), want) {
		t.Errorf("%s: no %s", out, want)
	}
	again, _ := json.Marshal(decode(t, string(out)))
	if string(out) != string(again) {
		t.Fatalf("round trip:\n%s\n%s", out, again)
	}
}

// LinkURL is the URL for JSON values; a whole float is an integer.
func TestLinkURL(t *testing.T) {
	for _, tc := range []struct {
		pat  string
		args []any
		q    map[string]any
		want string
	}{
		{"/u/{id}/edit", []any{float64(1234567)}, nil, "/u/1234567/edit"},
		{"/u/{id}", []any{"x y"}, map[string]any{"b": true, "a": false, "n": nil, "l": []any{}, "z": []any{1.0, "q", true}}, "/u/x%20y?b=true&z=1&z=q&z=true"},
		{"/", nil, map[string]any{"q": "a&b=c"}, "/?q=a%26b%3Dc"},
	} {
		got, err := host.LinkURL(tc.pat, tc.args, tc.q)
		if err != nil || got != tc.want {
			t.Errorf("%s %v %v: %q %v, want %q", tc.pat, tc.args, tc.q, got, err, tc.want)
		}
	}
	for _, args := range [][]any{{}, {1.5}, {true}, {nil}, {1.0, 2.0}} {
		if got, err := host.LinkURL("/u/{id}", args, nil); err == nil {
			t.Errorf("%v: %q, want an error", args, got)
		}
	}
}

func externalApp(ir, external string) string {
	return strings.Replace(routesApp(ir), `"routes":`, `"external":`+external+`,"routes":`, 1)
}

// An external route is a link target: named, its parameters counted, its
// path written as a route's.
func TestExternalRoutes(t *testing.T) {
	prev := host.MountPrefix
	t.Cleanup(func() { host.MountPrefix = prev })
	host.MountPrefix = func(context.Context) string { return "" }
	ext := `[{"name":"login","path":"/login"},{"name":"users.show","path":"/users/{user}"}]`
	for _, tc := range []struct{ x, want string }{
		{`{"url":"login"}`, `/login`},
		{`{"url":"users.show","args":[{"lit":"a b"}]}`, `/users/a%20b`},
		{`{"url":"orders"}`, `/orders`},
	} {
		m, err := host.DecodeManifest([]byte(externalApp(linkIR(tc.x), ext)))
		if err != nil {
			t.Errorf("%s: %v", tc.x, err)
			continue
		}
		tr, err := host.Render(m.Components[0].IR, state(t, `{"id":1}`), "")
		if err != nil {
			t.Fatal(err)
		}
		if got, want := html(tr), `<a href="`+tc.want+`"></a>`; got != want {
			t.Errorf("%s: got %s want %s", tc.x, got, want)
		}
	}
	if got := mustNames(t, externalApp(linkIR(`{"url":"login"}`), ext))["login"]; got != "/login" {
		t.Errorf("RouteNames login = %q", got)
	}
}

func mustNames(t *testing.T, src string) map[string]string {
	t.Helper()
	m, err := host.DecodeManifest([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return m.RouteNames()
}

func TestExternalRouteErrors(t *testing.T) {
	for _, tc := range []struct{ ir, ext, want string }{
		{`{"url":"nope"}`, `[{"name":"login","path":"/login"}]`, `no route is named so`},
		{`{"url":"users.show"}`, `[{"name":"users.show","path":"/users/{user}"}]`, `takes 1 (user)`},
		{`{"url":"login"}`, `[{"name":"orders","path":"/o"}]`, `can't take a name`},
		{`{"url":"login"}`, `[{"name":"a b","path":"/o"}]`, `a route's name is a word`},
		{`{"url":"login"}`, `[{"name":"login","path":"login"}]`, `doesn't start with /`},
	} {
		_, err := host.DecodeManifest([]byte(externalApp(linkIR(tc.ir), tc.ext)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s with %s: err %v, want %q", tc.ir, tc.ext, err, tc.want)
		}
	}
}
