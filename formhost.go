package ui

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/vuka-lang/ui/v2/forms"
	"github.com/vuka-lang/vuka/v2"
	vfield "github.com/vuka-lang/vuka/v2/field"
)

// Host forms: a form declared outside Go — by an engine rendering pages
// whose code runs in another language (package live/host) — that is a Go
// form all the same. Its declaration (HostFormSpec) becomes a struct type
// built at run time, laid out as a FormFor's: its fields carry the tags a
// Go struct's would (validate:, label:, input:, msg:, …), so binding,
// checks, messages, the controls' markup, the merge rules the runtime
// applies to a form's fields, the summary, a plain POST's answers and
// everything else a <ui.Form for> does are the Go form's, by the same
// code. What a FormFor of a plain struct does on success (it empties
// unless keep), with what it requires (a plain field must be filled, an
// optional one may stay empty and is null), the host form does.

// HostFormSpec declares a host form: Type, the name the host declares it
// by ("Signup": the form's identity is "signup", as a Go form of type
// Signup's is), and its fields in order.
type HostFormSpec struct {
	Type   string
	Fields []HostFormField
	// Clean has the form's own check asked of HostForm's Clean func, after
	// every field's: a Go form's Clean method, which may name any field.
	Clean bool
}

// HostFormField is one field of a host form.
type HostFormField struct {
	// Name is the field's path in the form, its controls' name and the key
	// of its value: letters, digits and _, from a letter.
	Name string
	// Kind is its value's: "string", "int", "float", "bool", "list" (a
	// list of strings: a checkbox per choice, or a multiple select) or
	// "date" (a time as text: "2026-12-08", "2026-12-08T14:30" or an
	// RFC 3339 time; its widget "date", "datetime-local" or "time") or
	// "file" (a file the visitor sends: a ui.File, its value the file's
	// name, size and type, or null; Accept and MaxSize its tags).
	Kind string
	// Optional lets a string, int or float field stay empty: its value is
	// then null. A plain one must be filled, as a FormFor's plain field.
	Optional bool
	// The tags of a Go form's field, as written there: Validate its rules
	// ("required,max=80"), Widget its control (input: "textarea",
	// "radio", "password", …), Msg its messages by rule.
	Label, Help, Placeholder, Widget, Autocomplete, Validate string
	Msg                                                      map[string]string
	// Choices are the values it may take, a select's options or radios.
	Choices []Option
	// Dynamic has its choices asked of HostForm's Choices func whenever
	// the form needs them, with the form's current values: a field whose
	// choices follow another field's (Depends names those).
	Dynamic bool
	Depends []string
	// Clean has the field checked by HostForm's Clean func once its rules
	// passed: a Go form's Clean<Field> method.
	Clean bool
	// Accept and MaxSize are a file field's tags: what it takes, as the HTML
	// attribute lists it, and its largest size in bytes (ui.DefaultFileMax
	// when 0).
	Accept  string
	MaxSize int64
	// Rows are a rows field's row fields (kind "rows"): a formset of rows
	// of these, Min and Max bounding how many. The row fields are plain
	// fields: no choices the host gives, no host checks.
	Rows     []HostFormField
	Min, Max int
	// Group names the group of fields this one belongs to (a Go form's
	// struct field of fields, Address.Street): a <fieldset for={form.address}>
	// renders the group's fields under GroupLabel, the group's label. A
	// group is a naming and a layout: its fields are the form's.
	Group, GroupLabel string
}

// HostKinds are the kinds a host form's field takes.
var HostKinds = []string{"string", "int", "float", "bool", "list", "date", "file", "rows"}

// HostFormType is a host form's declaration, checked and built: the
// struct type its instances are (NewHostForm).
type HostFormType struct {
	spec     HostFormSpec // without its formsets, which rowDecls hold
	rowDecls []hostRowsDecl
	groups   map[string][]string // the fields of each group, by group
	t        reflect.Type        // struct{FormState FormState; VkHost *HostForm; Value struct{…}; a HostRows for each formset}
	vt       reflect.Type        // the Value struct
	ft       *formType
	names    map[string]string // by path: the Go name of the field
}

// hostRowsDecl is a formset of a host form: its name, its row type, the
// index of its HostRows field in the form's struct.
type hostRowsDecl struct {
	name     string
	label    string
	rt       *HostFormType
	field    int
	min, max int
}

// the dynamic struct's fields
const (
	hostStateField = 0
	hostRefField   = 1
	hostValueField = 2
)

