package ui_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
)

func signupSpec() ui.HostFormSpec {
	return ui.HostFormSpec{Type: "Signup", Fields: []ui.HostFormField{
		{Name: "full_name", Kind: "string", Validate: "max=80"},
		{Name: "email", Kind: "string", Validate: "email"},
		{Name: "age", Kind: "int", Optional: true},
		{Name: "plan", Kind: "string", Widget: "radio", Choices: []ui.Option{{Value: "free", Label: "Free"}, {Value: "pro", Label: "Pro"}}},
		{Name: "tags", Kind: "list"},
		{Name: "agree", Kind: "bool", Label: "I accept the terms", Validate: "required", Msg: map[string]string{"required": "Accept the terms, please"}},
	}}
}

func TestHostFormTypeRefuses(t *testing.T) {
	for _, c := range []struct {
		spec ui.HostFormSpec
		want string
	}{
		{ui.HostFormSpec{Type: "", Fields: []ui.HostFormField{{Name: "a", Kind: "string"}}}, "isn't a name"},
		{ui.HostFormSpec{Type: "F"}, "declares no fields"},
		{ui.HostFormSpec{Type: "F", Fields: []ui.HostFormField{{Name: "a", Kind: "text"}}}, `kind "text"`},
		{ui.HostFormSpec{Type: "F", Fields: []ui.HostFormField{{Name: "a", Kind: "string"}, {Name: "a", Kind: "int"}}}, "a second field named a"},
		{ui.HostFormSpec{Type: "F", Fields: []ui.HostFormField{{Name: "a_b", Kind: "string"}, {Name: "aB", Kind: "int"}}}, "one name to a form"},
		{ui.HostFormSpec{Type: "F", Fields: []ui.HostFormField{{Name: "a", Kind: "string", Validate: "requird"}}}, "requird"},
		{ui.HostFormSpec{Type: "F", Fields: []ui.HostFormField{{Name: "a", Kind: "bool", Optional: true}}}, "never optional"},
		{ui.HostFormSpec{Type: "F", Fields: []ui.HostFormField{{Name: "a", Kind: "string", Depends: []string{"b"}}}}, "no other field"},
		{ui.HostFormSpec{Type: "F", Fields: []ui.HostFormField{{Name: "a", Kind: "string", Dynamic: true, Choices: []ui.Option{{Value: "x"}}}}}, "not both"},
	} {
		_, err := ui.NewHostFormType(c.spec)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.spec, err, c.want)
		}
	}
}

func TestHostFormValues(t *testing.T) {
	ht, err := ui.NewHostFormType(signupSpec())
	if err != nil {
		t.Fatal(err)
	}
	if ht.Identity() != "signup" {
		t.Fatalf("identity %q", ht.Identity())
	}
	f := ui.NewHostForm(ht)
	want := map[string]any{"full_name": "", "email": "", "age": nil, "plan": "", "tags": []any{}, "agree": false}
	if got := f.Values(); !reflect.DeepEqual(got, want) {
		t.Fatalf("empty values %#v", got)
	}
	if err := f.Set(map[string]any{"email": "a@b.co", "age": float64(30), "tags": []any{"x"}}); err != nil {
		t.Fatal(err)
	}
	if v := f.Values(); v["email"] != "a@b.co" || v["age"] != float64(30) || !reflect.DeepEqual(v["tags"], []any{"x"}) {
		t.Fatalf("set values %#v", v)
	}
	st := f.Status(context.Background())
	if st.Dirty || len(st.Changed) != 0 {
		t.Fatalf("a form attached after Set: its values are its baseline, %+v", st)
	}
	if err := f.Set(map[string]any{"email": "c@d.co"}); err != nil {
		t.Fatal(err)
	}
	if st := f.Status(context.Background()); !st.Dirty || !reflect.DeepEqual(st.Changed, []string{"email"}) {
		t.Fatalf("after a change %+v", st)
	}
	if err := f.Load(map[string]any{"email": "e@f.co", "full_name": "Ann"}); err != nil {
		t.Fatal(err)
	}
	if v, st := f.Values(), f.Status(context.Background()); v["email"] != "e@f.co" || v["age"] != nil || st.Dirty {
		t.Fatalf("after Load %#v %+v", v, st)
	}
	f.Set(map[string]any{"email": "x@y.co"})
	f.Reset()
	if v := f.Values(); v["email"] != "e@f.co" {
		t.Fatalf("after Reset %#v", v)
	}
	for _, bad := range []map[string]any{{"nope": "x"}, {"age": 1.5}, {"agree": "yes"}, {"tags": []any{1.0}}, {"email": nil, "full_name": 3.0}} {
		if err := f.Set(bad); err == nil {
			t.Errorf("Set(%v) took it", bad)
		}
	}
}
