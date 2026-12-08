// Command kitgen writes kitschema.json: the props of the ui kit's
// components a host page renders (kitreg.Kit), as the vuka compiler checks
// a host template's <ui.…> tags against them and the engine decodes a kit
// node's props. A field's kind comes from its Go type; a named string
// type's values from the constants package ui declares of it. go generate
// runs it in package live/host:
//
//	go run ./internal/kitgen
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host/internal/kitreg"
)

// Schema is the file: the version of its format, and the components.
type Schema struct {
	V           int               `json:"v"`
	Components  []Component       `json:"components"`
	Unavailable map[string]string `json:"unavailable,omitempty"`
}

// Component is a kit component: its tag, whether it takes content
// (Children), and its props.
type Component struct {
	Name     string `json:"name"`
	Children bool   `json:"children"`
	// Fallthrough: the component forwards attributes it has no prop for
	// to its root element (ui.Fallthrough).
	Fallthrough bool   `json:"fallthrough,omitempty"`
	Props       []Prop `json:"props"`
}

// Prop is a field a tag's attribute or slot sets.
type Prop struct {
	// Name is the attribute (its field's name, first letter lowered; an
	// initialism lowered whole: ID is id); Field the Go field.
	Name  string `json:"name"`
	Field string `json:"field"`
	Kind  string `json:"kind"`
	// Type is the Go type, for an enum and a prop of kind go.
	Type string `json:"type,omitempty"`
	// Values and Consts are an enum's constants: their values, and their
	// names, in the same order.
	Values []string `json:"values,omitempty"`
	Consts []string `json:"consts,omitempty"`
	// Required: the tag must set it (vuka:"required").
	Required bool `json:"required,omitempty"`
	// Slot is a repeated slot's tag name (<slot:column> for Columns);
	// Content the element's prop its content fills; Props the element's.
	Slot    string `json:"slot,omitempty"`
	Content string `json:"content,omitempty"`
	Props   []Prop `json:"props,omitempty"`
	// Args is how many values the component passes an event prop's
	// handler (kitreg.EventArgs).
	Args int `json:"args,omitempty"`
}

var (
	nodeType = reflect.TypeFor[ui.Node]()
	anyType  = reflect.TypeFor[any]()

	fallthroughType = reflect.TypeFor[ui.Fallthrough]()
)

// goOnly are fields, by component, whose Go type fits a host kind but
// which take a Go value all the same: a form's ui.JS chains, its Bound
// (the compiler's list of a FormFor's Go paths) and CSRF node.
var goOnly = map[string]bool{
	"ui.Form.Bound": true, "ui.Form.CSRF": true,
}

// chainProps are fields taking a ui.JS chain, which a host tag writes as its
// command list: a form's outcomes.
var chainProps = map[string]bool{
	"ui.Form.OnSuccess": true, "ui.Form.OnError": true, "ui.Form.OnInvalid": true,
	"ui.FormElement.OnSuccess": true, "ui.FormElement.OnError": true, "ui.FormElement.OnInvalid": true,
}

// formProps are fields taking a form, or a field of one: on a host page,
// a path to a form field of the state (for={signup}, for={signup.email}).
var formProps = map[string]bool{"For": true}

