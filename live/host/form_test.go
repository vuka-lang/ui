package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

// A manifest's form fields and the kit nodes rendering them are checked
// as the compiler would check a Go form's: what is wrong is named.
func TestManifestFormsRefused(t *testing.T) {
	const signup = `"signup": {"kind": "form", "form": {"type": "Signup", "fields": [{"name": "email", "kind": "string", "validate": "email"}]}}`
	form := func(props string) string {
		return `{"s": ["<main>", "</main>"], "d": [{"t": "kit", "component": "ui.Form", "props": {` + props + `}}]}`
	}
	field := func(path string) string {
		return `{"s": ["<main>", "</main>"], "d": [{"t": "kit", "component": "ui.Field", "props": {"for": {"p": [` + path + `]}}}]}`
	}
	for _, c := range []struct{ ir, state, want string }{
		{form(`"for": {"p": ["signup"]}, "onSubmit": {"event": "save"}`), `"signup": {"kind": "form"}`, "declares its form"},
		{form(`"for": {"p": ["signup"]}`), `"signup": {"kind": "string", "form": {"type": "S", "fields": [{"name": "a", "kind": "string"}]}}`, "form declares a form field's form"},
		{form(`"for": {"p": ["signup"]}`), `"signup": {"kind": "form", "url": "q", "form": {"type": "S", "fields": [{"name": "a", "kind": "string"}]}}`, "has its form alone"},
		{form(`"for": {"p": ["signup"]}`), `"signup": {"kind": "form", "form": {"type": "S", "fields": [{"name": "a", "kind": "decimal"}]}}`, `kind "decimal"`},
		{form(`"for": {"p": ["signup"]}`), `"signup": {"kind": "form", "form": {"type": "S", "fields": [{"name": "a", "kind": "string", "validate": "requird"}]}}`, "requird"},
		{form(`"onSubmit": {"event": "save"}`), signup, "for={signup}"},
		{form(`"for": {"p": ["count"]}`), signup + `, "count": {"kind": "int"}`, "isn't a form field"},
		{form(`"for": {"p": ["signup", "email"]}`), signup, "<ui.Form> takes the form"},
		{form(`"for": {"lit": "signup"}`), signup, "names a form field of the state"},
		{field(`"signup"`), signup, "takes a field of a form"},
		{field(`"signup", "emial"`), signup, `has no field "emial", did you mean email?`},
	} {
		m := `{"v": 0, "name": "app", "routes": [], "components": [{"name": "Join", "ir": ` + c.ir + `, "state": {` + c.state + `}, "events": ["save"]}]}`
		_, err := host.DecodeManifest([]byte(m))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s / %s:\n%v\nwant %q", c.ir, c.state, err, c.want)
		}
	}
}

// The forms config: ui.Config's switches and a catalogue by language.
func TestManifestFormsConfig(t *testing.T) {
	m, err := host.DecodeManifest([]byte(`{"v": 0, "name": "app", "routes": [], "components": [],
		"forms": {"mark_required": true, "messages": {"sw": {"validate.required": "Weka {label}"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	cfg := m.UIConfig()
	if !cfg.MarkRequired || cfg.Messages == nil {
		t.Fatalf("config %+v", cfg)
	}
	if _, err := host.DecodeManifest([]byte(`{"v": 0, "name": "app", "routes": [], "components": [], "forms": {"messages": {"sw": {"x": ""}}}}`)); err == nil {
		t.Fatal("an empty message taken")
	}
	if _, err := host.DecodeManifest([]byte(`{"v": 0, "name": "app", "routes": [], "components": [], "forms": {"nope": true}}`)); err == nil {
		t.Fatal("an unknown member taken")
	}
}

// A live component keeps forms and uploads of its own, as a page does.
func TestEmbeddedComponentTakesFormsAndUploads(t *testing.T) {
	const m = `{"v": 0, "name": "app", "routes": [{"path": "/", "component": "Home"}], "components": [
	  {"name": "Home", "ir": {"s": ["<main>", "</main>"], "d": [{"t": "call", "component": "Memo", "args": {}}]}},
	  {"name": "Memo", "embedded": true, "events": ["keep"],
	   "state": {"note": {"kind": "form", "form": {"type": "Note", "fields": [{"name": "title", "kind": "string"}]}},
	             "file": {"kind": "upload", "accept": "image/*"}},
	   "ir": {"s": ["<section>", "", "</section>"], "d": [{"t": "kit", "component": "ui.Form", "props": {"for": {"p": ["note"]}, "onSubmit": {"event": "keep"}}}, {"t": "upload", "field": "file"}]}}]}`
	if _, err := host.DecodeManifest([]byte(m)); err != nil {
		t.Fatal(err)
	}
}
