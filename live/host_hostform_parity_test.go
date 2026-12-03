package live_test

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/forms"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
	"github.com/vuka-lang/vuka/v2"
)

// Account is the Go form hosttest.JoinManifest's signup declares (its
// type renamed: the package has a Signup): the same
// fields, tags and choices, as a Go page writes them.
type Account struct {
	Name     string `label:"Full name" validate:"max=80"`
	Email    string `input:"email" validate:"email"`
	Plan     string `input:"radio"`
	Country  string
	City     string              `depends:"Country"`
	Nickname vuka.Option[string] `help:"What we call you"`
	Agree    bool                `label:"I accept the terms" validate:"required" msg:"required=Accept the terms to continue"`
}

func (s *Account) PlanChoices() []ui.Option {
	return []ui.Option{{Value: "free", Label: "Free"}, {Value: "pro", Label: "Pro"}}
}

func (s *Account) CountryChoices() []ui.Option {
	return []ui.Option{{Value: "tz", Label: "Tanzania"}, {Value: "ke", Label: "Kenya"}}
}

func (s *Account) CityChoices() []ui.Option {
	var out []ui.Option
	for _, c := range hosttest.JoinCities[s.Country] {
		out = append(out, ui.Option{Value: c.Value, Label: c.Label})
	}
	return out
}

// goJoin is the Go page hosttest.JoinManifest's Join mirrors: the form,
// then the number of accounts.
type goJoin struct {
	ui.Live
	Form  ui.FormFor[Account]
	Count int
}

func (p *goJoin) Save(_ context.Context, s Account) error {
	if s.Email == "taken@example.com" {
		return forms.Error{Path: "email", Key: "That email address is already registered"}
	}
	p.Count++
	return nil
}

func (p *goJoin) Render() ui.Node {
	return ui.El("main", []ui.Attr{{Name: "class", Value: "join"}},
		ui.Form{For: ui.For(&p.Form), OnSubmit: p.Save, SubmitLabel: "Join"},
		ui.El("p", []ui.Attr{{Name: "class", Value: "count"}}, ui.Text(strconv.Itoa(p.Count))))
}

// joinParity is JoinManifest without its Edit and Discard buttons: the
// markup goJoin renders.
const joinParity = `{"v": 0, "name": "accounts", "routes": [{"path": "/join", "component": "Join"}], "components": [{"name": "Join",
  "ir": {"s": ["<main class=\"join\">", "<p class=\"count\">", "</p></main>"], "d": [
    {"t": "kit", "component": "ui.Form", "props": {"for": {"p": ["signup"]}, "onSubmit": {"event": "save"}, "submitLabel": {"lit": "Join"}}},
    {"t": "v", "p": ["count"], "esc": "text"}]},
  "state": {"count": {"kind": "int"}, "signup": ` + "%SIGNUP%" + `}, "events": ["save"]}]}`

// idemRe is what differs by nature: a render's idempotency key, and where
// the root's instance id sits among its attributes (a host root writes it
// first).
var idemRe = regexp.MustCompile(`name="_vk_idem" value="[^"]*"| data-vk-id="c1"`)

// TestHostFormParity: a representative form behaves identically on a Go
// page and a host page — the same HTML, byte for byte, after the same
// visitor's steps: a field used and left wrong, an empty submit, an
// unticked checkbox, a dependent choice, a handler's field error, a
// success that empties the form.
func TestHostFormParity(t *testing.T) {
	m := hosttest.JoinApp()
	decl := strings.Replace(js(m.Components[0].State["signup"]), `"type":"Signup"`, `"type":"Account"`, 1)
	hm, err := host.DecodeManifest([]byte(regexp.MustCompile(`%SIGNUP%`).ReplaceAllLiteralString(joinParity, decl)))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(hm, hosttest.NewFake(hosttest.JoinBehaviors()))
	if err != nil {
		t.Fatal(err)
	}
	hc := hostClient(t, app, "/join")
	s := live.NewSession(context.Background(), func(context.Context) ui.Node {
		return &ui.ComponentNode{Site: "join", Props: &goJoin{}, Routed: true}
	})
	t.Cleanup(s.Close)
	gc, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	same := func(step string) {
		t.Helper()
		g, h := idemRe.ReplaceAllString(gc.HTML(), ""), idemRe.ReplaceAllString(hc.HTML(), "")
		if g != h {
			t.Fatalf("%s:\ngo   %s\nhost %s", step, g, h)
		}
	}
	same("first render")
	for _, step := range []struct {
		name, typ string
		vals      map[string][]string
	}{
		{"a used field left wrong", "focusout", map[string][]string{"email": {"bad"}, "_vk_used": {"email"}}},
		{"an empty submit", "submit", map[string][]string{"_vk_seq": {"2"}}},
		{"an unticked checkbox", "submit", joinValues("agree", "\x00")},
		{"a country chosen", "change", map[string][]string{"country": {"tz"}, "_vk_used": {"country"}}},
		{"a city of another country", "change", map[string][]string{"country": {"ke"}, "city": {"dar"}, "_vk_used": {"country,city"}}},
		{"a handler's field error", "submit", joinValues("email", "taken@example.com")},
		{"a success", "submit", joinValues()},
	} {
		for _, c := range []*livetest.Client{gc, hc} {
			fireForm(t, c, step.typ, step.vals)
		}
		same(step.name)
	}
}
