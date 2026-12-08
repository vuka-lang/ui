package live_test

import (
	"context"
	"net/url"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
)

// Forms in stream rows for a host (the design in host-engine.md): the
// form is built from the row's record at each render and kept nowhere; its
// submit calls the host's event with the row's key and the checked values.

const rowFormManifest = `{
  "v": 0, "name": "tasks",
  "routes": [{"path": "/tasks", "component": "Tasks"}],
  "components": [{
    "name": "Tasks",
    "ir": {"s": ["<ul", ">", "</ul>"], "d": [
      {"t": "stream", "p": ["tasks"]},
      {"t": "rows", "over": ["tasks"], "as": "t", "key": ["id"], "tree": {
        "s": ["<li data-vk-row=\"", "\">", "</li>"],
        "d": [
          {"t": "v", "p": ["t", "id"], "esc": "attr"},
          {"t": "kit", "component": "ui.RowForm", "props": {
            "form": {"lit": "rename"}, "values": {"p": ["t"]}, "key": {"p": ["t", "id"]},
            "onSubmit": {"event": "rename", "args": [{"p": ["t", "id"]}]}, "submitLabel": {"lit": "Rename"}}}]}}]},
    "state": {"tasks": {"kind": "stream", "key": ["id"]}},
    "row_forms": {"rename": {"type": "Rename", "fields": [{"name": "name", "kind": "string", "validate": "required,max=12"}]}},
    "events": ["rename"]
  }]
}`

func TestHostRowForm(t *testing.T) {
	var got []host.EventRequest
	b := &fnBridge{
		mount: func(host.MountRequest) (host.MountResult, error) {
			return host.MountResult{State: map[string]any{}, Streams: map[string][]host.StreamOp{"tasks": {{Op: host.OpInsert, Rows: []any{
				map[string]any{"id": 1, "name": "one"}, map[string]any{"id": 2, "name": "two"}}}}}}, nil
		},
		event: func(r host.EventRequest) (host.StateResult, error) {
			got = append(got, r)
			vals, _ := r.Args[len(r.Args)-1].(map[string]any)
			if vals["name"] == "taken" {
				return host.StateResult{State: r.State, Errors: map[string][]string{"name": {"That name is taken"}}}, nil
			}
			return host.StateResult{State: r.State}, nil
		},
	}
	m, err := host.DecodeManifest([]byte(rowFormManifest))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, b)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/tasks")
	mustHave(t, c.HTML(), "the rows' forms", `data-vk-row-form`, `name="name"`, `value="one"`, `value="two"`, `Rename`)

	submit := func(row, name string) error {
		return c.Fire(`li[data-vk-row="`+row+`"] form`, ui.Event{Type: "submit", Form: url.Values{
			"name": {name}, ui.FormIDField: {"rename-" + row}, ui.FormRowField: {row}}})
	}
	if err := submit("2", ""); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("a row form failing its rules called the host %d times", len(got))
	}
	if err := submit("2", "Zed"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Event != "rename" || len(got[0].Args) != 2 || got[0].Args[0] != float64(2) {
		t.Fatalf("the host's event: %+v", got)
	}
	if vals := got[0].Args[1].(map[string]any); vals["name"] != "Zed" {
		t.Fatalf("the form's values: %v", vals)
	}
	_ = context.Background
}