func main() {
	consts, err := enumConsts("../..")
	if err != nil {
		log.Fatal(err)
	}
	s := Schema{V: 1, Unavailable: kitreg.Unavailable}
	for _, e := range kitreg.Kit {
		c := Component{Name: e.Name}
		for _, f := range reflect.VisibleFields(e.Type) {
			if !f.IsExported() || f.Anonymous || f.Tag.Get("vuka") == "-" {
				continue
			}
			if f.Name == "Children" && f.Type == nodeType {
				c.Children = true
				continue
			}
			if f.Type == fallthroughType {
				c.Fallthrough = true
				continue
			}
			c.Props = append(c.Props, prop(e.Name, f, consts))
		}
		if e.Name == "ui.FormElement" {
			c.Fallthrough = true // the element's own attributes, ui.Form's Attrs
		}
		s.Components = append(s.Components, c)
	}
	sort.Slice(s.Components, func(i, j int) bool { return s.Components[i].Name < s.Components[j].Name })
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("kitschema.json", b.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}

// prop is field f as a prop.
func prop(comp string, f reflect.StructField, consts map[string][][2]string) Prop {
	p := Prop{Name: attrName(f.Name), Field: f.Name, Kind: kind(comp, f, consts), Required: f.Tag.Get("vuka") == "required"}
	t := f.Type
	switch p.Kind {
	case "event":
		p.Args = kitreg.EventArgs[comp+"."+f.Name]
	case "enum":
		p.Type = "ui." + t.Name()
		for _, c := range consts[t.Name()] {
			p.Consts = append(p.Consts, c[0])
			p.Values = append(p.Values, c[1])
		}
	case "go":
		p.Type = typeName(t)
	case "slots":
		et := t.Elem()
		p.Slot = strings.TrimSuffix(p.Name, "s")
		for _, ef := range reflect.VisibleFields(et) {
			if !ef.IsExported() || ef.Anonymous || ef.Tag.Get("vuka") == "-" {
				continue
			}
			ep := prop(comp+"."+f.Name, ef, consts)
			p.Props = append(p.Props, ep)
		}
		p.Content = content(et)
	}
	return p
}

// kind is how a host tag sets field f.
func kind(comp string, f reflect.StructField, consts map[string][][2]string) string {
	t := f.Type
	if chainProps[comp+"."+f.Name] {
		return "chain"
	}
	if goOnly[comp+"."+f.Name] {
		return "go"
	}
	if formProps[f.Name] && t == anyType {
		return "form"
	}
	switch {
	case t == nodeType:
		return "node"
	case t == anyType && strings.HasPrefix(f.Name, "On"):
		return "event"
	case t == anyType:
		return "any"
	}
	switch t.Kind() {
	case reflect.String:
		if t.PkgPath() != "" && len(consts[t.Name()]) > 0 {
			return "enum"
		}
		if t.PkgPath() == "" {
			return "string"
		}
		return "go"
	case reflect.Bool:
		return "bool"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32:
		return "int"
	case reflect.Int64:
		if t.PkgPath() != "" { // time.Duration
			return "go"
		}
		return "int"
	case reflect.Float32, reflect.Float64:
		return "float"
	case reflect.Func:
		if t.NumIn() == 1 && t.NumOut() == 1 && t.Out(0) == nodeType && !t.IsVariadic() {
			return "slot"
		}
		return "go"
	case reflect.Slice:
		et := t.Elem()
		if et.Kind() == reflect.Struct && et.Name() != "" && (content(et) != "" || hasEvent(et)) {
			return "slots"
		}
		if et.Kind() == reflect.Struct && et.PkgPath() != "" && hasFunc(et) {
			return "go"
		}
		if et == reflect.TypeFor[ui.Attr]() {
			return "go"
		}
		return "list"
	case reflect.Struct:
		if hasFunc(t) {
			return "go"
		}
		return "object"
	case reflect.Pointer:
		switch t.Elem().Kind() {
		case reflect.String, reflect.Bool, reflect.Int, reflect.Float64:
			if t.Elem().PkgPath() == "" {
				return kind(comp, reflect.StructField{Name: f.Name, Type: t.Elem(), Tag: f.Tag}, consts)
			}
		}
	}
	return "go"
}

// hasEvent reports whether struct t has an exported On… field taking an
// event: a repeated slot's element with no markup of its own (a Tab).
func hasEvent(t reflect.Type) bool {
	for _, f := range reflect.VisibleFields(t) {
		if f.IsExported() && f.Type == anyType && strings.HasPrefix(f.Name, "On") {
			return true
		}
	}
	return false
}

// content is a repeated slot's element's prop its content fills: its
// one func returning a Node, else its one Node; "" when it has none.
func content(t reflect.Type) string {
	var funcs, nodes []string
	for _, f := range reflect.VisibleFields(t) {
		if !f.IsExported() {
			continue
		}
		ft := f.Type
		switch {
		case ft == nodeType:
			nodes = append(nodes, attrName(f.Name))
		case ft.Kind() == reflect.Func && ft.NumOut() == 1 && ft.Out(0) == nodeType:
			funcs = append(funcs, attrName(f.Name))
		}
	}
	switch {
	case len(funcs) == 1:
		return funcs[0]
	case len(funcs) == 0 && len(nodes) == 1:
		return nodes[0]
	}
	return ""
}

// hasFunc reports whether struct t has an exported func field, which no
// JSON fills.
func hasFunc(t reflect.Type) bool {
	for _, f := range reflect.VisibleFields(t) {
		if f.IsExported() && f.Type.Kind() == reflect.Func {
			return true
		}
	}
	return false
}

func typeName(t reflect.Type) string {
	s := t.String()
	return strings.ReplaceAll(s, "interface {}", "any")
}

// attrName is the attribute naming field: its name with the first letter
// lowered, an initialism (ID, URL) lowered whole.
func attrName(field string) string {
	upper := true
	for _, r := range field {
		if !unicode.IsUpper(r) && !unicode.IsDigit(r) {
			upper = false
			break
		}
	}
	if upper {
		return strings.ToLower(field)
	}
	r := []rune(field)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// enumConsts are the exported string constants package ui (in dir)
// declares of a named type, by the type's name: each its name and value,
// in the order the files declare them.
func enumConsts(dir string) (map[string][][2]string, error) {
	fset := token.NewFileSet()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	out := map[string][][2]string{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if f.Name.Name != "ui" {
			continue
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, sp := range g.Specs {
				vs := sp.(*ast.ValueSpec)
				id, ok := vs.Type.(*ast.Ident)
				if !ok || len(vs.Values) != len(vs.Names) {
					continue
				}
				for i, n := range vs.Names {
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING || !n.IsExported() {
						continue
					}
					v, err := strconv.Unquote(lit.Value)
					if err != nil {
						return nil, fmt.Errorf("%s: %v", fset.Position(lit.Pos()), err)
					}
					out[id.Name] = append(out[id.Name], [2]string{n.Name, v})
				}
			}
		}
	}
	return out, nil
}
