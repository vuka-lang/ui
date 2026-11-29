package ui

import (
	"encoding/json"
	"strings"
	"testing"
)

type effRow struct {
	ID   int    `json:"ID"`
	Name string `json:"Name"`
	Done bool   `json:"Done"`
}

type effProps struct {
	Count int      `json:"Count"`
	Rows  []effRow `json:"Rows"`
}

func TestEffectEncoding(t *testing.T) {
	for _, c := range []struct {
		e    Effect
		want string
	}{
		{Prop("Count").Add(1), `["add",["Count"],1]`},
		{Prop("Rows", Item("ID", 7), "Done").Set(true), `["set",["Rows",{"k":"ID","v":7},"Done"],true]`},
		{Prop("Rows", 0).Remove(), `["remove",["Rows",0]]`},
		{Prop("Open").Toggle(), `["toggle",["Open"]]`},
		{Prop("Rows").Append(effRow{ID: 9, Name: "c"}), `["append",["Rows"],{"ID":9,"Name":"c","Done":false}]`},
		{Prop("Rows").Prepend(map[string]any{"ID": 1}), `["prepend",["Rows"],{"ID":1}]`},
	} {
		b, err := json.Marshal(c.e)
		if err != nil || string(b) != c.want {
			t.Errorf("%s, %v; want %s", b, err, c.want)
		}
	}
	if _, err := json.Marshal(Effect{}); err == nil {
		t.Error("the zero Effect encodes")
	}
}

func TestOptimisticChain(t *testing.T) {
	ch := JS.Optimistic(Prop("Count").Add(1)).AddClass(This, "on")
	j, err := EncodeJS(t.Context(), ch)
	if err != nil {
		t.Fatal(err)
	}
	if want := `[["optimistic",{"fx":[["add",["Count"],1]]}],["add_class",`; !strings.HasPrefix(string(j), want) {
		t.Errorf("%s; want it to start %s", j, want)
	}
	on, err := EncodeJS(t.Context(), JS.On(Ref("list")).Optimistic(Prop("Rows", 0).Remove()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(on), `"fx":[["remove",["Rows",0]]],"to":`) {
		t.Errorf("On's: %s", on)
	}
}

func TestApplyEffects(t *testing.T) {
	props := effProps{Count: 2, Rows: []effRow{{1, "a", false}, {7, "b", false}}}
	for _, c := range []struct {
		name string
		effs []Effect
		want string
	}{
		{"add", []Effect{Prop("Count").Add(1), Prop("Count").Add(1)}, `{"Count":4,"Rows":[{"Done":false,"ID":1,"Name":"a"},{"Done":false,"ID":7,"Name":"b"}]}`},
		{"set by key", []Effect{Prop("Rows", Item("ID", 7), "Done").Set(true)}, `{"Count":2,"Rows":[{"Done":false,"ID":1,"Name":"a"},{"Done":true,"ID":7,"Name":"b"}]}`},
		{"toggle by index", []Effect{Prop("Rows", 0, "Done").Toggle()}, `{"Count":2,"Rows":[{"Done":true,"ID":1,"Name":"a"},{"Done":false,"ID":7,"Name":"b"}]}`},
		{"remove", []Effect{Prop("Rows", Item("ID", 1)).Remove(), Prop("Count").Add(-1)}, `{"Count":1,"Rows":[{"Done":false,"ID":7,"Name":"b"}]}`},
		{"append, prepend", []Effect{Prop("Rows").Append(effRow{ID: 9}), Prop("Rows").Prepend(effRow{ID: 0})}, `{"Count":2,"Rows":[{"Done":false,"ID":0,"Name":""},{"Done":false,"ID":1,"Name":"a"},{"Done":false,"ID":7,"Name":"b"},{"Done":false,"ID":9,"Name":""}]}`},
		{"a path reaching nothing", []Effect{Prop("Rows", Item("ID", 3), "Done").Set(true), Prop("Rows", 5).Remove(), Prop("Nope", "x").Set(1)}, `{"Count":2,"Rows":[{"Done":false,"ID":1,"Name":"a"},{"Done":false,"ID":7,"Name":"b"}]}`},
		{"a field of the wrong kind", []Effect{Prop("Rows", 0, "Name").Add(1), Prop("Count").Toggle()}, `{"Count":2,"Rows":[{"Done":false,"ID":1,"Name":"a"},{"Done":false,"ID":7,"Name":"b"}]}`},
		{"a missing field reads its zero", []Effect{Prop("Seen").Add(2), Prop("Open").Toggle(), Prop("Tags").Append("x")}, `{"Count":2,"Open":true,"Rows":[{"Done":false,"ID":1,"Name":"a"},{"Done":false,"ID":7,"Name":"b"}],"Seen":2,"Tags":["x"]}`},
	} {
		got, err := ApplyEffects(props, c.effs...)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		b, _ := json.Marshal(got)
		if string(b) != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, b, c.want)
		}
	}
	if props.Count != 2 || props.Rows[1].Done {
		t.Error("ApplyEffects changed its props")
	}
}
