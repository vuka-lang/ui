package host_test

import (
	"strings"
	"testing"
)

const dialogTemplate = `{"name":"components.Dialog","params":[{"name":"ID","kind":"any"}],"children":false,
	"ir":{"s":["<dialog","","><h2","></h2></dialog>"],"d":[
		{"t":"attr","name":"id","x":{"p":["ID"]},"omit":true},
		{"t":"attr","name":"aria-labelledby","x":{"op":"suffix","args":[{"p":["ID"]},{"lit":"title"}]},"omit":true},
		{"t":"attr","name":"id","x":{"op":"suffix","args":[{"p":["ID"]},{"lit":"title"}]},"omit":true}]}}`

func TestAutoIDs(t *testing.T) {
	ir := `{"s":["<main>","","</main>"],"d":[
		{"t":"for","over":["items"],"as":"it","key":["id"],"tree":{"s":["",""],"d":[
			{"t":"call","component":"components.Dialog","args":{"ID":{"op":"autoid","args":[{"lit":"site1"}]}},"children":null}]}},
		{"t":"call","component":"components.Dialog","args":{"ID":{"lit":"confirm"}},"children":null}]}`
	m := templatesManifest(ir, `[`+dialogTemplate+`]`)
	st := `{"title":"T","items":[{"id":1},{"id":2}]}`
	a, b := html(renderPage(t, m, st)), html(renderPage(t, m, st))
	if a != b {
		t.Fatalf("an id changes between renders:\n%s\n%s", a, b)
	}
	if !strings.Contains(a, `<dialog id="confirm" aria-labelledby="confirm-title"><h2 id="confirm-title">`) {
		t.Fatalf("a set id wins and names its parts: %s", a)
	}
	parts := strings.Split(a, "<dialog id=\"vk-")
	if len(parts) != 3 {
		t.Fatalf("two generated ids: %s", a)
	}
	id := func(p string) string { return p[:strings.Index(p, `"`)] }
	if id(parts[1]) == id(parts[2]) || !strings.Contains(parts[1], `aria-labelledby="vk-`+id(parts[1])+`-title"`) {
		t.Fatalf("ids are unique and carry their parts: %s", a)
	}
}

func TestAutoIDEmptyLeavesAttributesOut(t *testing.T) {
	ir := `{"s":["<main>","</main>"],"d":[{"t":"call","component":"components.Dialog","args":{"ID":{"lit":""}},"children":null}]}`
	got := html(renderPage(t, templatesManifest(ir, `[`+dialogTemplate+`]`), `{"title":"T"}`))
	if strings.Contains(got, "id=") || strings.Contains(got, "aria-") {
		t.Fatalf("an empty id writes nothing: %s", got)
	}
}
