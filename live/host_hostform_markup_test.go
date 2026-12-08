package live_test

import (
	"context"
	"net/url"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// A form lays itself out with the kit's form tags: the <form for>
// element with its own attributes, a field's label, error and control,
// the summary where the markup puts it.
func TestHostFormOwnMarkup(t *testing.T) {
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Own": {}})
	app, err := host.NewApp(hosttest.OwnMarkupApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	_ = context.Background
	c := hostClient(t, app, "/own")
	html := c.HTML()
	mustHave(t, html, "the element",
		`<form class="stack" method="post" id="login" novalidate data-vk-form="login"`,
		`aria-label="Log in"`,
		`<label for="login-email">Email</label>`,
		`<input name="email" id="login-email" type="email"`,
		`class="input"`,
		`<select name="plan" id="login-plan"`,
		`<option value="pro">Pro</option>`,
		`<textarea name="note" id="login-note" class="area"`,
		`<div class="vk-choices"`,
		`<div id="login-summary-slot" hidden></div>`)
	mustLack(t, html, "the element", `class="vk-form"`, `vk-field__label`)
	fireForm(t, c, "submit", url.Values{"email": {"bad"}, "plan": {"free"}})
	html = c.HTML()
	mustHave(t, html, "an error", `Enter an email address in the correct format`, `There is a problem`, `aria-invalid="true"`)
}
