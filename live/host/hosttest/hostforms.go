package hosttest

import (
	"context"

	"github.com/vuka-lang/ui/v2/live/host"
)

// JoinManifest is the manifest of the test app with a host form (#165),
// as a host would send it: Join at /join renders its form field signup —
// a register-style form: a name, an email, a plan of two, a country and
// a city whose choices the host gives for the country, a nickname that
// may stay empty and the terms to accept — with <ui.Form for={signup}
// onSubmit={save} submitLabel="Join"/>, then the number of accounts,
// whether the form is dirty, and an Edit (loads a record) and a Discard
// (resets the form) button.
const JoinManifest = `{
  "v": 0,
  "name": "accounts",
  "routes": [{"path": "/join", "component": "Join"}],
  "components": [{
    "name": "Join",
    "ir": {
      "s": ["<main class=\"join\">", "<p class=\"count\">", "</p><p class=\"dirty\">", "</p><button class=\"edit\"", ">Edit</button><button class=\"discard\"", ">Discard</button></main>"],
      "d": [
        {"t": "kit", "component": "ui.Form", "props": {"for": {"p": ["signup"]}, "onSubmit": {"event": "save"}, "submitLabel": {"lit": "Join"}}},
        {"t": "v", "p": ["count"], "esc": "text"},
        {"t": "v", "p": ["signup", "dirty"], "esc": "text"},
        {"t": "send", "event": "edit", "on": "click", "args": []},
        {"t": "send", "event": "discard", "on": "click", "args": []}
      ]
    },
    "state": {
      "count": {"kind": "int"},
      "signup": {"kind": "form", "form": {"type": "Signup", "fields": [
        {"name": "name", "kind": "string", "label": "Full name", "validate": "max=80"},
        {"name": "email", "kind": "string", "widget": "email", "validate": "email"},
        {"name": "plan", "kind": "string", "widget": "radio", "choices": [{"value": "free", "label": "Free"}, {"value": "pro", "label": "Pro"}]},
        {"name": "country", "kind": "string", "choices": [{"value": "tz", "label": "Tanzania"}, {"value": "ke", "label": "Kenya"}]},
        {"name": "city", "kind": "string", "choices_call": true, "depends": ["country"]},
        {"name": "nickname", "kind": "string", "optional": true, "help": "What we call you"},
        {"name": "agree", "kind": "bool", "label": "I accept the terms", "validate": "required", "msg": {"required": "Accept the terms to continue"}}
      ]}}
    },
    "events": ["save", "edit", "discard"]
  }]
}`

// JoinApp is the decoded JoinManifest.
func JoinApp() *host.Manifest {
	m, err := host.DecodeManifest([]byte(JoinManifest))
	if err != nil {
		panic(err)
	}
	return m
}

// JoinCities are the cities the Join host gives a country's city field.
var JoinCities = map[string][]host.FormChoice{
	"tz": {{Value: "dar", Label: "Dar es Salaam"}, {Value: "arusha", Label: "Arusha"}},
	"ke": {{Value: "nairobi", Label: "Nairobi"}},
}

// JoinBehaviors are JoinManifest's component as its host runs it: save
// counts an account for the submitted values, and answers "That email
// address is already registered" for taken@example.com; the city's
// choices are JoinCities' for the form's country.
func JoinBehaviors() map[string]Behavior {
	return map[string]Behavior{"Join": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["count"] = 0
			return st, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"save": func(st map[string]any, args []any) (map[string]any, error) {
				vals, _ := args[0].(map[string]any)
				if vals["email"] == "taken@example.com" {
					return st, &Invalid{Errors: map[string][]string{"email": {"That email address is already registered"}}}
				}
				n, _ := st["count"].(float64)
				st["count"] = n + 1
				return st, nil
			},
			"edit": func(st map[string]any, _ []any) (map[string]any, error) {
				st["signup"] = map[string]any{"op": "load", "values": map[string]any{"name": "Ann", "email": "ann@example.com", "plan": "pro",
					"country": "ke", "city": "nairobi", "nickname": "annie", "agree": true}}
				return st, nil
			},
			"discard": func(st map[string]any, _ []any) (map[string]any, error) {
				f, _ := st["signup"].(map[string]any)
				f["op"] = "reset"
				return st, nil
			},
		},
		Choices: func(_ map[string]any, form, field string, values map[string]any) ([]host.FormChoice, error) {
			c, _ := values["country"].(string)
			return JoinCities[c], nil
		},
	}}
}

var _ host.ChoicesBridge = (*Fake)(nil)

// Choices answers the choices call with the behavior's Choices.
func (f *Fake) Choices(_ context.Context, req host.ChoicesRequest) (host.ChoicesResult, error) {
	f.record(Call{Method: "choices", Component: req.Component, Session: req.Session, State: copyState(req.State), Event: req.Form + "." + req.Field, Data: req.Values})
	b, err := f.behavior(req.Component)
	if err != nil {
		return host.ChoicesResult{}, err
	}
	if b.Choices == nil {
		return host.ChoicesResult{}, &host.Error{Code: "unknown_method", Message: "no choices for " + req.Form + "." + req.Field}
	}
	cs, err := b.Choices(copyState(req.State), req.Form, req.Field, req.Values)
	if err != nil {
		return host.ChoicesResult{}, &host.Error{Code: "handler_failed", Message: err.Error()}
	}
	if cs == nil {
		cs = []host.FormChoice{}
	}
	return host.ChoicesResult{Choices: cs}, nil
}
