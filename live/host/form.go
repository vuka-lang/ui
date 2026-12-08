package host

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/forms"
	"github.com/vuka-lang/ui/v2/live"
)

// Host forms (vuka-lang/ui#165; vuka-lang/vuka docs/design/host-engine.md,
// "Forms"): what a Go page's form field — a struct the page renders with
// <ui.Form for={Form}> — is, for a host's page. A state field of kind
// "form" declares the form, field by field, with what a Go form's struct
// tags say:
//
//	"signup": {"kind": "form", "form": {"type": "Signup", "fields": [
//	    {"name": "email", "kind": "string", "validate": "email", "help": "We'll send a link"},
//	    {"name": "plan", "kind": "string", "widget": "radio", "choices": [{"value": "free", "label": "Free"}]},
//	    {"name": "agree", "kind": "bool", "label": "I accept the terms", "validate": "required"}]}}
//
// and the engine makes it a Go form (ui.HostForm): <ui.Form for={signup}
// onSubmit={save}> renders it — every field and a submit button, or the
// markup between its tags, where <ui.Field for={signup.email}/> is one
// field — and binds, checks, shows and submits it with a Go form's code.
// The form's state is the engine's, as a Go form's FormState is: the
// field's value in the state the host gets (and the templates read) is
//
//	{"values": {"email": "…", "plan": "free", "agree": false},
//	 "dirty": false, "changed": [], "touched": [], "errors": {},
//	 "valid": true, "submitted": false, "saved": false}
//
// and the host changes it through "values" (written as a Go handler
// assigns a form's fields) and "op": "load" (Load: the values the record
// the form edits, the ones Dirty compares with, the browser's controls
// taking them all) or "reset" (Reset). The other members are the
// engine's, read-only: a host sending them back changes nothing.
//
// The submit event runs only once every declared rule passed, its one
// argument the form's checked values; its result's errors (form_errors)
// show at their fields and in the summary, as a Go handler's SetError and
// Fail; a navigate in its result is the submit's redirect, as a Go
// handler's web.Redirect. On success the form empties, as a FormFor of a
// plain struct does, unless the host loaded or reset it in the handler,
// or <ui.Form keep>. A field with "choices_call" asks the host for its
// choices (the choices call, ChoicesBridge) whenever the form needs them,
// with the form's current values, as a Go form's <Field>Choices method.

// KindForm is a form field: a form the engine keeps (ui.HostForm), its
// declaration StateField.Form.
const KindForm Kind = "form"

// FormDecl is a form field's declaration: Type, the name the host
// declares the form by (its identity, kebab-cased: Signup → signup), and
// its fields in order.
type FormDecl struct {
	Type   string          `json:"type"`
	Fields []FormFieldDecl `json:"fields"`
	// Clean has the host check the form as a whole (the clean call, field
	// ""), after every field's: a Go form's Clean method.
	Clean bool `json:"clean,omitempty"`
}

// FormFieldDecl is a form's field: what a Go form's field says by its
// type and tags (ui.HostFormField).
type FormFieldDecl struct {
	Name         string            `json:"name"`
	Kind         string            `json:"kind"`
	Optional     bool              `json:"optional,omitempty"`
	Label        string            `json:"label,omitempty"`
	Help         string            `json:"help,omitempty"`
	Placeholder  string            `json:"placeholder,omitempty"`
	Widget       string            `json:"widget,omitempty"`
	Autocomplete string            `json:"autocomplete,omitempty"`
	Validate     string            `json:"validate,omitempty"`
	Msg          map[string]string `json:"msg,omitempty"`
	Choices      []FormChoice      `json:"choices,omitempty"`
	// ChoicesCall has the field's choices asked of the host (the choices
	// call) with the form's values, whenever the form needs them.
	ChoicesCall bool     `json:"choices_call,omitempty"`
	Depends     []string `json:"depends,omitempty"`
	// Clean has the host check the field (the clean call) once its rules
	// passed: a Go form's Clean<Field> method.
	Clean bool `json:"clean,omitempty"`
	// Accept and MaxSize are a file field's: what it takes (the HTML
	// attribute's list), and its largest size in bytes.
	Accept  string `json:"accept,omitempty"`
	MaxSize int64  `json:"max_size,omitempty"`
	// Rows are a rows field's row fields (kind "rows"), Min and Max how many
	// rows it takes.
	Rows []FormFieldDecl `json:"rows,omitempty"`
	// Group is the group of fields this one is in, GroupLabel its label.
	Group      string `json:"group,omitempty"`
	GroupLabel string `json:"group_label,omitempty"`
	Min        int    `json:"min,omitempty"`
	Max        int    `json:"max,omitempty"`
}

