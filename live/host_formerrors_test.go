package live_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// Field errors a host's handler returns (#164): a submit answered with
// errors shows them on its form's fields and in the error summary, as a
// Go struct form shows a handler's SetError and Fail; the instance keeps
// its state; the next successful submit clears them.

func formClient(t *testing.T) (*livetest.Client, *hosttest.Fake) {
	t.Helper()
	f := hosttest.NewFake(hosttest.FormBehaviors())
	app, err := host.NewApp(hosttest.FormApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	return hostClient(t, app, "/register"), f
}

func submitRegister(t *testing.T, c *livetest.Client, email, name string) {
	t.Helper()
	if err := c.Fire("form", ui.Event{Type: "submit", Form: url.Values{"email": {email}, "name": {name}, "plan": {"free"}, "_vk_seq": {"1"}}}); err != nil {
		t.Fatal(err)
	}
}

const registerForm = `<form class="stack" data-vk-on-submit="c1:Save">` +
	`<label for="email">Email</label><input type="email" name="email" id="email" class="input"/>` +
	`<label>Name <input name="name"></label><input type="hidden" name="plan" value="free"/><button>Create account</button></form>`

func TestHostFormErrors(t *testing.T) {
	c, f := formClient(t)
	clean := `<section data-vk-id="c1" class="register">` + registerForm + `<p class="count">1</p></section>`
	if got := c.HTML(); got != clean {
		t.Fatalf("first render\ngot  %s\nwant %s", got, clean)
	}

	// a duplicate email: the field's first message before its control,
	// the control invalid and described by it, the summary at the top of
	// the form — the form's own message first — and the state unchanged
	submitRegister(t, c, "taken@example.com", "Ann")
	want := `<section data-vk-id="c1" class="register"><form class="stack" data-vk-on-submit="c1:Save" data-vk-form="register-save">` +
		`<div class="vk-summary" id="register-save-summary" tabindex="-1" autofocus data-vk-summary><div role="alert"><h2 class="vk-summary__title">There is a problem</h2>` +
		`<ul class="vk-summary__list"><li>Please fix the form</li><li><a href="#email">That email address is already registered</a></li></ul></div></div>` +
		`<label for="email">Email</label>` +
		`<p class="vk-field__error" id="email-error" data-vk-error="That email address is already registered"><span class="vk-sr-only">Error:</span> That email address is already registered</p>` +
		`<input type="email" name="email" id="email" class="input" aria-invalid="true" aria-describedby="email-error"/>` +
		`<label>Name <input name="name"></label><input type="hidden" name="plan" value="free"/><button>Create account</button></form><p class="count">1</p></section>`
	if got := c.HTML(); got != want {
		t.Fatalf("after a duplicate\ngot  %s\nwant %s", got, want)
	}
	if ev := f.CallsOf("event"); len(ev) != 1 || js(ev[0].Args) != `[{"email":"taken@example.com","name":"Ann","plan":"free"}]` {
		t.Fatalf("event: %+v", ev)
	}

	// the errors stay through other renders; an empty email replaces them:
	// the name field, with no id, gets one from the form's identity
	submitRegister(t, c, "", "Ann")
	got := c.HTML()
	if !strings.Contains(got, `<li><a href="#email">Enter your email address</a></li>`) || strings.Contains(got, "Please fix") || strings.Contains(got, "already registered") {
		t.Fatalf("after an empty email\n%s", got)
	}
	if !strings.Contains(got, `<p class="count">1</p>`) {
		t.Fatalf("an invalid submit changed the state\n%s", got)
	}

	// a field with no control of its own shows in the summary, unlinked
	submitRegister(t, c, "new@example.com", "!")
	got = c.HTML()
	if !strings.Contains(got, `<ul class="vk-summary__list"><li>Use letters in your name</li></ul>`) || strings.Contains(got, "aria-invalid") || strings.Contains(got, "vk-field__error") {
		t.Fatalf("a field without a control\n%s", got)
	}

	// a corrected submit: the errors go, data-vk-form with them, and the
	// handler's state is taken
	submitRegister(t, c, "new@example.com", "Ann")
	done := `<section data-vk-id="c1" class="register">` + registerForm + `<p class="count">2</p></section>`
	if got := c.HTML(); got != done {
		t.Fatalf("after a corrected submit\ngot  %s\nwant %s", got, done)
	}
}

// The name field's error, with no id written: the control gets one from
// the form's identity, and the summary links to it.
func TestHostFormErrorsGivenID(t *testing.T) {
	f := hosttest.NewFake(hosttest.FormBehaviors())
	b := f.Behaviors["Register"]
	b.Events["Save"] = func(st map[string]any, _ []any) (map[string]any, error) {
		return st, &hosttest.Invalid{Errors: map[string][]string{"name": {"Enter your name"}}}
	}
	app, err := host.NewApp(hosttest.FormApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/register")
	submitRegister(t, c, "a@example.com", "")
	got := c.HTML()
	for _, w := range []string{
		`<li><a href="#register-save-name">Enter your name</a></li>`,
		`<label>Name <p class="vk-field__error" id="register-save-name-error" data-vk-error="Enter your name"><span class="vk-sr-only">Error:</span> Enter your name</p>` +
			`<input name="name" id="register-save-name" aria-invalid="true" aria-describedby="register-save-name-error"></label>`,
	} {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %s\nin %s", w, got)
		}
	}
}

// A reset button of a form showing errors (the runtime sends it as a
// submit with the intent reset) clears them without calling the host.
func TestHostFormErrorsReset(t *testing.T) {
	c, f := formClient(t)
	submitRegister(t, c, "taken@example.com", "Ann")
	f.Reset()
	if err := c.Fire("form", ui.Event{Type: "submit", Form: url.Values{"email": {"x"}, ui.FormIntentField: {"reset"}}}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.Calls()); n != 0 {
		t.Fatalf("a reset called the host: %+v", f.Calls())
	}
	if got := c.HTML(); strings.Contains(got, "vk-summary") || strings.Contains(got, "data-vk-form") {
		t.Fatalf("after a reset\n%s", got)
	}
}

// Field errors only answer a form's submit: a click's, or an info's,
// fail the call, the state kept.
func TestHostFormErrorsNotASubmit(t *testing.T) {
	f := hosttest.NewFake(hosttest.FormBehaviors())
	app, err := host.NewApp(hosttest.FormApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	s, err := app.NewSession(context.Background(), "/register")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.Event(ui.Event{Target: "c1:Save", Type: "click", Form: nil})
	if err == nil && m.Error == "" {
		t.Fatalf("a click answered with field errors: %+v", m)
	}
	if msg := m.Error + errString(err); !strings.Contains(msg, "answer a form") {
		t.Fatalf("not the field-errors failure: %q", msg)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
