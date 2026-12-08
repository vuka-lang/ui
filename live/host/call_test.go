package host

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCallExprRoundTrip(t *testing.T) {
	src := `{"call":"app/money.New","args":[{"p":["fee"]},{"lit":"TZS"}],"then":[{"method":"Format","args":[{"lit":2}]},{"field":"Text"}]}`
	x, err := decodeExpr(json.RawMessage(src), "x")
	if err != nil {
		t.Fatal(err)
	}
	if x.Call == nil || x.Call.Name != "app/money.New" || len(x.Call.Args) != 2 || len(x.Call.Then) != 2 || !x.Call.Then[1].Field {
		t.Fatalf("%+v", x.Call)
	}
	out, err := json.Marshal(x)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	json.Unmarshal([]byte(src), &a)
	json.Unmarshal(out, &b)
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Fatalf("round trip\n%s\n%s", ja, jb)
	}
}

func TestCallExprErrors(t *testing.T) {
	for src, want := range map[string]string{
		`{"call":"","args":[]}`:                                   "a function's name",
		`{"call":"f","args":[],"then":[{"field":"A","args":[]}]}`: "a field takes no args",
		`{"call":"f","args":[],"then":[{"x":1}]}`:                 "a step is",
		`{"call":"f","then":3}`:                                   "list of steps",
		`{"then":[]}`:                                             "then is a call's",
	} {
		_, err := decodeExpr(json.RawMessage(src), "x")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", src, err, want)
		}
	}
}

func TestCallInConditionsAndOperands(t *testing.T) {
	src := `{"call":"strings.HasPrefix","args":[{"p":["name"]},{"lit":"a"}]}`
	c, err := decodeCond(json.RawMessage(src), "c")
	if err != nil || c.X == nil || c.X.Call == nil {
		t.Fatalf("%v %+v", err, c)
	}
	o, err := decodeOperand(json.RawMessage(src), "o")
	if err != nil || o.X == nil || o.X.Call == nil {
		t.Fatalf("%v %+v", err, o)
	}
}

func TestSelfCallDecodes(t *testing.T) {
	src := `{"call":"Crumbs","self":true,"on":"components.PageHeader","args":[{"lit":1}]}`
	x, err := decodeExpr(json.RawMessage(src), "x")
	if err != nil || x.Call == nil || !x.Call.Self || x.Call.On != "components.PageHeader" {
		t.Fatalf("%v %+v", err, x)
	}
	out, _ := json.Marshal(x)
	if string(out) != src {
		t.Fatalf("%s", out)
	}
	if _, err := decodeExpr(json.RawMessage(`{"call":"f","on":"c","args":[]}`), "x"); err == nil {
		t.Fatal("on without self")
	}
	o, err := decodeOperand(json.RawMessage(src), "o")
	if err != nil || o.X == nil || !o.X.Call.Self {
		t.Fatalf("%v", err)
	}
}