// FormChoice is one of a field's choices: its value, its label (the
// value when empty) and the <optgroup> it goes under.
type FormChoice struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
	Group string `json:"group,omitempty"`
}

func (c FormChoice) option() ui.Option {
	return ui.Option{Value: c.Value, Label: cmpOr(c.Label, c.Value), Group: c.Group}
}

// formStatusKeys are a form field's members the engine writes and a host
// may send back unchanged: the form's state as it stands.
var formStatusKeys = map[string]bool{"dirty": true, "changed": true, "touched": true, "errors": true, "valid": true, "submitted": true, "saved": true}

// checkForm checks a form field's declaration, building its type.
func (c *Component) checkForm(at, name string, f StateField) error {
	if f.Form == nil {
		return fmt.Errorf("%s: a form field declares its form: {\"kind\": \"form\", \"form\": {\"type\", \"fields\"}}", at)
	}
	if f.URL != "" || f.Bind != nil || f.Initial != nil || f.Accept != "" || f.MaxSize != 0 || f.MaxEntries != 0 || f.Key != nil || f.Limit != 0 || f.Trim != "" || f.Topic != nil {
		return fmt.Errorf("%s: a form field has its form alone: the engine keeps its values and state", at)
	}
	spec := ui.HostFormSpec{Type: f.Form.Type, Clean: f.Form.Clean, Fields: hostFields(f.Form.Fields)}
	ht, err := ui.NewHostFormType(spec)
	if err != nil {
		return fmt.Errorf("%s.form: %v", at, strings.TrimPrefix(err.Error(), "ui: "))
	}
	for other, t := range c.formTypes {
		if t.Identity() == ht.Identity() {
			return fmt.Errorf("%s.form: type %s, as form %s's: two forms of a page have two types (their ids start with it)", at, f.Form.Type, other)
		}
	}
	if c.formTypes == nil {
		c.formTypes = map[string]*ui.HostFormType{}
	}
	c.formTypes[name] = ht
	return nil
}

// NeedsCleanCall reports whether a form of the component has a check the
// host answers (the clean call).
func (c *Component) NeedsCleanCall() bool {
	for _, f := range c.State {
		if f.Kind == KindForm && f.Form != nil {
			if f.Form.Clean {
				return true
			}
			for _, d := range f.Form.Fields {
				if d.Clean {
					return true
				}
			}
		}
	}
	return false
}

// CleanBridge is a bridge whose host takes the clean call: what a
// component with a form checked by the host needs (ready's "forms" cap, in
// a serving engine).
type CleanBridge interface {
	HostBridge
	// Clean asks the host to check a form: a Go form's Clean<Field> method
	// (Field set) or its Clean (Field ""), given the form's values.
	Clean(ctx context.Context, req CleanRequest) (CleanResult, error)
}

// CleanRequest is clean's params: the instance's state, the form field
// (its name in the state), the field to check ("" for the form as a
// whole), the form's values, and whether the visitor is still typing (a
// check that is slow or has side effects may pass then, as a Go form's
// does with forms.Live: its error shows on submit).
type CleanRequest struct {
	Component string         `json:"component"`
	Session   string         `json:"session"`
	State     map[string]any `json:"state"`
	Form      string         `json:"form"`
	Field     string         `json:"field,omitempty"`
	Values    map[string]any `json:"values"`
	Live      bool           `json:"live,omitempty"`
}

// CleanResult is clean's result: the errors by field, "" for the form's
// own. A field's check may answer errors of another field, and the form's
// check any field's; a check that passes answers none.
type CleanResult struct {
	Errors map[string][]string `json:"errors,omitempty"`
}

// hostFields are a manifest's form fields as the engine's host form takes
// them.
func hostFields(decls []FormFieldDecl) []ui.HostFormField {
	var out []ui.HostFormField
	for _, d := range decls {
		hf := ui.HostFormField{Name: d.Name, Kind: d.Kind, Optional: d.Optional, Label: d.Label, Help: d.Help, Placeholder: d.Placeholder,
			Widget: d.Widget, Autocomplete: d.Autocomplete, Validate: d.Validate, Msg: d.Msg, Dynamic: d.ChoicesCall, Depends: d.Depends, Clean: d.Clean,
			Accept: d.Accept, MaxSize: d.MaxSize, Min: d.Min, Max: d.Max, Rows: hostFields(d.Rows), Group: d.Group, GroupLabel: d.GroupLabel}
		for _, ch := range d.Choices {
			hf.Choices = append(hf.Choices, ch.option())
		}
		out = append(out, hf)
	}
	return out
}

