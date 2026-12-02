package hosttest

import (
	"slices"
	"strings"

	"github.com/vuka-lang/ui/v2/live/host"
)

// Invalid is an event handler's field errors (vuka-lang/ui#164), as an SDK
// raises them: by the submitted field's name, "" for the form's own. A
// Behavior's event returning one answers the event with them and the
// state it was given — whatever the handler changed is dropped.
type Invalid struct {
	Errors map[string][]string
}

func (e *Invalid) Error() string {
	keys := make([]string, 0, len(e.Errors))
	for k := range e.Errors {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	b.WriteString("invalid:")
	for _, k := range keys {
		b.WriteString(" " + k + "=" + strings.Join(e.Errors[k], "; "))
	}
	return b.String()
}

func invalid(state map[string]any, inv *Invalid) host.StateResult {
	return host.StateResult{State: copyState(state), Errors: inv.Errors}
}

// FormManifest is the manifest of the test app with a form, as a host
// would send it: Register at /register, a form submitting Save with an
// email field (with an id of its own and a label) and a name field (with
// none), then the number of accounts.
const FormManifest = `{
  "v": 0,
  "name": "accounts",
  "routes": [{"path": "/register", "component": "Register"}],
  "components": [{
    "name": "Register",
    "ir": {
      "s": [
        "<section class=\"register\"><form class=\"stack\"",
        "><label for=\"email\">Email</label><input type=\"email\" name=\"email\" id=\"email\" class=\"input\"/><label>Name <input name=\"name\"></label><input type=\"hidden\" name=\"plan\" value=\"free\"/><button>Create account</button></form><p class=\"count\">",
        "</p></section>"
      ],
      "d": [
        {"t": "submit", "event": "Save", "on": "submit"},
        {"t": "v", "p": ["count"], "esc": "text"}
      ]
    },
    "state": {"emails": {"kind": "any"}, "count": {"kind": "int"}},
    "events": ["Save"]
  }]
}`

// FormApp is the decoded FormManifest.
func FormApp() *host.Manifest {
	m, err := host.DecodeManifest([]byte(FormManifest))
	if err != nil {
		panic(err)
	}
	return m
}

// FormBehaviors are FormManifest's components as its host runs them.
// Register mounts with taken@example.com registered; Save adds the
// submitted email, and answers field errors — after counting the attempt,
// which the errors drop — for an email left empty ("Enter your email
// address") or registered already ("That email address is already
// registered", and the form's "Please fix the form"), and for a name of
// "!" (a field's error with no "!" control: "Use letters in your name"
// on "nickname").
func FormBehaviors() map[string]Behavior {
	return map[string]Behavior{"Register": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["emails"], st["count"] = []any{"taken@example.com"}, 1
			return st, nil, nil
		},
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Save": func(st map[string]any, args []any) (map[string]any, error) {
				var f map[string]any
				if len(args) > 0 {
					f, _ = args[0].(map[string]any)
				}
				email, _ := f["email"].(string)
				name, _ := f["name"].(string)
				st["count"] = Num(st["count"]) + 100 // an attempt the errors drop
				emails, _ := st["emails"].([]any)
				switch {
				case email == "":
					return st, &Invalid{Errors: map[string][]string{"email": {"Enter your email address"}}}
				case slices.Contains(emails, any(email)):
					return st, &Invalid{Errors: map[string][]string{"email": {"That email address is already registered", "a second message"}, "": {"Please fix the form"}}}
				case name == "!":
					return st, &Invalid{Errors: map[string][]string{"nickname": {"Use letters in your name"}}}
				}
				st["emails"] = append(emails, email)
				st["count"] = len(emails) + 1
				return st, nil
			},
		},
	}}
}
