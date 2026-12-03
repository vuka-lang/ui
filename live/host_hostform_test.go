package live_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// Host forms (#165): a form field of a host component is a Go form — the
// same binding, checks, messages, markup and state — its submit the
// host's event, its choices the host's choices call.

func joinClient(t *testing.T) (*livetest.Client, *hosttest.Fake) {
	t.Helper()
	f := hosttest.NewFake(hosttest.JoinBehaviors())
	app, err := host.NewApp(hosttest.JoinApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	return hostClient(t, app, "/join"), f
}

// joinValues are a filled-in Join form, as the browser sends it; extra
// pairs replace them ("" drops one, as an unticked checkbox is absent).
func joinValues(extra ...string) url.Values {
	v := url.Values{"name": {"Ann"}, "email": {"ann@example.com"}, "plan": {"free"}, "country": {"tz"}, "city": {"dar"}, "nickname": {""}, "agree": {"true"}}
	for i := 0; i+1 < len(extra); i += 2 {
		if extra[i+1] == "\x00" {
			v.Del(extra[i])
			continue
		}
		v.Set(extra[i], extra[i+1])
	}
	return v
}

func fireForm(t *testing.T, c *livetest.Client, typ string, v url.Values) {
	t.Helper()
	if err := c.Fire("form", ui.Event{Type: typ, Form: v}); err != nil {
		t.Fatal(err)
	}
}

func mustHave(t *testing.T, html, what string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(html, w) {
			t.Fatalf("%s: missing %s\nin %s", what, w, html)
		}
	}
}

func mustLack(t *testing.T, html, what string, nots ...string) {
	t.Helper()
	for _, w := range nots {
		if strings.Contains(html, w) {
			t.Fatalf("%s: has %s\nin %s", what, w, html)
		}
	}
}

func TestHostFormRenders(t *testing.T) {
	c, f := joinClient(t)
	mustHave(t, c.HTML(), "first render",
		`<form class="vk-form" method="post" id="signup" novalidate data-vk-form="signup" data-vk-submit="prevent"`,
		`<input type="hidden" name="_vk_form" value="signup">`,
		`<label class="vk-field__label" for="signup-name">Full name</label><input class="vk-input" name="name" id="signup-name" type="text" value="" autocomplete="name" aria-required="true">`,
		`<input class="vk-input" name="email" id="signup-email" type="email" value="" autocomplete="email" aria-required="true">`,
		`<input class="vk-check__box" id="signup-plan" value="free" name="plan" type="radio"><label class="vk-check__label" for="signup-plan">Free</label>`,
		`<option value="tz">Tanzania</option>`,
		`Nickname<span class="vk-field__marker"> (optional)</span>`,
		`<div class="vk-field__help" id="signup-nickname-hint">What we call you</div>`,
		`<input class="vk-check__box" name="agree" id="signup-agree" type="checkbox" value="true" aria-required="true"><label class="vk-check__label" for="signup-agree">I accept the terms</label>`,
		`<span class="vk-btn__label">Join</span>`,
		`<p class="count">0</p><p class="dirty">false</p>`)
	m := f.CallsOf("mount")
	if len(m) != 1 || js(m[0].State["signup"]) != `{"changed":[],"dirty":false,"errors":{},"saved":false,"submitted":false,"touched":[],"valid":true,"values":{"agree":false,"city":"","country":"","email":"","name":"","nickname":null,"plan":""}}` {
		t.Fatalf("mount's state %s", js(m))
	}
}

// What a change and a submit show, decided on the server as a Go form's
// are: a used field's error as the visitor leaves it, an empty required
// field's only on submit, and a submit failing a rule never calls the
// host.
func TestHostFormChecks(t *testing.T) {
	c, f := joinClient(t)

	// leaving the email with "bad" in it: its error, and no host call
	fireForm(t, c, "focusout", url.Values{"email": {"bad"}, "_vk_used": {"email"}})
	html := c.HTML()
	mustHave(t, html, "a used field", `Enter an email address in the correct format, like name@example.com`, `aria-invalid="true"`)
	mustLack(t, html, "a used field", `Enter full name`, `vk-summary__list`)
	if n := len(f.CallsOf("event")); n != 0 {
		t.Fatalf("a change called the host %d times", n)
	}

	// the template reads the form's state: dirty, changed, touched, errors
	mustHave(t, html, "dirty", `<p class="dirty">true</p>`)

	// submitting it empty: every error and the summary, the host not called
	fireForm(t, c, "submit", url.Values{"_vk_seq": {"2"}})
	html = c.HTML()
	mustHave(t, html, "an empty submit", `There is a problem`, `Enter full name`, `Select plan`, `Accept the terms to continue`)
	if n := len(f.CallsOf("event")); n != 0 {
		t.Fatalf("an invalid submit called the host %d times", n)
	}

	// an unticked checkbox is false: absent from the post, it is still
	// required, and the other fields' values pass
	fireForm(t, c, "submit", joinValues("agree", "\x00"))
	html = c.HTML()
	mustHave(t, html, "unticked", `Accept the terms to continue`)
	mustLack(t, html, "unticked", `Enter full name`)
	if n := len(f.CallsOf("event")); n != 0 {
		t.Fatalf("an unticked required checkbox called the host %d times", n)
	}

	// a value no choice has is refused, as a Go form refuses it
	fireForm(t, c, "submit", joinValues("plan", "gold"))
	mustHave(t, c.HTML(), "a stray choice", `Select plan from the list`)
}

