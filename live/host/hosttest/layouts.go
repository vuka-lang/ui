package hosttest

import (
	"net/url"
	"strings"

	"github.com/vuka-lang/ui/v2/live/host"
)

// LayoutManifest is the manifest of the test app with layouts and
// guards, as a host would send it:
//
//   - layout site, the document's shell: a header reading the page's
//     title, the page in <main>, a footer reading its count when it has
//     one; layout panel, a section around the page, reading nothing;
//   - Dash at / in site and panel, and at /bare in none: a count an event
//     increments, which site's footer reads too;
//   - Account at /accounts/{id} in site, behind guards signed_in and
//     owner: signed_in passes a URL with a user query parameter and
//     redirects any other to /login?next=…; owner passes id 7, answers
//     not_found for 404 and refuses any other with forbidden;
//   - Admin at /admin in site and panel, behind guard admin, which passes
//     ?user=admin and refuses any other;
//   - Login at /login in site.
const LayoutManifest = `{
  "v": 0,
  "name": "shop",
  "layouts": [
    {"name": "site", "ir": {
      "s": ["<div class=\"site\"><header><h1>", "</h1></header><main>", "</main>", "</div>"],
      "d": [
        {"t": "v", "p": ["title"], "esc": "text"},
        {"t": "slot"},
        {"t": "if", "c": ["count"],
         "then": {"s": ["<footer>count ", "</footer>"], "d": [{"t": "v", "p": ["count"], "esc": "text"}]},
         "else": null}
      ]
    }},
    {"name": "panel", "ir": {
      "s": ["<section class=\"panel\">", "</section>"],
      "d": [{"t": "slot"}]
    }}
  ],
  "routes": [
    {"path": "/", "component": "Dash", "layouts": ["site", "panel"]},
    {"path": "/bare", "component": "Dash"},
    {"path": "/accounts/{id}", "component": "Account", "layouts": ["site"], "guards": ["signed_in", "owner"]},
    {"path": "/admin", "component": "Admin", "layouts": ["site", "panel"], "guards": ["admin"]},
    {"path": "/login", "component": "Login", "layouts": ["site"]}
  ],
  "components": [
    {
      "name": "Dash",
      "ir": {
        "s": ["<p class=\"dash\">", "<button class=\"inc\"", ">+</button></p>"],
        "d": [
          {"t": "v", "p": ["count"], "esc": "text"},
          {"t": "send", "event": "Inc"}
        ]
      },
      "state": {"title": {"kind": "string"}, "count": {"kind": "int"}},
      "events": ["Inc"]
    },
    {
      "name": "Account",
      "ir": {"s": ["<p class=\"account\">account ", "</p>"], "d": [{"t": "v", "p": ["id"], "esc": "text"}]},
      "state": {"title": {"kind": "string"}, "count": {"kind": "int"}, "id": {"kind": "int", "url": "id"}},
      "events": []
    },
    {
      "name": "Admin",
      "ir": {"s": ["<p class=\"admin\">admin</p>"], "d": []},
      "state": {"title": {"kind": "string"}, "count": {"kind": "int"}},
      "events": []
    },
    {
      "name": "Login",
      "ir": {"s": ["<p class=\"login\">sign in</p>"], "d": []},
      "state": {"title": {"kind": "string"}, "count": {"kind": "int"}},
      "events": []
    }
  ]
}`

// LayoutApp is the decoded LayoutManifest.
func LayoutApp() *host.Manifest {
	m, err := host.DecodeManifest([]byte(LayoutManifest))
	if err != nil {
		panic(err)
	}
	return m
}

// LayoutBehaviors are LayoutManifest's components as its host runs them:
// each mounts with its title, Dash with its count, 0, too.
func LayoutBehaviors() map[string]Behavior {
	titled := func(title string) Behavior {
		return Behavior{Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["title"] = title
			return st, nil, nil
		}}
	}
	dash := titled("Dashboard")
	dash.Mount = func(st map[string]any, _ string) (map[string]any, []string, error) {
		st["title"], st["count"] = "Dashboard", 0
		return st, nil, nil
	}
	dash.Events = map[string]func(map[string]any, []any) (map[string]any, error){
		"Inc": func(st map[string]any, _ []any) (map[string]any, error) {
			st["count"] = Num(st["count"]) + 1
			return st, nil
		},
	}
	return map[string]Behavior{"Dash": dash, "Account": titled("Account"), "Admin": titled("Admin"), "Login": titled("Sign in")}
}

// LayoutGuards are LayoutManifest's guards as its host runs them.
func LayoutGuards() map[string]GuardFunc {
	user := func(req host.GuardRequest) string {
		u, _ := url.Parse(req.URL)
		return u.Query().Get("user")
	}
	return map[string]GuardFunc{
		"signed_in": func(req host.GuardRequest) (host.GuardResult, error) {
			if user(req) != "" {
				return host.GuardResult{OK: true}, nil
			}
			return host.GuardResult{Redirect: "/login?next=" + url.QueryEscape(req.URL)}, nil
		},
		"owner": func(req host.GuardRequest) (host.GuardResult, error) {
			switch Num(req.State["id"]) {
			case 7:
				return host.GuardResult{OK: true}, nil
			case 404:
				return host.GuardResult{Error: &host.Error{Code: "not_found", Message: "no such account"}}, nil
			}
			return host.GuardResult{Error: &host.Error{Code: "forbidden", Message: "not your account"}}, nil
		},
		"admin": func(req host.GuardRequest) (host.GuardResult, error) {
			if strings.EqualFold(user(req), "admin") {
				return host.GuardResult{OK: true}, nil
			}
			return host.GuardResult{Error: &host.Error{Code: "forbidden"}}, nil
		},
	}
}