var (
	hostTypes sync.Map // reflect.Type of a host form's struct → *HostFormType
	hostAttrs sync.Map // reflect.Type of its Value struct → map[string][]any, its fields' attributes
)

// isHostForm reports whether t is a host form's struct.
func isHostForm(t reflect.Type) bool {
	_, ok := hostTypes.Load(t)
	return ok
}

// hostChoices is a host form field's choices as a field attribute: what
// a model's Choices are to a Go form.
type hostChoices []Option

func (c hostChoices) Describe(s *vfield.Spec) {
	for _, o := range c {
		s.Choices = append(s.Choices, vfield.Choice{Value: o.Value, Label: o.Label})
	}
}

// NewHostFormType checks a host form's declaration and builds its type:
// an error names what is wrong (a field's kind, a rule the form doesn't
// know, a widget, a name twice), as a Go form's type would be refused.
func NewHostFormType(spec HostFormSpec) (*HostFormType, error) {
	if !isHostName(spec.Type) {
		return nil, fmt.Errorf("ui: a host form's type %q isn't a name: letters, digits and _, from a letter", spec.Type)
	}
	if len(spec.Fields) == 0 {
		return nil, fmt.Errorf("ui: host form %s declares no fields", spec.Type)
	}
	var rowFields []HostFormField
	plain := make([]HostFormField, 0, len(spec.Fields))
	for _, f := range spec.Fields {
		if f.Kind == "rows" {
			rowFields = append(rowFields, f)
		} else {
			plain = append(plain, f)
		}
	}
	spec.Fields = plain
	ht := &HostFormType{spec: spec, names: map[string]string{}, groups: map[string][]string{}}
	for _, f := range plain {
		if f.Group != "" {
			ht.groups[f.Group] = append(ht.groups[f.Group], f.Name)
		}
	}
	byGo := map[string]string{}
	var vfs []reflect.StructField
	attrs := map[string][]any{}
	for i, f := range spec.Fields {
		at := fmt.Sprintf("ui: host form %s: fields[%d]", spec.Type, i)
		if !isHostName(f.Name) || strings.HasPrefix(f.Name, "_") {
			return nil, fmt.Errorf("%s: %q isn't a field's name: letters, digits and _, from a letter", at, f.Name)
		}
		at += " (" + f.Name + ")"
		if _, dup := ht.names[f.Name]; dup {
			return nil, fmt.Errorf("%s: a second field named %s", at, f.Name)
		}
		goName := hostGoName(f.Name)
		if other, dup := byGo[goName]; dup {
			return nil, fmt.Errorf("%s: %s and %s are one name to a form (%s): rename one", at, other, f.Name, goName)
		}
		byGo[goName] = f.Name
		ht.names[f.Name] = goName
		t, err := hostKindType(f.Kind, f.Optional)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", at, err)
		}
		if f.Dynamic && len(f.Choices) > 0 {
			return nil, fmt.Errorf("%s: its choices are listed or asked for (dynamic), not both", at)
		}
		if f.Kind == "bool" && (f.Dynamic || len(f.Choices) > 0) {
			return nil, fmt.Errorf("%s: a bool field has no choices: it is a checkbox", at)
		}
		seen := map[string]bool{}
		for j, o := range f.Choices {
			if seen[o.Value] {
				return nil, fmt.Errorf("%s: choices[%d]: the value %q twice", at, j, o.Value)
			}
			seen[o.Value] = true
		}
		tag := hostTag(f)
		vfs = append(vfs, reflect.StructField{Name: goName, Type: t, Tag: tag})
		if len(f.Choices) > 0 {
			attrs[goName] = []any{hostChoices(f.Choices)}
		}
	}
	for _, f := range spec.Fields {
		for _, d := range f.Depends {
			if _, ok := ht.names[d]; !ok || d == f.Name {
				return nil, fmt.Errorf("ui: host form %s: %s depends on %q, which is no other field of the form", spec.Type, f.Name, d)
			}
		}
	}
	ht.vt = reflect.StructOf(vfs)
	hostAttrs.Store(ht.vt, attrs)
	fields := []reflect.StructField{
		{Name: "FormState", Type: formStateType},
		{Name: "VkHost", Type: reflect.TypeFor[*HostForm](), Tag: `form:"-"`},
		{Name: "Value", Type: ht.vt},
	}
	for i, f := range rowFields {
		at := fmt.Sprintf("ui: host form %s: fields[%s]", spec.Type, f.Name)
		if !isHostName(f.Name) || strings.HasPrefix(f.Name, "_") {
			return nil, fmt.Errorf("%s: %q isn't a field's name: letters, digits and _, from a letter", at, f.Name)
		}
		if _, dup := ht.names[f.Name]; dup {
			return nil, fmt.Errorf("%s: a second field named %s", at, f.Name)
		}
		for _, o := range rowFields[:i] {
			if o.Name == f.Name {
				return nil, fmt.Errorf("%s: a second field named %s", at, f.Name)
			}
		}
		if len(f.Rows) == 0 {
			return nil, fmt.Errorf("%s: a rows field declares the row's fields", at)
		}
		if f.Min < 0 || f.Max < 0 || f.Max > 0 && f.Min > f.Max {
			return nil, fmt.Errorf("%s: min %d and max %d: how many rows it takes", at, f.Min, f.Max)
		}
		for _, rf := range f.Rows {
			if rf.Kind == "rows" || rf.Kind == "file" || rf.Dynamic || rf.Clean || len(rf.Depends) > 0 {
				return nil, fmt.Errorf("%s: row field %s: a row's fields are plain (no formsets, files, host choices or host checks)", at, rf.Name)
			}
		}
		rt, err := NewHostFormType(HostFormSpec{Type: spec.Type + hostGoName(f.Name), Fields: f.Rows})
		if err != nil {
			return nil, fmt.Errorf("%s: %v", at, strings.TrimPrefix(err.Error(), "ui: "))
		}
		ht.rowDecls = append(ht.rowDecls, hostRowsDecl{name: f.Name, label: f.Label, rt: rt, field: len(fields), min: f.Min, max: f.Max})
		fields = append(fields, reflect.StructField{Name: "VkRows" + hostGoName(f.Name), Type: reflect.TypeFor[HostRows](), Tag: `form:"-"`})
	}
	ht.t = reflect.StructOf(fields)
	hostTypes.Store(ht.t, ht)
	ft, err := ht.build()
	if err != nil {
		return nil, err
	}
	ht.ft = ft
	formTypes.Store(ht.t, ft)
	return ht, nil
}