// checkRowForm checks a row form's declaration, building its type.
func (c *Component) checkRowForm(at, name string, d *FormDecl) error {
	if d == nil || len(d.Fields) == 0 {
		return fmt.Errorf("%s: a row form declares its fields: {\"type\", \"fields\"}", at)
	}
	ht, err := ui.NewHostFormType(ui.HostFormSpec{Type: d.Type, Fields: hostFields(d.Fields)})
	if err != nil {
		return fmt.Errorf("%s: %v", at, strings.TrimPrefix(err.Error(), "ui: "))
	}
	for _, f := range d.Fields {
		if f.ChoicesCall || f.Clean || f.Kind == "rows" || f.Kind == "file" {
			return fmt.Errorf("%s: field %s: a row's form has no host choices, host checks, formsets or files: it checks as it is submitted, from its tags", at, f.Name)
		}
	}
	if c.rowFormTypes == nil {
		c.rowFormTypes = map[string]*ui.HostFormType{}
	}
	c.rowFormTypes[name] = ht
	return nil
}

// rowFormFn is the function a row form's submit pushes: it takes the
// context, the bound arguments of types in[1:] and the form, and runs the
// host's event.
func (h *HostComponent) rowFormFn(ht *ui.HostFormType, event string, in []reflect.Type) any {
	in = append(slices.Clone(in), ht.StructType())
	return reflect.MakeFunc(reflect.FuncOf(in, []reflect.Type{reflect.TypeFor[error]()}, false), func(a []reflect.Value) []reflect.Value {
		bound := make([]any, 0, len(a)-2)
		for _, v := range a[1 : len(a)-1] {
			bound = append(bound, v.Interface())
		}
		var err error
		if row, ok := ui.HostFormOf(addr(a[len(a)-1])); ok {
			err = h.rowFormEvent(a[0].Interface().(context.Context), event, bound, row)
		} else {
			err = fmt.Errorf("a row form's submit was given %T", a[len(a)-1].Interface())
		}
		return []reflect.Value{reflect.ValueOf(&err).Elem()}
	}).Interface()
}

// addr is a pointer to a copy of the struct v.
func addr(v reflect.Value) any {
	p := reflect.New(v.Type())
	p.Elem().Set(v)
	return p.Interface()
}

// rowFormEventPrefix starts the name of the event a row form's submit calls:
// the form's and the host event's follow, apart by "~".
const rowFormEventPrefix = "vkrow~"

// rowFormResult is the handler of a row form's named event: its arguments
// are the bound ones as the browser sent them, and the form's fields last.
func (h *HostComponent) rowFormResult(name string) live.EventResultFunc {
	form, event, ok := strings.Cut(strings.TrimPrefix(name, rowFormEventPrefix), "~")
	if !ok || h.def == nil || !h.def.events[event] {
		return nil
	}
	ht := h.def.rowFormTypes[form]
	if ht == nil {
		return nil
	}
	return func(ctx context.Context, ev ui.Event) (any, error) {
		in := []reflect.Type{reflect.TypeFor[context.Context]()}
		for i, raw := range ev.Args {
			var v any
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, fmt.Errorf("host: %s.%s: argument %d isn't JSON: %v", h.def.Name, event, i, err)
			}
			switch v.(type) {
			case string:
				in = append(in, reflect.TypeFor[string]())
			case float64:
				in = append(in, reflect.TypeFor[float64]())
			case bool:
				in = append(in, reflect.TypeFor[bool]())
			default:
				return nil, fmt.Errorf("host: %s.%s: argument %d is %s", h.def.Name, event, i+1, jsonType(v))
			}
		}
		fn := h.rowFormFn(ht, event, in)
		return ui.CallPush(ctx, fn, ev.Args, ev.Form)
	}
}

