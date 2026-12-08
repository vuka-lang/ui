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

// A control outside its form belongs to it by the form's id, and a choice
// field's fieldset carries its state and its legend its label.
func TestHostFormBoundAndFieldGroup(t *testing.T) {
	const m = `{"v": 0, "name": "own", "routes": [{"path": "/own", "component": "Own"}], "components": [{"name": "Own",
	  "ir": {"s": ["<main>", "<footer>", "</footer></main>"], "d": [
	    {"t": "kit", "component": "ui.FormElement", "props": {"for": {"p": ["login"]}, "onSubmit": {"event": "save"}},
	     "children": {"s": ["", ""], "d": [{"t": "kit", "component": "ui.FormFieldGroup", "props": {"for": {"p": ["login", "plan"]}, "class": {"lit": "group"}},
	       "children": {"s": ["", "", ""], "d": [
	         {"t": "kit", "component": "ui.FormLegend", "props": {"for": {"p": ["login", "plan"]}}},
	         {"t": "kit", "component": "ui.Choices", "props": {"for": {"p": ["login", "plan"]}}}]}}]}},
	    {"t": "kit", "component": "ui.FormBound", "props": {"for": {"p": ["login"]}, "class": {"lit": "go"}},
	     "children": {"s": ["Save"], "d": []}}]},
	  "state": {"login": {"kind": "form", "form": {"type": "Login", "fields": [
	    {"name": "plan", "kind": "string", "choices": [{"value": "free", "label": "Free"}, {"value": "pro", "label": "Pro"}]}]}}},
	  "events": ["save"]}]}`
	hm, err := host.DecodeManifest([]byte(m))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(hm, hosttest.NewFake(map[string]hosttest.Behavior{"Own": {}}))
	if err != nil {
		t.Fatal(err)
	}
	html := hostClient(t, app, "/own").HTML()
	mustHave(t, html, "bound and grouped",
		`<button form="login" class="go">Save</button>`,
		`<fieldset data-vk-name="plan" class="group">`,
		`<legend>Plan</legend>`,
		`<div class="vk-choices"`)
}

// A group of fields (a Go form's struct field) is a fieldset with its
// legend, its fields the form's own.
func TestHostFormGroup(t *testing.T) {
	const m = `{"v": 0, "name": "own", "routes": [{"path": "/own", "component": "Own"}], "components": [{"name": "Own",
	  "ir": {"s": ["<main>", "</main>"], "d": [
	    {"t": "kit", "component": "ui.FormElement", "props": {"for": {"p": ["login"]}, "onSubmit": {"event": "save"}},
	     "children": {"s": ["", ""], "d": [{"t": "kit", "component": "ui.FormFieldGroup", "props": {"for": {"p": ["login", "Address"]}, "class": {"lit": "grp"}}}]}}]},
	  "state": {"login": {"kind": "form", "form": {"type": "Login", "fields": [
	    {"name": "Address_Street", "kind": "string", "label": "Street", "group": "Address", "group_label": "Delivery address"},
	    {"name": "Address_City", "kind": "string", "label": "City", "group": "Address"}]}}},
	  "events": ["save"]}]}`
	hm, err := host.DecodeManifest([]byte(m))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(hm, hosttest.NewFake(map[string]hosttest.Behavior{"Own": {}}))
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/own")
	mustHave(t, c.HTML(), "a group", `<fieldset class="grp"><legend class="vk-fieldset__legend">Delivery address</legend>`, `name="Address_Street"`, `>Street</label>`, `name="Address_City"`)
	fireForm(t, c, "submit", url.Values{"Address_Street": {"Main"}})
	mustHave(t, c.HTML(), "a group's field is required as any", `City`)
}