// build is the form description of the host form's type: a FormFor's,
// over its Value struct.
func (ht *HostFormType) build() (*formType, error) {
	t := ht.t
	ft := &formType{t: t, name: kebab(ht.spec.Type), byPath: map[string]*formField{}, cleans: map[string]*vuka.Method{}}
	ft.state = []int{hostStateField}
	ft.recv = []int{hostValueField}
	ft.typed = true
	vf := t.Field(hostValueField)
	ft.addFields(ht.vt, vf.Index, vf.Offset, "", "")
	ft.rowFields(t)
	for i := range ft.rows {
		if i < len(ht.rowDecls) {
			d := ht.rowDecls[i]
			ft.rows[i].path, ft.rows[i].min, ft.rows[i].max = d.name, d.min, d.max
			ft.rows[i].label = cmpOr(d.label, words(hostGoName(d.name)))
		}
	}
	if ft.err != nil {
		return nil, fmt.Errorf("ui: host form %s: %w", ht.spec.Type, unwrapWithin(ft.err))
	}
	ft.own = map[*vuka.Method]bool{}
	for _, decl := range ht.spec.Fields {
		f := ft.byPath[decl.Name]
		if f == nil {
			return nil, fmt.Errorf("ui: host form %s: no field %s", ht.spec.Type, decl.Name)
		}
		for i := range f.options {
			if i < len(decl.Choices) {
				f.options[i].Group = decl.Choices[i].Group
			}
		}
		for _, d := range decl.Depends {
			f.depends = append(f.depends, d)
		}
		if decl.Dynamic {
			m := hostChoicesMethod(t, decl.Name)
			f.choices = m
			ft.own[m] = true
			if f.inputTag == "" && f.input != "checkboxes" && f.input != "radio" {
				f.input = "select"
			}
		}
		if decl.Clean {
			m := hostCleanMethod(t, decl.Name, decl.Name)
			ft.cleans[f.path] = m
			ft.own[m] = true
		}
	}
	if ht.spec.Clean {
		ft.clean = hostCleanMethod(t, "", "")
		ft.own[ft.clean] = true
	}
	return ft, nil
}

// unwrapWithin is a field's error without the struct's name, which a
// host form's type hasn't: "Email: …" for ".Email: …".
func unwrapWithin(err error) error {
	if rest, ok := strings.CutPrefix(err.Error(), "."); ok {
		return fmt.Errorf("%s", rest)
	}
	return err
}

