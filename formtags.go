package ui

import (
	"context"
	"io"
	"strings"
)

// FormLabel is the <label for={Form.Email}/> of a form's own markup, as a
// component a host page's template tags: the field's label (and what it
// says of the field being optional or required) when it has no content,
// else its content; its for is the control's id.
type FormLabel struct {
	// For is the field: for={Form.Email}.
	For      any
	Class    string
	Children Node
	Attrs    Fallthrough
}

// View is the label.
func (l FormLabel) View() Node {
	attrs := []Attr{{Name: "for", Value: ModelID(l.For)}}
	if c := withClassOf(l.Class, l.Attrs); c != "" {
		attrs = append(attrs, Attr{Name: "class", Value: c})
	}
	attrs = append(attrs, l.Attrs.Attrs()...)
	var body Node = l.Children
	if !Has(body) {
		body = ModelLabel(l.For)
	}
	return El("label", attrs, body)
}

// Render renders the label's View.
func (l FormLabel) Render(ctx context.Context, w io.Writer) error { return l.View().Render(ctx, w) }

// FormControl is the <input model={Form.Email}/>, <textarea model={…}/> or
// <select model={…}/> of a form's own markup, as a component a host page's
// template tags: the control of a field, with the name, id, value, type,
// inputmode, autocomplete and ARIA links its Go type and tags give, as
// Model writes them. The element's own attributes win.
type FormControl struct {
	// For is the field: for={Form.Email}.
	For any
	// Tag is the element: "input" (the default), "textarea" or "select".
	Tag string
	// Type is an input's type, "" for the field's.
	Type string
	// Value is the value a radio or a checkbox of a group stands for.
	Value any
	// Lazy, Raw and Number are model's modifiers: send the value when it
	// changes, keep its whitespace, take only a number.
	Lazy, Raw, Number bool
	Class             string
	Attrs             Fallthrough
}

// View is the control.
func (c FormControl) View() Node {
	tag := cmpOr(c.Tag, "input")
	var mods []string
	for _, m := range []struct {
		on   bool
		name string
	}{{c.Lazy, "lazy"}, {c.Raw, "raw"}, {c.Number, "number"}} {
		if m.on {
			mods = append(mods, m.name)
		}
	}
	own := []string{"class"}
	for _, a := range c.Attrs {
		own = append(own, a.Name)
	}
	spec := ModelSpec{Tag: tag, Type: c.Type, Value: c.Value, HasValue: c.Value != nil, Mods: strings.Join(mods, ","), Own: strings.Join(own, " ")}
	attrs := Model(spec, c.For)
	if cl := withClassOf(c.Class, c.Attrs); cl != "" {
		attrs = append(attrs, Attr{Name: "class", Value: cl})
	}
	attrs = append(attrs, c.Attrs.Attrs()...)
	switch tag {
	case "textarea":
		return El("textarea", attrs, Text(ModelText(c.For)))
	case "select":
		return El("select", attrs, ModelOptions(c.For))
	}
	return El("input", attrs)
}

// Render renders the control's View.
func (c FormControl) Render(ctx context.Context, w io.Writer) error { return c.View().Render(ctx, w) }

// withClassOf is class with the classes of the attributes a caller
// forwarded.
func withClassOf(class string, attrs Fallthrough) string {
	if extra := attrs.Class(); extra != "" {
		return MergeClasses(class, extra)
	}
	return class
}

// FormBound is a control outside its form that belongs to it, as <button
// form={Form}> is in a Go form's markup: a modal's footer, a toolbar. Tag is
// the element ("button", the default, or "input", "select", "textarea",
// "fieldset", "output"); its form attribute is the form element's id, and
// its content (a void element has none) and attributes are the page's.
type FormBound struct {
	// For is the form: for={signup}.
	For      any
	Tag      string
	Class    string
	Children Node
	Attrs    Fallthrough
}

// View is the element.
func (c FormBound) View() Node {
	tag := cmpOr(c.Tag, "button")
	attrs := []Attr{{Name: "form", Value: ModelID(c.For)}}
	if cl := withClassOf(c.Class, c.Attrs); cl != "" {
		attrs = append(attrs, Attr{Name: "class", Value: cl})
	}
	attrs = append(attrs, c.Attrs.Attrs()...)
	if tag == "input" {
		return El(tag, attrs)
	}
	return El(tag, attrs, c.Children)
}

// Render renders the element's View.
func (c FormBound) Render(ctx context.Context, w io.Writer) error { return c.View().Render(ctx, w) }

// FormFieldGroup is the <fieldset for={Form.Plan}> of a field with choices
// (radios, checkboxes): the fieldset carries the field's error state and the
// aria-describedby of its hint and error. Its content and attributes are
// the page's.
type FormFieldGroup struct {
	// For is the field: for={signup.plan}.
	For      any
	Class    string
	Children Node
	Attrs    Fallthrough
}

// View is the fieldset.
func (g FormFieldGroup) View() Node {
	attrs := FieldsetAttrs(g.For)
	if cl := withClassOf(g.Class, g.Attrs); cl != "" {
		attrs = append(attrs, Attr{Name: "class", Value: cl})
	}
	attrs = append(attrs, g.Attrs.Attrs()...)
	return El("fieldset", attrs, g.Children)
}

// Render renders the fieldset's View.
func (g FormFieldGroup) Render(ctx context.Context, w io.Writer) error {
	return g.View().Render(ctx, w)
}

// FormLegend is the empty <legend/> of a <fieldset for>: the field's label.
type FormLegend struct {
	// For is the field of the fieldset around it.
	For   any
	Class string
}

// View is the legend.
func (l FormLegend) View() Node {
	var attrs []Attr
	if l.Class != "" {
		attrs = append(attrs, Attr{Name: "class", Value: l.Class})
	}
	return El("legend", attrs, ModelLabel(l.For))
}

// Render renders the legend's View.
func (l FormLegend) Render(ctx context.Context, w io.Writer) error { return l.View().Render(ctx, w) }
