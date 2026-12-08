package ui

import (
	"context"
	"fmt"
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
	if hg, ok := g.For.(*HostGroup); ok {
		attrs := []Attr{}
		if cl := withClassOf(g.Class, g.Attrs); cl != "" {
			attrs = append(attrs, Attr{Name: "class", Value: cl})
		}
		attrs = append(attrs, g.Attrs.Attrs()...)
		body := g.Children
		if !Has(body) {
			var kids []Node
			for _, ref := range hg.Fields {
				kids = append(kids, Field{For: ref})
			}
			body = Fragment(kids...)
			return El("fieldset", attrs, El("legend", []Attr{{Name: "class", Value: "vk-fieldset__legend"}}, Text(hg.Label)), body)
		}
		return El("fieldset", attrs, body)
	}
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
	if hg, ok := l.For.(*HostGroup); ok {
		return El("legend", nil, Text(hg.Label))
	}
	var attrs []Attr
	if l.Class != "" {
		attrs = append(attrs, Attr{Name: "class", Value: l.Class})
	}
	return El("legend", attrs, ModelLabel(l.For))
}

// Render renders the legend's View.
func (l FormLegend) Render(ctx context.Context, w io.Writer) error { return l.View().Render(ctx, w) }

// FormRows is a host form's formset laid out: each row the markup of its
// Row slot, written with the row's fields (<ui.Field for={r.product}/>, r
// the slot's let), a button removing it, and one adding a row. The rows bind,
// check and submit with their form; a row's error shows at its field and in
// the form's summary.
type FormRows struct {
	// For is the rows field: for={order.lines}.
	For any
	// Row is a row's markup: <slot:row let={r}>…</slot:row>.
	Row func(row any) Node
	// AddLabel and RemoveLabel are the buttons' texts ("Add", "Remove").
	AddLabel, RemoveLabel string
	Class                 string
}

// View is the rows with their buttons.
func (c FormRows) View() Node {
	return Ctx(func(ctx context.Context) Node {
		rs, ok := c.For.(*HostRows)
		if !ok {
			return Try(nil, fmt.Errorf("ui: <ui.FormRows for={…}> takes a rows field of a form"))
		}
		var items []Node
		for _, row := range rs.Each() {
			var body Node
			if c.Row != nil {
				body = c.Row(row)
			}
			items = append(items, El("div", []Attr{{"class", "vk-rows__row"}, {"data-vk-row", row.state().key}},
				body,
				Button{Type: "button", On: rs.Remove(row), Children: Text(tr(ctx, cmpOr(c.RemoveLabel, "Remove")))}))
		}
		items = append(items, Button{Type: "button", On: rs.Add(), Children: Text(tr(ctx, cmpOr(c.AddLabel, "Add")))})
		return El("div", []Attr{{"class", withClass("vk-rows", c.Class)}, {"data-vk-rows", rs.path}}, items...)
	})
}

// Render renders the rows' View.
func (c FormRows) Render(ctx context.Context, w io.Writer) error { return c.View().Render(ctx, w) }

// RowForm is a form in a stream row, as a host's markup places it: the form
// of the declared row form Form (a name), built from the row's record Values
// at each render, its identity Key's, its submit the page's event OnSubmit
// with its bound arguments and the form's checked values last. The server
// keeps nothing of it between events (streamform.go): the engine builds it
// when it renders and when it is submitted.
type RowForm struct {
	// Form is the row form's name in the component's row_forms.
	Form string
	// Values is the row's record: its fields the form's values.
	Values any
	// Key tells the rows' forms apart: the row's id.
	Key any
	// OnSubmit is the page's event the submit calls.
	OnSubmit    any
	SubmitLabel string
	Class       string
}

// View is never called: the engine renders a row form with its own form.
func (RowForm) View() Node {
	return Try(nil, fmt.Errorf("ui: <ui.RowForm> renders in a host page's stream row"))
}

// Render renders the form's View.
func (f RowForm) Render(ctx context.Context, w io.Writer) error { return f.View().Render(ctx, w) }