// rowForm renders a <ui.RowForm> node: the row's form built from its
// record, whose submit pushes a handler of this instance with the row's
// bound arguments and the form last (streamform.go).
func (r *renderer) rowForm(k *KitNode) (ui.Node, error) {
	if r.host == nil {
		return nil, fmt.Errorf("a row form renders in a live component")
	}
	lit := func(name string) (string, bool) {
		v, ok := k.Props[name]
		if !ok || v.Op == nil || !v.Op.IsLit {
			return "", false
		}
		str, ok := v.Op.Lit.(string)
		return str, ok
	}
	name, ok := lit("form")
	ht := r.def.rowFormTypes[name]
	if !ok || ht == nil {
		return nil, fmt.Errorf("form=%q is no row form of %s (row_forms)", name, r.def.Name)
	}
	hf := ui.NewHostForm(ht)
	if v, ok := k.Props["values"]; ok && v.Op != nil {
		rec, _ := Canon(r.operand(*v.Op))
		if m, ok := rec.(map[string]any); ok {
			known := map[string]any{}
			for _, d := range ht.Spec().Fields {
				if x, ok := m[d.Name]; ok {
					known[d.Name] = x
				}
			}
			if err := hf.Load(known); err != nil {
				return nil, err
			}
		}
	}
	sub, ok := k.Props["onSubmit"]
	if !ok || sub.Event == "" {
		return nil, fmt.Errorf("a row form's onSubmit is an event of the page's: onSubmit={rename(t.id)}")
	}
	args := make([]any, len(sub.Args))
	in := []reflect.Type{reflect.TypeFor[context.Context]()}
	for i, o := range sub.Args {
		v, err := Canon(r.operand(o))
		if err != nil {
			return nil, err
		}
		args[i] = v
		switch v.(type) {
		case string:
			in = append(in, reflect.TypeFor[string]())
		case float64:
			in = append(in, reflect.TypeFor[float64]())
		case bool:
			in = append(in, reflect.TypeFor[bool]())
		default:
			return nil, fmt.Errorf("a row form's argument %d is %s: a string, number or bool", i+1, jsonType(v))
		}
	}
	fn := r.host.rowFormFn(ht, sub.Event, in)
	push := make([]any, len(args))
	copy(push, args)
	f := ui.Form{For: hf.For(), OnSubmit: ui.JS.Push(fn, append(push, ui.RowName(rowFormEventPrefix+name+"~"+sub.Event))...)}
	if v, ok := k.Props["key"]; ok && v.Op != nil {
		f.Key = r.operand(*v.Op)
	}
	if s, ok := lit("submitLabel"); ok {
		f.SubmitLabel = s
	}
	if s, ok := lit("class"); ok {
		f.Class = s
	}
	return f, nil
}

// rowFormEvent runs the host's event of a row form's submit: its bound
// arguments, then the form's checked values; its field errors are the form's
// report.
func (h *HostComponent) rowFormEvent(ctx context.Context, event string, bound []any, row *ui.HostForm) error {
	if h.rr().pushed != nil {
		h.rw().pushed = nil
	}
	args := append(slices.Clone(bound), row.Values())
	res, err := h.bridge.Event(ctx, EventRequest{Component: h.def.Name, Session: h.session, State: h.withForms(ctx, h.st()), Event: event, Args: args, Base: base(ctx), Signals: h.signalValues()})
	if err != nil {
		return err
	}
	var ferr error
	if len(res.Errors) > 0 {
		if _, err := h.formErrors(event, ui.Event{Type: "submit"}, res.Errors); err != nil {
			return err
		}
		ferr = ui.HostFormErrors(res.Errors)
		res.Errors = nil
	}
	if err := h.took(ctx, res, "event"); err != nil {
		return err
	}
	if err := AddFlash(ctx, res.Flash); err != nil {
		return err
	}
	return ferr
}

// HasForms reports whether the component has a form field.
func (c *Component) HasForms() bool { return len(c.formTypes) > 0 }

// NeedsChoicesCall reports whether a field of one of the component's forms has
// its choices asked of the host (the choices call).
func (c *Component) NeedsChoicesCall() bool {
	for _, f := range c.State {
		if f.Kind == KindForm && f.Form != nil {
			for _, d := range f.Form.Fields {
				if d.ChoicesCall {
					return true
				}
			}
		}
	}
	return false
}

// ChoicesBridge is a bridge whose host takes the choices call: what a
// component with a choices_call field needs (ready's "forms" cap, in a
// serving engine).
type ChoicesBridge interface {
	HostBridge
	// Choices asks the host for a form's field's choices, given the form's
	// values: what a Go form's <Field>Choices method returns.
	Choices(ctx context.Context, req ChoicesRequest) (ChoicesResult, error)
}

// ChoicesRequest is choices's params: the instance's state, the form
// field (its name in the state), the field and the form's values.
type ChoicesRequest struct {
	Component string         `json:"component"`
	Session   string         `json:"session"`
	State     map[string]any `json:"state"`
	Form      string         `json:"form"`
	Field     string         `json:"field"`
	Values    map[string]any `json:"values"`
}

// ChoicesResult is choices's result.
type ChoicesResult struct {
	Choices []FormChoice `json:"choices"`
}

