package live

import (
	"reflect"
	"sync"

	"github.com/vuka-lang/ui/v2"
)

// A placement plan is what place does with a live component type's exported
// fields, computed once per type: which fields a tag's render copies and
// compares (not the component's own — its Live handle, its forms, its
// deferred fields), and which of them need their own rule (a func prop, an
// AutoID). Before the plan, place classified every field of every child on
// every render, through sync.Maps whose answers never change per type
// (vuka-lang/ui#136).

type propKind uint8

const (
	propPlain propKind = iota
	propFunc
	propAutoID
)

// propField is one field the plan copies and compares: its index and how.
type propField struct {
	i    int
	kind propKind
	name string // a func field's, for sameMethod
}

type typePlan struct {
	props []propField
}

var plans sync.Map // reflect.Type (pointer to the component's struct) → *typePlan

// planOf is t's plan, built on first ask. t is the component's pointer type.
func planOf(t reflect.Type) *typePlan {
	if p, ok := plans.Load(t); ok {
		return p.(*typePlan)
	}
	st := t.Elem()
	p := &typePlan{}
	for i := 0; i < st.NumField(); i++ {
		f := st.Field(i)
		if !f.IsExported() || ui.IsLiveType(f.Type) || ui.IsFormField(f.Type) || ui.IsDeferred(t, i) {
			continue
		}
		pf := propField{i: i, kind: propPlain}
		switch {
		case f.Type.Kind() == reflect.Func:
			pf.kind, pf.name = propFunc, f.Name
		case ui.IsAutoID(f.Type):
			pf.kind = propAutoID
		}
		p.props = append(p.props, pf)
	}
	got, _ := plans.LoadOrStore(t, p)
	return got.(*typePlan)
}