// hostChoicesMethod is the <Field>Choices method of a host form's dynamic
// field: it asks the form's Choices func, with the form's values.
func hostChoicesMethod(t reflect.Type, name string) *vuka.Method {
	fnType := reflect.FuncOf([]reflect.Type{reflect.PointerTo(t), reflect.TypeFor[context.Context]()},
		[]reflect.Type{optionsType, reflect.TypeFor[error]()}, false)
	fn := reflect.MakeFunc(fnType, func(in []reflect.Value) []reflect.Value {
		form := in[0].Elem()
		ctx := in[1].Interface().(context.Context)
		hf, _ := form.Field(hostRefField).Interface().(*HostForm)
		var opts []Option
		var err error
		if hf == nil || hf.Choices == nil {
			err = fmt.Errorf("the host form's field %s asks its choices of the host, and nothing asks", name)
		} else {
			opts, err = hf.Choices(ctx, name, hostValues(form.Field(hostValueField), hf.ht))
		}
		return []reflect.Value{reflect.ValueOf(opts), reflect.ValueOf(&err).Elem()}
	})
	return &vuka.Method{Method: reflect.Method{Name: hostGoName(name) + "Choices", Type: fnType, Func: fn}, Decl: fn}
}

// hostCleanMethod is the Clean<Field> method of a host form's field (the
// form's own Clean for field ""): it asks the form's Clean func, with the
// form's values, and answers what the host reported as the form's errors:
// a field's message at its path, "" at the form's own.
func hostCleanMethod(t reflect.Type, field, path string) *vuka.Method {
	fnType := reflect.FuncOf([]reflect.Type{reflect.PointerTo(t), reflect.TypeFor[context.Context]()},
		[]reflect.Type{reflect.TypeFor[error]()}, false)
	name := "Clean"
	if field != "" {
		name += hostGoName(field)
	}
	fn := reflect.MakeFunc(fnType, func(in []reflect.Value) []reflect.Value {
		form := in[0].Elem()
		ctx := in[1].Interface().(context.Context)
		hf, _ := form.Field(hostRefField).Interface().(*HostForm)
		var err error
		if hf == nil || hf.Clean == nil {
			err = fmt.Errorf("the host form asks the host to check it, and nothing asks")
		} else {
			var errs map[string][]string
			errs, err = hf.Clean(ctx, field, hostValues(form.Field(hostValueField), hf.ht), forms.Live(ctx))
			if err == nil {
				err = hostCleanErrors(errs, path)
			}
		}
		return []reflect.Value{reflect.ValueOf(&err).Elem()}
	})
	return &vuka.Method{Method: reflect.Method{Name: name, Type: fnType, Func: fn}, Decl: fn}
}

