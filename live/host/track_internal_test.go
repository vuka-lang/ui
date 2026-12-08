package host

import "testing"

// A node reading a name a let binds is never kept by a state field's version,
// even where a field is named so.
func TestTrackSkipsLetNames(t *testing.T) {
	m, err := DecodeManifest([]byte(`{"v":0,"name":"app","routes":[{"path":"/","component":"L"}],"components":[{"name":"L","ir":{"s":["<div",">","","","</div>"],"d":[{"t":"send","event":"Up"},{"t":"let","name":"n","x":{"op":"+","args":[{"p":["m"]},{"lit":1}]}},{"t":"if","c":["n"],"deps":["n"],"then":{"s":["<b>","</b>"],"d":[{"t":"v","p":["n"],"esc":"text"}]},"else":null},{"t":"if","c":["m"],"deps":["m"],"then":{"s":["<i>","</i>"],"d":[{"t":"v","p":["m"],"esc":"text"}]},"else":null}]},"state":{"m":{"kind":"int"},"n":{"kind":"int"}},"events":["Up"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	d := m.Components[0].IR.D
	if d[2].guard != nil {
		t.Error("the branch reading the let's n is kept by the field n")
	}
	if d[3].guard == nil {
		t.Error("the branch reading the field m isn't kept")
	}
}

// A node holding a slot, a forwarded action or a call handing a slot is
// never kept by field versions: those read the caller's scope.
func TestReadsBeyondDeps(t *testing.T) {
	leaf := Dyn{T: TValue, P: Path{"a"}}
	if readsBeyondDeps(&Dyn{T: TIf, Then: &Tree{D: []Dyn{leaf}}}) {
		t.Error("a branch of values reads beyond its deps")
	}
	for name, d := range map[string]Dyn{
		"cslot":      {T: TCSlot},
		"act":        {T: TAct},
		"in an arm":  {T: TIf, Then: &Tree{D: []Dyn{{T: TAct}}}},
		"in a loop":  {T: TFor, Tree: &Tree{D: []Dyn{{T: TCSlot}}}},
		"a slot arg": {T: TCall, Bind: map[string]Operand{"Row": {X: &Expr{Slot: &SlotArg{}}}}},
		"a nested":   {T: TCall, Bind: map[string]Operand{"x": {X: &Expr{Op: "+", Args: []Expr{{Slot: &SlotArg{}}}}}}},
	} {
		if !readsBeyondDeps(&d) {
			t.Errorf("%s: kept by deps", name)
		}
	}
}
