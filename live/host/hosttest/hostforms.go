package hosttest

import (
	"context"
	"fmt"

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

// CheckManifest is the manifest of the test app with a form the host
// checks: Check at /check renders its form login (an email checked by the
// host once its rules pass, a password, and the form's own check) with
// <ui.Form for={login} onSubmit={save}/>.
const CheckManifest = `{
  "v": 0,
  "name": "checks",
  "routes": [{"path": "/check", "component": "Check"}],
  "components": [{
    "name": "Check",
    "ir": {
      "s": ["<main>", "<p class=\"count\">", "</p></main>"],
      "d": [
        {"t": "kit", "component": "ui.Form", "props": {"for": {"p": ["login"]}, "onSubmit": {"event": "save"}}},
        {"t": "v", "p": ["count"], "esc": "text"}
      ]
    },
    "state": {
      "count": {"kind": "int"},
      "login": {"kind": "form", "form": {"type": "Login", "clean": true, "fields": [
        {"name": "email", "kind": "string", "validate": "email", "clean": true},
        {"name": "password", "kind": "string", "widget": "password"}
      ]}}
    },
    "events": ["save"]
  }]
}`

// CheckApp is the decoded CheckManifest.
func CheckApp() *host.Manifest {
	m, err := host.DecodeManifest([]byte(CheckManifest))
	if err != nil {
		panic(err)
	}
	return m
}

// CheckBehaviors are CheckManifest's component as its host runs it: the
// email's check refuses taken@example.com, and, while the visitor types,
// passes without asking the outside world; the form's check refuses a
// password equal to the email, at the password, and the word "admin" for
// both, in the form's summary. save counts a login.
func CheckBehaviors() map[string]Behavior {
	return map[string]Behavior{"Check": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["count"] = 0
			return st, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"save": func(st map[string]any, _ []any) (map[string]any, error) {
				n, _ := st["count"].(float64)
				st["count"] = n + 1
				return st, nil
			},
		},
		Clean: func(_ map[string]any, form, field string, values map[string]any, live bool) (map[string][]string, error) {
			email, _ := values["email"].(string)
			password, _ := values["password"].(string)
			switch field {
			case "email":
				if !live && email == "taken@example.com" {
					return map[string][]string{"email": {"That email address is already registered"}}, nil
				}
			case "":
				switch {
				case password != "" && password == email:
					return map[string][]string{"password": {"Choose a password that isn't your email"}}, nil
				case password == "admin":
					return map[string][]string{"": {"The word admin is no password"}}, nil
				}
			}
			return nil, nil
		},
	}}
}

var _ host.CleanBridge = (*Fake)(nil)

// Clean answers the clean call with the behavior's Clean.
func (f *Fake) Clean(_ context.Context, req host.CleanRequest) (host.CleanResult, error) {
	f.record(Call{Method: "clean", Component: req.Component, Session: req.Session, State: copyState(req.State), Event: req.Form + "." + req.Field, Data: req.Values})
	b, err := f.behavior(req.Component)
	if err != nil {
		return host.CleanResult{}, err
	}
	if b.Clean == nil {
		return host.CleanResult{}, &host.Error{Code: "unknown_method", Message: "no clean for " + req.Form + "." + req.Field}
	}
	errs, err := b.Clean(copyState(req.State), req.Form, req.Field, req.Values, req.Live)
	if err != nil {
		return host.CleanResult{}, &host.Error{Code: "handler_failed", Message: err.Error()}
	}
	return host.CleanResult{Errors: errs}, nil
}

// OwnMarkupManifest is the manifest of the test app whose form lays itself
// out: Own at /own renders its form login with <form for={login}
// onSubmit={save} class="stack">, a label, the error, the control, a
// select and a textarea of fields, and the summary where the markup puts
// it.
const OwnMarkupManifest = `{
  "v": 0,
  "name": "own",
  "routes": [{"path": "/own", "component": "Own"}],
  "components": [{
    "name": "Own",
    "ir": {
      "s": ["<main>", "</main>"],
      "d": [
        {"t": "kit", "component": "ui.FormElement",
         "props": {"for": {"p": ["login"]}, "onSubmit": {"event": "save"}, "class": {"lit": "stack"}},
         "attrs": [{"name": "aria-label", "value": {"lit": "Log in"}}],
         "children": {"s": ["", "", "", "<div class=\"sum\">", "</div>", "", "", "<button>Go</button>"],
          "d": [
            {"t": "kit", "component": "ui.FormLabel", "props": {"for": {"p": ["login", "email"]}}},
            {"t": "kit", "component": "ui.Error", "props": {"for": {"p": ["login", "email"]}}},
            {"t": "kit", "component": "ui.FormControl", "props": {"for": {"p": ["login", "email"]}, "class": {"lit": "input"}}},
            {"t": "kit", "component": "ui.Summary", "props": {}},
            {"t": "kit", "component": "ui.FormControl", "props": {"for": {"p": ["login", "plan"]}, "tag": {"lit": "select"}}},
            {"t": "kit", "component": "ui.FormControl", "props": {"for": {"p": ["login", "note"]}, "tag": {"lit": "textarea"}, "class": {"lit": "area"}}},
            {"t": "kit", "component": "ui.Choices", "props": {"for": {"p": ["login", "plan"]}}}
          ]}}
      ]
    },
    "state": {
      "login": {"kind": "form", "form": {"type": "Login", "fields": [
        {"name": "email", "kind": "string", "validate": "email"},
        {"name": "plan", "kind": "string", "choices": [{"value": "free", "label": "Free"}, {"value": "pro", "label": "Pro"}]},
        {"name": "note", "kind": "string", "optional": true}
      ]}}
    },
    "events": ["save"]
  }]
}`

