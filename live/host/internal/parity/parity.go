// Package parity holds the Go pages of the host engine's parity tests
// (../../parity_test.go): each the markup of a host template of
// ../../testdata/parity, written as a Go component, its fields the host
// state's, capitalized. The engine renders the host template's IR against
// a state; the Go component, set from the same state, renders the same
// markup through the Go backend; the two must be byte for byte the same.
package parity

import (
	"encoding/json"
	"fmt"

	"github.com/vuka-lang/ui/v2"
)

// Page is the Go page of parity case name, its fields set from state, a
// host's state object as JSON.
func Page(name string, state []byte) (ui.Node, error) {
	var p any
	switch name {
	case "attrs":
		p = &Attrs{}
	case "expr":
		p = &Expr{}
	case "cond":
		p = &Cond{}
	case "class":
		p = &Class{}
	case "style":
		p = &Style{}
	case "html":
		p = &HTML{}
	default:
		return nil, fmt.Errorf("parity: no page %q", name)
	}
	if err := json.Unmarshal(state, p); err != nil {
		return nil, err
	}
	switch p := p.(type) {
	case *Attrs:
		return *p, nil
	case *Expr:
		return *p, nil
	case *Cond:
		return *p, nil
	case *Class:
		return *p, nil
	case *Style:
		return *p, nil
	case *HTML:
		return *p, nil
	}
	return nil, nil
}