// hostCleanErrors are a Clean answer's errors as the form's: a field's
// messages at the field, the form's own under "". A field-level check's
// errors without a field are its field's (path).
func hostCleanErrors(errs map[string][]string, path string) error {
	keys := make([]string, 0, len(errs))
	for k := range errs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out forms.Errors
	for _, k := range keys {
		at := k
		if k == "" {
			at = path
		}
		for _, m := range errs[k] {
			out = append(out, forms.Error{Key: m, Path: at})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// hostTag is the struct tag of a host form's field: its declaration as a
// Go form's field would write it.
func hostTag(f HostFormField) reflect.StructTag {
	var b strings.Builder
	add := func(k, v string) {
		if v == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(k + ":" + strconv.Quote(v))
	}
	add("form", f.Name)
	add("label", f.Label)
	add("help", f.Help)
	add("placeholder", f.Placeholder)
	add("input", f.Widget)
	add("autocomplete", f.Autocomplete)
	add("validate", f.Validate)
	add("accept", f.Accept)
	if f.MaxSize > 0 {
		add("max", strconv.FormatInt(f.MaxSize, 10))
	}
	if len(f.Msg) > 0 {
		rules := make([]string, 0, len(f.Msg))
		for r := range f.Msg {
			rules = append(rules, r)
		}
		sort.Strings(rules)
		var m []string
		for _, r := range rules {
			text := strings.ReplaceAll(strings.ReplaceAll(f.Msg[r], `\`, `\\`), ",", `\,`)
			m = append(m, r+"="+text)
		}
		add("msg", strings.Join(m, ","))
	}
	return reflect.StructTag(b.String())
}

// hostKindType is the Go type of a field of kind.
func hostKindType(kind string, optional bool) (reflect.Type, error) {
	var t reflect.Type
	switch kind {
	case "string":
		t = reflect.TypeFor[string]()
		if optional {
			t = reflect.TypeFor[vuka.Option[string]]()
		}
	case "int":
		t = reflect.TypeFor[int64]()
		if optional {
			t = reflect.TypeFor[vuka.Option[int64]]()
		}
	case "float":
		t = reflect.TypeFor[float64]()
		if optional {
			t = reflect.TypeFor[vuka.Option[float64]]()
		}
	case "bool":
		if optional {
			return nil, fmt.Errorf("a bool is never optional: unticked is false")
		}
		t = reflect.TypeFor[bool]()
	case "list":
		if optional {
			return nil, fmt.Errorf("a list is optional already: none chosen is []")
		}
		t = reflect.TypeFor[[]string]()
	case "date":
		t = timeType
		if optional {
			t = reflect.TypeFor[vuka.Option[time.Time]]()
		}
	case "file":
		if optional {
			return nil, fmt.Errorf("a file field is optional unless it validates required")
		}
		t = fileType
	default:
		return nil, fmt.Errorf("kind %q, not one of %s", kind, strings.Join(HostKinds, ", "))
	}
	return t, nil
}

func isHostName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_', r < 0x80 && unicode.IsLetter(r):
		case i > 0 && r < 0x80 && unicode.IsDigit(r):
		default:
			return false
		}
	}
	return unicode.IsLetter(rune(s[0]))
}

// hostGoName is a field's name as a Go field's: full_name is FullName, so
// its label is "Full name" as a Go form's FullName's is.
func hostGoName(name string) string {
	var b strings.Builder
	for _, part := range strings.Split(name, "_") {
		if part == "" {
			continue
		}
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

// Spec is the declaration the type was built from.
func (ht *HostFormType) Spec() HostFormSpec { return ht.spec }

// FieldNamed is the form's field of that name; nil when it has none.
func (s HostFormSpec) FieldNamed(name string) *HostFormField {
	for i := range s.Fields {
		if s.Fields[i].Name == name {
			return &s.Fields[i]
		}
	}
	return nil
}

// Identity is the form's identity: its <form>'s id and its controls' ids'
// first part ("signup").
func (ht *HostFormType) Identity() string { return ht.ft.name }

// HostForm is a host form's instance: a Go form of its type, which a
// <ui.Form for={f.For()}> renders and submits as it does any.
type HostForm struct {
	ht  *HostFormType
	ptr reflect.Value // *struct{FormState; VkHost; Value}
	// Choices gives a dynamic field's choices (HostFormField.Dynamic),
	// given the form's values: the host's answer.
	Choices func(ctx context.Context, field string, values map[string]any) ([]Option, error)
	// Clean checks a form as the host does: field "" is the form's own
	// Clean, else the field's Clean<Field>, with the form's values and
	// whether the visitor is still typing (forms.Live). It answers the
	// errors by field ("" for the form's), none when the form passes.
	Clean func(ctx context.Context, field string, values map[string]any, live bool) (map[string][]string, error)
}

// NewHostForm is a new instance of the form ht, its values empty.
func NewHostForm(ht *HostFormType) *HostForm {
	f := &HostForm{ht: ht, ptr: reflect.New(ht.t)}
	f.ptr.Elem().Field(hostRefField).Set(reflect.ValueOf(f))
	for _, d := range ht.rowDecls {
		rs := f.ptr.Elem().Field(d.field).Addr().Interface().(*HostRows)
		rs.rt, rs.path, rs.min, rs.max = d.rt, d.name, d.min, d.max
	}
	return f
}

// Type is the form's type.
func (f *HostForm) Type() *HostFormType { return f.ht }

// For is the form as <ui.Form for={…}> takes it.
func (f *HostForm) For() any { return f.ptr.Interface() }

// FieldFor is the form's field at path as <ui.Field for={…}> takes it;
// false when the form has no such field.
func (f *HostForm) FieldFor(path string) (FieldRef, bool) {
	fl := f.ht.ft.byPath[path]
	if fl == nil || fl.group {
		return FieldRef{}, false
	}
	v := f.ptr.Elem().FieldByIndex(fl.index)
	return For(v.Addr().Interface(), f.ptr.Interface()), true
}

func (f *HostForm) state() *formState { return attachForm(f.ptr) }

// Values are the form's values by field: a string, a number, a bool, a
// list of strings, or null (an optional field left empty).
func (f *HostForm) Values() map[string]any {
	out := hostValues(f.ptr.Elem().Field(hostValueField), f.ht)
	for _, d := range f.ht.rowDecls {
		out[d.name] = f.rows(d).Values()
	}
	return out
}

func (f *HostForm) rows(d hostRowsDecl) *HostRows {
	return f.ptr.Elem().Field(d.field).Addr().Interface().(*HostRows)
}

// Rows is the form's formset of that name; nil when it has none.
func (f *HostForm) Rows(name string) *HostRows {
	for _, d := range f.ht.rowDecls {
		if d.name == name {
			return f.rows(d)
		}
	}
	return nil
}

// setRows writes the formsets values names: each key a rows field's list.
func (f *HostForm) setRows(values map[string]any) error {
	for _, d := range f.ht.rowDecls {
		v, ok := values[d.name]
		if !ok {
			continue
		}
		list, ok := v.([]any)
		if !ok && v != nil {
			return fmt.Errorf("form %s's %s: %s, not a list of rows", f.ht.spec.Type, d.name, hostJSONType(v))
		}
		if err := f.rows(d).set(list); err != nil {
			return fmt.Errorf("form %s's %s: %v", f.ht.spec.Type, d.name, err)
		}
	}
	return nil
}

func (f *HostForm) isRows(name string) bool {
	for _, d := range f.ht.rowDecls {
		if d.name == name {
			return true
		}
	}
	return false
}

func hostValues(v reflect.Value, ht *HostFormType) map[string]any {
	out := make(map[string]any, len(ht.spec.Fields))
	for _, d := range ht.spec.Fields {
		fv := v.FieldByName(ht.names[d.Name])
		out[d.Name] = hostJSON(fv)
	}
	return out
}

// hostTime is a date field's value as text: the day alone when it holds
// no time of day, else to the minute, as a Go form's date control shows
// it; null when empty.
func hostTime(t time.Time) any {
	switch {
	case t.IsZero():
		return nil
	case t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0:
		return t.Format(time.DateOnly)
	}
	return t.Format("2006-01-02T15:04")
}

var hostTimeLayouts = []string{time.DateOnly, "2006-01-02T15:04", "2006-01-02T15:04:05", time.RFC3339, "15:04"}

func parseHostTime(s string) (time.Time, bool) {
	for _, layout := range hostTimeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func hostJSON(v reflect.Value) any {
	switch {
	case isOption(v.Type()):
		val, ok := optionParts(v)
		if !ok.Bool() {
			return nil
		}
		return hostJSON(val)
	case v.Type() == timeType:
		return hostTime(v.Interface().(time.Time))
	case v.Type() == fileType:
		f := v.Interface().(File)
		if f.Empty() {
			return nil
		}
		return map[string]any{"name": f.Name(), "size": float64(f.Size()), "type": f.ContentType()}
	case v.Kind() == reflect.String:
		return v.String()
	case v.Kind() == reflect.Int64:
		return float64(v.Int())
	case v.Kind() == reflect.Float64:
		return v.Float()
	case v.Kind() == reflect.Bool:
		return v.Bool()
	case v.Kind() == reflect.Slice:
		out := make([]any, v.Len())
		for i := range out {
			out[i] = v.Index(i).String()
		}
		return out
	}
	return nil
}

// Files are the files the form's file fields hold, by field; a field with
// none is left out.
func (f *HostForm) Files() map[string]File {
	var out map[string]File
	v := f.ptr.Elem().Field(hostValueField)
	for _, d := range f.ht.spec.Fields {
		if d.Kind != "file" {
			continue
		}
		if file := v.FieldByName(f.ht.names[d.Name]).Interface().(File); !file.Empty() {
			if out == nil {
				out = map[string]File{}
			}
			out[d.Name] = file
		}
	}
	return out
}

// Set writes values into the form's fields, as Go code assigning a form's
// fields does: a field not in values keeps its value. The browser's
// controls take a value that changed, the focused one aside.
func (f *HostForm) Set(values map[string]any) error {
	v := f.ptr.Elem().Field(hostValueField)
	nv := reflect.New(v.Type()).Elem()
	nv.Set(v)
	if err := f.fill(nv, values); err != nil {
		return err
	}
	if err := f.setRows(values); err != nil {
		return err
	}
	v.Set(nv)
	return nil
}

func (f *HostForm) fill(v reflect.Value, values map[string]any) error {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		goName, ok := f.ht.names[k]
		if !ok && f.isRows(k) {
			continue
		}
		if !ok {
			return fmt.Errorf("form %s has no field %q", f.ht.spec.Type, k)
		}
		if err := setHostValue(v.FieldByName(goName), values[k]); err != nil {
			return fmt.Errorf("form %s's %s: %v", f.ht.spec.Type, k, err)
		}
	}
	return nil
}

func setHostValue(dst reflect.Value, x any) error {
	if isOption(dst.Type()) {
		val, ok := optionParts(dst)
		if x == nil {
			val.SetZero()
			ok.SetBool(false)
			return nil
		}
		if err := setHostValue(val, x); err != nil {
			return err
		}
		ok.SetBool(true)
		return nil
	}
	if x == nil {
		dst.SetZero()
		return nil
	}
	if dst.Type() == fileType {
		if _, ok := x.(map[string]any); !ok {
			return fmt.Errorf("%s, not a file's {name, size, type} or null", hostJSONType(x))
		}
		return nil // the visitor's file as the host was given it: a host clears one with null, never sets it
	}
	if dst.Type() == timeType {
		s, ok := x.(string)
		if !ok {
			return fmt.Errorf("%s, not a date as text", hostJSONType(x))
		}
		if s == "" {
			dst.SetZero()
			return nil
		}
		t, ok := parseHostTime(s)
		if !ok {
			return fmt.Errorf("%q isn't a date: 2026-12-08, 2026-12-08T14:30 or an RFC 3339 time", s)
		}
		dst.Set(reflect.ValueOf(t))
		return nil
	}
	switch dst.Kind() {
	case reflect.String:
		s, ok := x.(string)
		if !ok {
			return fmt.Errorf("%s, not a string", hostJSONType(x))
		}
		dst.SetString(s)
	case reflect.Int64:
		n, ok := x.(float64)
		if !ok || n != math.Trunc(n) || math.Abs(n) >= 1<<53 {
			return fmt.Errorf("%s, not a whole number", hostJSONType(x))
		}
		dst.SetInt(int64(n))
	case reflect.Float64:
		n, ok := x.(float64)
		if !ok {
			return fmt.Errorf("%s, not a number", hostJSONType(x))
		}
		dst.SetFloat(n)
	case reflect.Bool:
		b, ok := x.(bool)
		if !ok {
			return fmt.Errorf("%s, not true or false", hostJSONType(x))
		}
		dst.SetBool(b)
	case reflect.Slice:
		l, ok := x.([]any)
		if !ok {
			return fmt.Errorf("%s, not a list of strings", hostJSONType(x))
		}
		out := make([]string, len(l))
		for i, e := range l {
			s, ok := e.(string)
			if !ok {
				return fmt.Errorf("[%d] is %s, not a string", i, hostJSONType(e))
			}
			out[i] = s
		}
		dst.Set(reflect.ValueOf(out))
	}
	return nil
}

func hostJSONType(x any) string {
	switch x.(type) {
	case string:
		return "a string"
	case float64:
		return "a number"
	case bool:
		return "a bool"
	case []any:
		return "a list"
	case map[string]any:
		return "an object"
	case nil:
		return "null"
	}
	return fmt.Sprintf("%T", x)
}

// Load makes values the record the form edits, as FormFor.Load does: the
// values the form compares with (Dirty, Changed) and Reset goes back to,
// a field values leaves out empty; its errors and what the visitor used
// start afresh, and the browser's controls take every value, the one being
// typed in too. Loaded during a submit, the form keeps the values instead
// of emptying when the submit succeeds.
func (f *HostForm) Load(values map[string]any) error {
	rec := reflect.New(f.ht.vt).Elem()
	if err := f.fill(rec, values); err != nil {
		return err
	}
	st := f.state()
	form := f.ptr.Elem()
	for _, d := range f.ht.rowDecls {
		if _, ok := values[d.name]; !ok {
			f.rows(d).rowsClear()
		}
	}
	if err := f.setRows(values); err != nil {
		return err
	}
	form.Field(hostValueField).Set(rec)
	p := reflect.New(f.ht.vt)
	p.Elem().Set(rec)
	st.record = p
	st.load(form, p)
	if st.submitting {
		st.saved = true
	}
	return nil
}

// Reset puts the loaded values back and clears the errors, as
// FormState.Reset does: the browser's controls take every value.
func (f *HostForm) Reset() {
	f.state()
	f.ptr.Elem().Field(hostStateField).Addr().Interface().(*FormState).Reset()
	if st := f.state(); st.submitting {
		st.saved = true
	}
}

// HostFormStatus is what a host form knows of how it stands: what its
// FormState's methods report of a Go form.
type HostFormStatus struct {
	// Dirty: some field differs from the values loaded, or first rendered.
	Dirty bool `json:"dirty"`
	// Changed and Touched are the fields that differ, and the ones the
	// visitor used, in the form's order.
	Changed []string `json:"changed"`
	Touched []string `json:"touched"`
	// Errors are the messages the form shows, by field ("" for the form's
	// own): what ErrorOf reads.
	Errors map[string]string `json:"errors"`
	// Valid: the form's last check found nothing wrong.
	Valid     bool `json:"valid"`
	Submitted bool `json:"submitted"`
	// Saved: the last submit succeeded, in the last 2 seconds.
	Saved bool `json:"saved"`
}

// Status is how the form stands, its messages in ctx's language.
func (f *HostForm) Status(ctx context.Context) HostFormStatus {
	st := f.state()
	form := f.ptr.Elem()
	s := HostFormStatus{Dirty: st.dirty(form), Changed: []string{}, Touched: []string{}, Errors: map[string]string{},
		Valid: len(st.all()) == 0, Submitted: st.submitted, Saved: time.Now().Before(st.savedUntil)}
	if ctx == nil {
		ctx = context.Background()
	}
	mctx := messageCtx(ctx)
	for _, fl := range st.ft.fields {
		if fl.group {
			continue
		}
		if st.base.IsValid() && !sameValue(valueOf(form, fl), valueOf(st.base, fl)) {
			s.Changed = append(s.Changed, fl.path)
		}
		if st.used[fl.path] {
			s.Touched = append(s.Touched, fl.path)
		}
		if e, ok := st.visible(fl.path); ok {
			s.Errors[fl.path] = forms.Text(mctx, e, fl.label)
		}
	}
	var own []string
	for _, e := range st.failed {
		if e.Path == "" || st.ft.byPath[e.Path] == nil {
			own = append(own, forms.Text(mctx, e, ""))
		}
	}
	if len(own) > 0 {
		s.Errors[""] = strings.Join(slices.Compact(own), " ")
	}
	return s
}

// HostFormErrors are errors of a host form's fields and its own, by
// field ("" for the form's): what a host's submit handler answers with.
// Returned by the submit a <ui.Form> runs, they show as a Go submit
// handler's SetError and Fail do: a field's first message at the field,
// the form's in its summary.
func HostFormErrors(errs map[string][]string) error {
	keys := make([]string, 0, len(errs))
	for k := range errs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out forms.Errors
	for _, k := range keys {
		msgs := errs[k]
		if len(msgs) == 0 {
			continue
		}
		if k == "" {
			for _, m := range msgs {
				out = append(out, forms.Error{Key: m})
			}
			continue
		}
		out = append(out, forms.Error{Path: k, Key: msgs[0]})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// A HostGroup is a group of a host form's fields, which a <fieldset
// for={form.address}> lays out: a legend and the group's fields.
type HostGroup struct {
	Name, Label string
	Fields      []FieldRef
}

// Group is the form's group of fields of that name; nil when it has none.
func (f *HostForm) Group(name string) *HostGroup {
	names, ok := f.ht.groups[name]
	if !ok {
		return nil
	}
	g := &HostGroup{Name: name}
	for _, d := range f.ht.spec.Fields {
		if d.Group == name && g.Label == "" {
			g.Label = d.GroupLabel
		}
	}
	if g.Label == "" {
		g.Label = words(hostGoName(name))
	}
	for _, n := range names {
		if ref, ok := f.FieldFor(n); ok {
			g.Fields = append(g.Fields, ref)
		}
	}
	return g
}

// StructType is the struct type a host form's instances are: what a handler
// taking the form as its last parameter is a pointer to.
func (ht *HostFormType) StructType() reflect.Type { return ht.t }

// HostFormOf is the host form a pointer to a host form's struct is: the
// form a row's submit was bound into.
func HostFormOf(ptr any) (*HostForm, bool) {
	v := reflect.ValueOf(ptr)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return nil, false
	}
	hti, ok := hostTypes.Load(v.Type().Elem())
	if !ok {
		return nil, false
	}
	f := &HostForm{ht: hti.(*HostFormType), ptr: v}
	v.Elem().Field(hostRefField).Set(reflect.ValueOf(f))
	for _, d := range f.ht.rowDecls {
		rs := v.Elem().Field(d.field).Addr().Interface().(*HostRows)
		rs.rt, rs.path, rs.min, rs.max = d.rt, d.name, d.min, d.max
	}
	return f, true
}