// form is the instance's form of the form field name, made at its first
// use: empty, its choices asked of the host.
func (h *HostComponent) form(name string) *ui.HostForm {
	if f, ok := h.rr().hforms[name]; ok {
		return f
	}
	ht := h.def.formTypes[name]
	if ht == nil {
		return nil
	}
	f := ui.NewHostForm(ht)
	f.Choices = func(ctx context.Context, field string, values map[string]any) ([]ui.Option, error) {
		return h.askChoices(ctx, name, field, values)
	}
	f.Clean = func(ctx context.Context, field string, values map[string]any, live bool) (map[string][]string, error) {
		return h.askClean(ctx, name, field, values, live)
	}
	if h.rr().hforms == nil {
		h.rw().hforms = map[string]*ui.HostForm{}
	}
	h.rr().hforms[name] = f
	return f
}

func (h *HostComponent) askClean(ctx context.Context, form, field string, values map[string]any, live bool) (map[string][]string, error) {
	cb, ok := h.bridge.(CleanBridge)
	if !ok {
		return nil, fmt.Errorf("host: %s's form %s is checked by the host, and its host takes no clean call", h.def.Name, form)
	}
	res, err := cb.Clean(ctx, CleanRequest{Component: h.def.Name, Session: h.session, State: h.withForms(ctx, h.st()), Form: form, Field: field, Values: values, Live: live})
	if err != nil {
		return nil, err
	}
	for k, msgs := range res.Errors {
		if k != "" && h.def.formTypes[form].Spec().FieldNamed(k) == nil {
			return nil, fmt.Errorf("host: %s's clean of %s: errors for %q, which is no field of the form", h.def.Name, form, k)
		}
		for _, m := range msgs {
			if m == "" {
				return nil, fmt.Errorf("host: %s's clean of %s: an empty message for %q", h.def.Name, form, k)
			}
		}
	}
	return res.Errors, nil
}

func (h *HostComponent) askChoices(ctx context.Context, form, field string, values map[string]any) ([]ui.Option, error) {
	cb, ok := h.bridge.(ChoicesBridge)
	if !ok {
		return nil, fmt.Errorf("host: %s's form %s asks the host for %s's choices, and its host takes no choices call", h.def.Name, form, field)
	}
	res, err := cb.Choices(ctx, ChoicesRequest{Component: h.def.Name, Session: h.session, State: h.withForms(ctx, h.st()), Form: form, Field: field, Values: values})
	if err != nil {
		return nil, err
	}
	out := make([]ui.Option, 0, len(res.Choices))
	seen := map[string]bool{}
	for i, c := range res.Choices {
		if seen[c.Value] {
			return nil, fmt.Errorf("host: %s's choices for %s.%s: [%d]: the value %q twice", h.def.Name, form, field, i, c.Value)
		}
		seen[c.Value] = true
		out = append(out, c.option())
	}
	return out, nil
}

// formValue is the form field name's value as the host and the templates
// read it: the form's values and how it stands.
func (h *HostComponent) formValue(ctx context.Context, name string) map[string]any {
	f := h.form(name)
	s := f.Status(ctx)
	errs := make(map[string]any, len(s.Errors))
	for k, v := range s.Errors {
		errs[k] = v
	}
	return map[string]any{"values": f.Values(), "dirty": s.Dirty, "changed": strList(s.Changed), "touched": strList(s.Touched),
		"errors": errs, "valid": s.Valid, "submitted": s.Submitted, "saved": s.Saved}
}