// The submit: the host gets the checked values; its field errors show as
// a Go handler's SetError, the state as it was; on success the form
// empties and the host's state is taken.
func TestHostFormSubmit(t *testing.T) {
	c, f := joinClient(t)

	fireForm(t, c, "submit", joinValues("email", "taken@example.com"))
	html := c.HTML()
	mustHave(t, html, "a taken email", `There is a problem`, `<a href="#signup-email">That email address is already registered</a>`,
		`id="signup-email-error"`, `value="taken@example.com"`, `<p class="count">0</p>`)
	ev := f.CallsOf("event")
	if len(ev) != 1 || js(ev[0].Args) != `[{"agree":true,"city":"dar","country":"tz","email":"taken@example.com","name":"Ann","nickname":null,"plan":"free"}]` {
		t.Fatalf("event %s", js(ev))
	}

	fireForm(t, c, "submit", joinValues("nickname", "annie"))
	html = c.HTML()
	mustLack(t, html, "a successful submit", `vk-summary__list`, `already registered`, `value="ann@example.com"`, `value="annie"`)
	mustHave(t, html, "a successful submit", `<p class="count">1</p>`, `data-vk-gen=`, `<p class="dirty">false</p>`)
	ev = f.CallsOf("event")
	if len(ev) != 2 || js(ev[1].Args[0].(map[string]any)["nickname"]) != `"annie"` {
		t.Fatalf("event %s", js(ev))
	}
}

// The host's Load and Reset: the values a record's, every control taking
// them (the gen bumps), dirty measured from them; a reset puts them back.
func TestHostFormLoadReset(t *testing.T) {
	c, _ := joinClient(t)
	if err := c.Fire(".edit", ui.Event{Type: "click"}); err != nil {
		t.Fatal(err)
	}
	html := c.HTML()
	mustHave(t, html, "loaded", `data-vk-gen="1"`, `value="ann@example.com"`, `<option value="nairobi" selected>Nairobi</option>`, `value="annie"`,
		`id="signup-agree" type="checkbox" value="true" checked`, `<p class="dirty">false</p>`)

	fireForm(t, c, "input", joinValues("name", "Bea", "country", "ke", "city", "nairobi", "plan", "pro", "nickname", "annie"))
	mustHave(t, c.HTML(), "changed", `<p class="dirty">true</p>`, `value="Bea"`)

	if err := c.Fire(".discard", ui.Event{Type: "click"}); err != nil {
		t.Fatal(err)
	}
	html = c.HTML()
	mustHave(t, html, "reset", `data-vk-gen="2"`, `value="Ann"`, `<p class="dirty">false</p>`)
}

// A field whose choices follow another's asks the host for them, with the
// form's values; a city no longer offered is cleared as the visitor
// changes the country, as a Go form's <Field>Choices does.
func TestHostFormChoices(t *testing.T) {
	c, f := joinClient(t)
	fireForm(t, c, "change", url.Values{"country": {"tz"}, "_vk_used": {"country"}})
	mustHave(t, c.HTML(), "tz", `<option value="dar">Dar es Salaam</option>`, `<option value="arusha">Arusha</option>`)
	fireForm(t, c, "change", url.Values{"country": {"tz"}, "city": {"arusha"}, "_vk_used": {"country,city"}})
	fireForm(t, c, "change", url.Values{"country": {"ke"}, "city": {"arusha"}, "_vk_used": {"country,city"}})
	html := c.HTML()
	mustHave(t, html, "ke", `<option value="nairobi">Nairobi</option>`)
	mustLack(t, html, "ke", `Arusha`, `<option value="arusha" selected>`)
	calls := f.CallsOf("choices")
	if len(calls) == 0 || calls[0].Event != "signup.city" {
		t.Fatalf("choices calls %s", js(calls))
	}
	last := calls[len(calls)-1].Data.(map[string]any)
	if last["country"] != "ke" {
		t.Fatalf("the last choices call's values %s", js(last))
	}
}