// OwnMarkupApp is the decoded OwnMarkupManifest.
func OwnMarkupApp() *host.Manifest {
	m, err := host.DecodeManifest([]byte(OwnMarkupManifest))
	if err != nil {
		panic(err)
	}
	return m
}

// FileManifest is the manifest of the test app with a file field in a
// form: Photo at /photo renders its form photo — a caption and an avatar
// (text files up to 1 KiB) — with <ui.Form for={photo} onSubmit={save}/>
// and the text the last save read.
const FileManifest = `{
  "v": 0,
  "name": "photos",
  "routes": [{"path": "/photo", "component": "Photo"}],
  "components": [{
    "name": "Photo",
    "ir": {
      "s": ["<main>", "<p class=\"saved\">", "</p></main>"],
      "d": [
        {"t": "kit", "component": "ui.Form", "props": {"for": {"p": ["photo"]}, "onSubmit": {"event": "save"}}},
        {"t": "v", "p": ["saved"], "esc": "text"}
      ]
    },
    "state": {
      "saved": {"kind": "string"},
      "photo": {"kind": "form", "form": {"type": "Photo", "fields": [
        {"name": "caption", "kind": "string", "optional": true},
        {"name": "avatar", "kind": "file", "accept": "text/plain", "max_size": 1024, "validate": "required"}
      ]}}
    },
    "events": ["save"]
  }]
}`

// FileApp is the decoded FileManifest.
func FileApp() *host.Manifest {
	m, err := host.DecodeManifest([]byte(FileManifest))
	if err != nil {
		panic(err)
	}
	return m
}

// FileBehaviors are FileManifest's component as its host runs it: save
// reads the avatar the submit's argument names, in chunks of 4 bytes, and
// keeps its name, its text and its size.
func FileBehaviors() map[string]Behavior {
	return map[string]Behavior{"Photo": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["saved"] = ""
			return st, nil, nil
		},
		Uploads: map[string]func(map[string]any, []any, Files) (map[string]any, error){
			"save": func(st map[string]any, args []any, fs Files) (map[string]any, error) {
				vals, _ := args[0].(map[string]any)
				file, _ := vals["avatar"].(map[string]any)
				ref, _ := file["ref"].(string)
				b, err := fs.ReadAll(host.UploadEntry{Ref: ref}, 4)
				if err != nil {
					return nil, err
				}
				st["saved"] = fmt.Sprintf("%s=%s (%v bytes)", file["name"], b, file["size"])
				return st, nil
			},
		},
	}}
}

// RowsManifest is the manifest of the test app with a formset: Order at
// /order renders its form order — a customer and its lines, each a product
// and a quantity of at least 1, one line at least, five at most — with
// <ui.Form for={order} onSubmit={save}> holding <ui.FormRows
// for={order.lines}> and the row's fields; save keeps the lines it was
// given in saved.
const RowsManifest = `{
  "v": 0,
  "name": "orders",
  "routes": [{"path": "/order", "component": "Order"}],
  "components": [{
    "name": "Order",
    "ir": {
      "s": ["<main>", "<p class=\"saved\">", "</p></main>"],
      "d": [
        {"t": "kit", "component": "ui.Form", "props": {"for": {"p": ["order"]}, "onSubmit": {"event": "save"}},
         "children": {"s": ["", "<button>Order</button>"], "d": [
           {"t": "kit", "component": "ui.FormRows", "props": {"for": {"p": ["order", "lines"]}, "addLabel": {"lit": "Add line"}, "row": {"tree": {"s": ["", "", ""], "d": [
             {"t": "kit", "component": "ui.Field", "props": {"for": {"p": ["r", "product"]}}},
             {"t": "kit", "component": "ui.Field", "props": {"for": {"p": ["r", "quantity"]}}}]}, "let": "r"}}}]}},
        {"t": "v", "p": ["saved"], "esc": "text"}
      ]
    },
    "state": {
      "saved": {"kind": "string"},
      "order": {"kind": "form", "form": {"type": "Order", "fields": [
        {"name": "customer", "kind": "string"},
        {"name": "lines", "kind": "rows", "min": 1, "max": 5, "rows": [
          {"name": "product", "kind": "string", "choices": [{"value": "mug", "label": "Mug"}, {"value": "cap", "label": "Cap"}]},
          {"name": "quantity", "kind": "int", "validate": "min=1"}]}]}}
    },
    "events": ["save"]
  }]
}`

// RowsApp is the decoded RowsManifest.
func RowsApp() *host.Manifest {
	m, err := host.DecodeManifest([]byte(RowsManifest))
	if err != nil {
		panic(err)
	}
	return m
}

// RowsBehaviors are RowsManifest's component as its host runs it: mount
// starts the order with one line of a mug; save keeps the lines as
// "product×quantity".
func RowsBehaviors() map[string]Behavior {
	return map[string]Behavior{"Order": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["saved"] = ""
			st["order"] = map[string]any{"values": map[string]any{"customer": "", "lines": []any{map[string]any{"product": "mug", "quantity": 2.0}}}}
			return st, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"save": func(st map[string]any, args []any) (map[string]any, error) {
				vals, _ := args[0].(map[string]any)
				lines, _ := vals["lines"].([]any)
				out := ""
				for _, l := range lines {
					m, _ := l.(map[string]any)
					out += fmt.Sprintf("%v×%v;", m["product"], m["quantity"])
				}
				st["saved"] = out
				return st, nil
			},
		},
	}}
}