func strList(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// withForms is st with the component's form fields' values: the state as
// a host call carries it, and as the templates read it.
func (h *HostComponent) withForms(ctx context.Context, st map[string]any) map[string]any {
	if h.def == nil || len(h.def.formTypes) == 0 {
		return st
	}
	out := make(map[string]any, len(st)+len(h.def.formTypes))
	maps.Copy(out, st)
	for _, name := range slices.Sorted(maps.Keys(h.def.formTypes)) {
		out[name] = h.formValue(ctx, name)
	}
	return out
}

// formOp is what a host's result does to a form: its values written, or
// the form loaded or reset.
type formOp struct {
	name   string
	values map[string]any // nil: none written
	op     string         // "", "load", "reset"
}

// takeForms takes a returned state's form fields out of m, each checked,
// for applyForms once the state is taken.
func (h *HostComponent) takeForms(m map[string]any) ([]formOp, error) {
	if h.def == nil || len(h.def.formTypes) == 0 {
		return nil, nil
	}
	var ops []formOp
	for _, name := range slices.Sorted(maps.Keys(h.def.formTypes)) {
		v, ok := m[name]
		delete(m, name)
		if !ok || v == nil {
			continue
		}
		obj, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("host: %s's state field %s is %s, and a form's is an object: {\"values\", \"op\"}", h.def.Name, name, jsonType(v))
		}
		op := formOp{name: name}
		for _, k := range slices.Sorted(maps.Keys(obj)) {
			switch {
			case k == "values":
				vals, ok := obj[k].(map[string]any)
				if !ok && obj[k] != nil {
					return nil, fmt.Errorf("host: %s's form %s: values is %s, not an object of the fields' values", h.def.Name, name, jsonType(obj[k]))
				}
				op.values = vals
			case k == "op":
				s, _ := obj[k].(string)
				if s != "load" && s != "reset" && obj[k] != nil {
					return nil, fmt.Errorf("host: %s's form %s: op %s, not \"load\" or \"reset\"", h.def.Name, name, short(mustJSON(obj[k])))
				}
				op.op = s
			case formStatusKeys[k]:
				// the engine's, as the host was given them
			default:
				return nil, fmt.Errorf("host: %s's form %s has %q: a form's state is values and op, and the engine's own members (dirty, changed, touched, errors, valid, submitted, saved)", h.def.Name, name, k)
			}
		}
		if op.op == "reset" && op.values != nil {
			if f := h.form(name); f != nil && !equalJSON(canonOf(f.Values()), canonOf(op.values)) {
				return nil, fmt.Errorf("host: %s's form %s: reset puts the loaded values back, and values sets others: one of them", h.def.Name, name)
			}
			op.values = nil
		}
		ops = append(ops, op)
	}
	return ops, nil
}

