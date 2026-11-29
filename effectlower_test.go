package ui_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/uigen"
)

// What the compiler writes for an on… attribute's assignments
// (client-components.md §4.2) is ui.Prop chains: their encoding, the
// fire-time operands among them, the step declaring them.
func TestLoweredEffects(t *testing.T) {
	key := uigen.Fire(`[".",["l","r#1"],"id",0]`)
	for _, c := range []struct {
		e    ui.Effect
		want string
	}{
		{ui.Prop("Rows", ui.Item("id", key), "done").Set(true), `["set",["Rows",{"k":"id","v":{"$x":[".",["l","r#1"],"id",0]}},"done"],true]`},
		{ui.Prop("Tasks", ui.ItemAt([]string{"meta", "id"}, 7), "done").Toggle(), `["toggle",["Tasks",{"k":["meta","id"],"v":7},"done"]]`},
		{uigen.Add(ui.Prop("Count"), uigen.Fire(`["p","Step"]`)), `["add",["Count"],{"$x":["p","Step"]}]`},
		{ui.Prop("Title").Set(ui.This.Value()), `["set",["Title"],{"$read":{"value":true}}]`},
		{ui.Prop("Rows", ui.Item("id", key)).Remove(), `["remove",["Rows",{"k":"id","v":{"$x":[".",["l","r#1"],"id",0]}}]]`},
	} {
		b, err := json.Marshal(c.e)
		if err != nil || string(b) != c.want {
			t.Errorf("%s, %v; want %s", b, err, c.want)
		}
	}
	ch := uigen.Effects(ui.JS, "orders.vuka.html:31", ui.Prop("Count").Add(1)).AddClass(ui.This, "on")
	j, err := ui.EncodeJS(t.Context(), ch)
	if err != nil {
		t.Fatal(err)
	}
	if want := `[["optimistic",{"fx":[["add",["Count"],1]],"states":false}]`; !strings.HasPrefix(string(j), want) {
		t.Errorf("%s; want it to start %s", j, want)
	}
	t.Setenv("VUKA_DEV", "1")
	j, _ = ui.EncodeJS(t.Context(), uigen.Effects(ui.JS, "orders.vuka.html:31", ui.Prop("Count").Add(1)))
	if want := `"states":false,"src":"orders.vuka.html:31"}]`; !strings.Contains(string(j), want) {
		t.Errorf("in development: %s; want %s", j, want)
	}
	defer func() {
		if recover() == nil {
			t.Error("Fire took a bad expression")
		}
	}()
	uigen.Fire(`["l"`)
}

// An item step's key is a path into the item: a list keyed by a nested
// field.
func TestItemAtApplies(t *testing.T) {
	type meta struct {
		ID int `json:"id"`
	}
	type task struct {
		Meta meta `json:"meta"`
		Done bool `json:"done"`
	}
	props := map[string]any{"Tasks": []task{{meta{1}, false}, {meta{7}, false}}, "Tags": []string{"a"}}
	got, err := ui.ApplyEffects(props,
		ui.Prop("Tasks", ui.ItemAt([]string{"meta", "id"}, 7), "done").Set(true),
		ui.Prop("Tasks", ui.ItemAt([]string{"meta", "nope"}, 7), "done").Set(true),
		ui.Prop("Tags", ui.ItemAt([]string{"x"}, nil)).Remove())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	if want := `{"Tags":["a"],"Tasks":[{"done":false,"meta":{"id":1}},{"done":true,"meta":{"id":7}}]}`; string(b) != want {
		t.Errorf("%s\nwant %s", b, want)
	}
	ui.Drop(task{}) // a marker: nothing happens
}