// canonOf is v as canonical JSON values, or v when it has none.
func canonOf(v any) any {
	c, err := Canon(v)
	if err != nil {
		return v
	}
	return c
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// checkForms checks a result's form ops against the forms' fields,
// without applying them: an error fails the call, the forms as they were.
func (h *HostComponent) checkForms(ops []formOp) error {
	for _, op := range ops {
		f := h.form(op.name)
		probe := ui.NewHostForm(f.Type())
		if op.values != nil {
			if err := probe.Set(op.values); err != nil {
				return fmt.Errorf("host: %s's state: %v", h.def.Name, err)
			}
		}
	}
	return nil
}

// applyForms applies a taken result's form ops.
func (h *HostComponent) applyForms(ops []formOp) {
	for _, op := range ops {
		f := h.form(op.name)
		switch op.op {
		case "load":
			vals := op.values
			if vals == nil {
				vals = f.Values()
			}
			f.Load(vals) // checked
		case "reset":
			f.Reset()
		default:
			if op.values != nil && !equalJSON(canonOf(f.Values()), canonOf(op.values)) {
				f.Set(op.values) // checked
			}
		}
	}
}

// hostRedirect is a submit's redirect: a navigate in its result, which
// the form's submit answers as a Go handler's web.Redirect.
type hostRedirect string

func (r hostRedirect) Error() string            { return "redirect to " + string(r) }
func (r hostRedirect) RedirectLocation() string { return string(r) }

// formEvent runs the host's event of a form's <ui.Form>: onSubmit (submit),
// onChange or onReset, its first argument the form's values. A submit's
// field errors (form_errors) are its form's errors; a navigate in its
// result is its redirect.
func (h *HostComponent) formEvent(ctx context.Context, form, event string, extra []any, submit bool) error {
	f := h.form(form)
	h.rw().pushed = nil
	vals := f.Values()
	if h.ups != nil {
		for name, file := range f.Files() {
			entry, _ := vals[name].(map[string]any)
			entry["ref"] = h.ups.lendFile(h.session, file)
		}
		defer h.ups.dropFiles(h.session)
	}
	args := append([]any{vals}, extra...)
	req := EventRequest{Component: h.def.Name, Session: h.session, State: h.withForms(ctx, h.st()), Event: event, Args: args, Base: base(ctx), Signals: h.signalValues()}
	if h.keepsUploads() {
		req.Uploads = h.ups.lend(h.session)
	}
	res, err := h.bridge.Event(ctx, req)
	if err != nil {
		if h.keepsUploads() {
			h.ups.settle(h.session, false)
		}
		return err
	}
	var ferr error
	if len(res.Errors) > 0 {
		if !submit {
			return fmt.Errorf("host: %s.%s: field errors answer a form's submit, and the event was the form's change", h.def.Name, event)
		}
		if _, err := h.formErrors(event, ui.Event{Type: "submit"}, res.Errors); err != nil {
			return err
		}
		ferr = ui.HostFormErrors(res.Errors)
		res.Errors = nil
	}
	var nav *Move
	if submit && ferr == nil && res.Navigate != nil && ui.LoadableURL(res.Navigate.URL) {
		nav, res.Navigate = res.Navigate, nil
	}
	err = h.took(ctx, res, "event")
	if err == nil {
		err = AddFlash(ctx, res.Flash)
	}
	if err == nil {
		err = refreshVars(ctx, h.def.vars, res.Refresh)
	}
	if h.keepsUploads() {
		h.ups.settle(h.session, err == nil && ferr == nil)
	}
	switch {
	case err != nil:
		return err
	case ferr != nil:
		return ferr
	case nav != nil:
		return hostRedirect(nav.URL)
	}
	return nil
}

// formKit is a <ui.Form>'s or a form field's kit node's form: the
// component's form a for={…} path names, and the field it names after it.
func (r *renderer) formFor(p Path) (*ui.HostForm, string, error) {
	if r.host == nil {
		return nil, "", fmt.Errorf("for={%s}: a form renders in a live component", strings.Join(p, "."))
	}
	if len(p) == 0 || len(p) > 2 {
		return nil, "", fmt.Errorf("for={%s}: a form (for={signup}) or one of its fields (for={signup.email})", strings.Join(p, "."))
	}
	if len(p) == 2 {
		// a row of a formset: the let of a <ui.FormRows>'s row slot
		for i := len(r.vars) - 1; i >= 0; i-- {
			if r.vars[i].name == p[0] {
				switch row := r.vars[i].item.(type) {
				case *ui.HostForm:
					return row, p[1], nil
				case ui.HostForm: // a slot's value, dereferenced
					return &row, p[1], nil
				}
				break
			}
		}
	}
	f := r.host.form(p[0])
	if f == nil {
		return nil, "", fmt.Errorf("for={%s}: %s isn't a form field of %s", strings.Join(p, "."), p[0], r.host.def.Name)
	}
	if len(p) == 2 {
		return f, p[1], nil
	}
	return f, "", nil
}

// formProp is a kit prop of kind form's value: the form, for a <ui.Form>;
// its field, for a <ui.Field> and the other controls.
func (r *renderer) formProp(comp string, kv KitValue) (any, error) {
	if kv.Op == nil || kv.Op.IsLit {
		return nil, fmt.Errorf("for takes a form field of the state, for={signup}, or one of its fields, for={signup.email}")
	}
	f, field, err := r.formFor(kv.Op.P)
	if err != nil {
		return nil, err
	}
	if takesForm(comp) {
		if field != "" {
			return nil, fmt.Errorf("for={%s}: <ui.Form> takes the form, for={%s}", strings.Join(kv.Op.P, "."), kv.Op.P[0])
		}
		return f.For(), nil
	}
	if field == "" {
		return nil, fmt.Errorf("for={%s}: %s takes a field of the form, for={%s.<field>}", kv.Op.P[0], comp, kv.Op.P[0])
	}
	if rs := f.Rows(field); rs != nil && comp == "ui.FormRows" {
		return rs, nil
	}
	if g := f.Group(field); g != nil && (comp == "ui.FormFieldGroup" || comp == "ui.FormLegend") {
		return g, nil
	}
	ref, ok := f.FieldFor(field)
	if !ok {
		return nil, fmt.Errorf("for={%s}: form %s has no field %s", strings.Join(kv.Op.P, "."), f.Type().Spec().Type, field)
	}
	return ref, nil
}

// formHandler is a <ui.Form>'s event prop: the host's event, run as the
// form's handler — its values first among the event's args.
func (r *renderer) formHandler(name string, kv KitValue, form string) any {
	submit := name == "onSubmit"
	h := r.host
	vals := make([]any, len(kv.Args))
	for i, o := range kv.Args {
		vals[i] = r.operand(o)
	}
	return func(ctx context.Context) error { return h.formEvent(ctx, form, kv.Event, vals, submit) }
}

// isFormTag reports whether a kit tag renders a form: <ui.Form>, or the
// <form for> element, <ui.FormElement>.
func isFormTag(comp string) bool { return comp == "ui.Form" || comp == "ui.FormElement" }

// takesForm reports whether a kit tag's for names the form itself: the form's
// tags, and a control outside it (ui.FormBound).
func takesForm(comp string) bool { return isFormTag(comp) || comp == "ui.FormBound" }

// kindForm is the kit prop kind of a for={…} naming a host form or one of
// its fields: ui.Form's, ui.Field's and the other controls' For.
const kindForm = "form"

// checkFormProp checks a kit node's for={…}: a path to a form field of
// the component's state — the form itself for a <ui.Form>, one of its
// fields for a <ui.Field> or another control.
func checkFormProp(at, comp string, v KitValue, sc *scope) error {
	if v.Op == nil || v.Op.IsLit {
		return fmt.Errorf("%s: %s's for names a form field of the state, for={signup}, or one of its fields, for={signup.email}", at, comp)
	}
	p := v.Op.P
	want := 2
	if takesForm(comp) {
		want = 1
	}
	if len(p) != want {
		if want == 1 {
			return fmt.Errorf("%s: <ui.Form> takes the form, for={%s}", at, p[0])
		}
		return fmt.Errorf("%s: %s takes a field of a form, for={%s.<field>}", at, comp, p[0])
	}
	if sc == nil {
		return nil
	}
	switch {
	case sc.slots != nil:
		return fmt.Errorf("%s: a layout renders no form: layouts are stateless (render it in the page)", at)
	case sc.tpl != nil:
		return fmt.Errorf("%s: template %s renders no form: a template has params, not state (render it in the page)", at, sc.tpl.Name)
	case slices.Contains(sc.loops, p[0]) && len(p) == 2:
		return nil // a row's field: the let of a <ui.FormRows>'s row slot, checked as it renders
	case slices.Contains(sc.loops, p[0]):
		return fmt.Errorf("%s: %s is a loop's item: for names a form field of the state", at, p[0])
	case sc.fields == nil:
		return nil
	}
	f, ok := sc.fields[p[0]]
	if !ok || f.Kind != KindForm || f.Form == nil {
		return fmt.Errorf("%s: %s isn't a form field of the component's state (kind form)", at, p[0])
	}
	if len(p) == 2 {
		if comp == "ui.FormFieldGroup" || comp == "ui.FormLegend" {
			for _, d := range f.Form.Fields {
				if d.Group == p[1] {
					return nil
				}
			}
		}
		for _, d := range f.Form.Fields {
			if d.Name == p[1] {
				if (d.Kind == "rows") != (comp == "ui.FormRows") {
					return fmt.Errorf("%s: %s is %s: %s takes %s", at, strings.Join(p, "."), map[bool]string{true: "a formset", false: "a field"}[d.Kind == "rows"], comp, map[bool]string{true: "a formset, for={signup.lines}", false: "a field of a form"}[comp == "ui.FormRows"])
				}
				return nil
			}
		}
		var names []string
		for _, d := range f.Form.Fields {
			names = append(names, d.Name)
		}
		return fmt.Errorf("%s: form %s has no field %q%s", at, f.Form.Type, p[1], didYouMean(p[1], names))
	}
	return nil
}

// FormsConfig is how a host app's forms render, app-wide: what a Go app
// sets with ui.Configure. Messages is its message catalogue by language
// ("en", "sw", "pt-BR"), each message by key — a rule's
// ("validate.required"), the form components' ("form.problem"), a
// message a host's error names, or a label's text — as forms.Messages
// holds them; the visitor's language picks one as for a Go app.
type FormsConfig struct {
	MarkRequired  bool                         `json:"mark_required,omitempty"`
	RequiredAttr  bool                         `json:"required_attr,omitempty"`
	BrowserChecks bool                         `json:"browser_checks,omitempty"`
	Messages      map[string]map[string]string `json:"messages,omitempty"`
}

func (c *FormsConfig) check() error {
	if c == nil {
		return nil
	}
	for _, lang := range slices.Sorted(maps.Keys(c.Messages)) {
		if lang == "" || strings.ContainsAny(lang, " \t,;") {
			return fmt.Errorf("messages: %q isn't a language tag (\"en\", \"pt-BR\")", lang)
		}
		for k, v := range c.Messages[lang] {
			if k == "" || v == "" {
				return fmt.Errorf("messages.%s: a message has a key and a text", lang)
			}
		}
	}
	return nil
}

// UIConfig is the forms' config as package ui takes it (ui.WithConfig):
// the zero Config for a manifest without one.
func (m *Manifest) UIConfig() ui.Config {
	c := m.Forms
	if c == nil {
		return ui.Config{}
	}
	out := ui.Config{MarkRequired: c.MarkRequired, RequiredAttr: c.RequiredAttr, BrowserChecks: c.BrowserChecks}
	if len(c.Messages) > 0 {
		tr := forms.Translations{}
		for lang, msgs := range c.Messages {
			tr[lang] = forms.Messages(maps.Clone(msgs))
		}
		out.Messages = tr
	}
	return out
}
