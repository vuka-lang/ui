package ui

import (
	"context"
	"encoding"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/vuka-lang/ui/v2/forms"
	"github.com/vuka-lang/vuka/v2"
	vfield "github.com/vuka-lang/vuka/v2/field"
)

// formType is what a form struct (one embedding FormState) declares: its
// fields in order, each with its path, label, control and rules, and its
// Clean methods.
type formType struct {
	t       reflect.Type
	name    string  // the type's name in kebab case: an id's first part ("signup")
	state   []int   // the FormState field's index
	stateAt uintptr // and its offset in the struct
	fields  []*formField
	byPath  map[string]*formField
	clean   *vuka.Method            // Clean(ctx, deps…) error
	cleans  map[string]*vuka.Method // Clean<Field>, by path
	recv    []int                   // the index of the value the methods are of: nil for the form, Value's for a ModelForm
	files   bool                    // a File field: the form posts as multipart
	typed   bool                    // a FormFor's: its fields' types decide what is required
	key     []int                   // a FormFor's: its record's primary key, within the record
	forType reflect.Type            // a form type embedding a FormFor: the FormFor's type (nil for the FormFor itself)
	forAt   uintptr                 // and its offset in the form type
	init    *vuka.Method            // the form type's Init(ctx, deps…) error: run as the form is created, and by Load
	own     map[*vuka.Method]bool   // the methods declared by the form type, called on it rather than on T
	meta    map[string][]any        // a form type's: the attributes of its ui.Meta members, by the name of T's field each describes
	rows    []rowField              // a form type's ui.Rows fields
	parts   sync.Map                // path → *widgetInfo: the fields a widget of several inputs (Format, Parse) rendered
	err     error
}

// formField is one field of a form: a value the visitor edits (a leaf), or a
// struct holding more (a group, its fields' paths under its own).
type formField struct {
	path   string // dotted, as every error and id names it: "email", "address.city"
	goName string // its Go name ("Email"), and its Go path's ("Address.City")
	goPath string
	index  []int   // from the form struct
	offset uintptr // from the form struct's start
	typ    reflect.Type
	group  bool // a struct of fields: a fieldset

	label, help, placeholder string
	input                    string // the input: tag, or what the type gives ("text", "checkbox", "date", …)
	inputTag                 string // the input: tag as written
	autocomplete             string
	inputmode                string
	raw                      bool // whitespace kept: trim:"-", or a password or code
	rules                    []rule
	msgs                     map[string]string // the msg: tag, rule → key
	fileMax                  int64             // a File's largest size (max:)
	accept                   string            // what a File takes (accept:)
	choices                  *vuka.Method      // <Field>Choices
	depends                  []string          // the paths of the fields its choices follow (depends:)
	tag                      reflect.StructTag
	options                  []Option          // the choices its attributes give (orm.Char{Choices}, ui.OneOf)
	needsInput               bool              // a number a FormFor requires: its input may not be left empty
	lower                    bool              // its text is lowercased as it is bound
	validators               []func(any) error // its attributes' Validate methods
	checkers                 []vfield.Checker  // its attributes' checks needing the server, run on submit
	fixed                    string            // why it is never a FormFor's field: "the record's primary key", …
	key                      bool              // the record's primary key
	disabled, readOnly       bool              // shown but never set by a submit (ui.Spec)
	dflt                     reflect.Value     // a new record's starting value (a column's default); invalid for none
	widget                   reflect.Value     // its widget, @ui.Spec{Widget: …}'s; invalid for none
	related                  bool              // an orm.FK: its choices are its model's rows
}

var (
	formStateType   = reflect.TypeFor[FormState]()
	textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()
	formTypes       sync.Map // reflect.Type → *formType
)

// formTypeOf is t's form description; t is a struct embedding FormState.
func formTypeOf(t reflect.Type) *formType {
	if v, ok := formTypes.Load(t); ok {
		return v.(*formType)
	}
	ft := buildFormType(t)
	v, _ := formTypes.LoadOrStore(t, ft)
	return v.(*formType)
}

// IsFormField reports whether a component's field of type t holds a form
// (a struct embedding FormState, or a pointer to one): the component's own
// state, which a parent's render doesn't set again as it does its other
// props.
func IsFormField(t reflect.Type) bool { return isForm(derefType(t)) }

// isForm reports whether t is a struct embedding FormState.
func isForm(t reflect.Type) bool {
	if t.Kind() != reflect.Struct {
		return false
	}
	f, ok := t.FieldByName("FormState")
	return ok && f.Type == formStateType && (f.Anonymous || isHostForm(t))
}

func buildFormType(t reflect.Type) *formType {
	ft := &formType{t: t, name: kebab(t.Name()), byPath: map[string]*formField{}, cleans: map[string]*vuka.Method{}}
	sf, _ := t.FieldByName("FormState")
	ft.state = sf.Index
	ft.stateAt, _ = offsetOf(t, sf.Index)
	pt := reflect.PointerTo(t)
	if pt.Implements(modelFormType) {
		// a ModelForm: the fields and methods are its Value's, a model's
		vf, _ := t.FieldByName("Value")
		ft.name, ft.recv = kebab(vf.Type.Name()), vf.Index
		ft.typed = pt.Implements(formForType)
		if vf.Type.Kind() != reflect.Struct {
			ft.err = fmt.Errorf("ui: a form edits a struct's fields, not a %s", vf.Type)
			return ft
		}
		vfAt, direct := offsetOf(t, vf.Index)
		if ft.typed && len(vf.Index) > 1 {
			ft.formHooks(t, vf.Index[:len(vf.Index)-1], direct)
			ft.rowFields(t)
			ft.metaOf(t, vf.Type)
		}
		ft.addFields(vf.Type, vf.Index, vfAt, "", "")
		for name := range ft.meta {
			if ft.err == nil {
				ft.err = fmt.Errorf("ui: %s.%s is a ui.Meta, which describes %s's field of the same name, and %[3]s has no field %[2]s", t.Name(), name, vf.Type.Name())
			}
		}
		for _, f := range ft.fields {
			if f.key && ft.key == nil {
				ft.key = f.index[len(vf.Index):]
			}
		}
		pt = reflect.PointerTo(vf.Type)
	} else {
		ft.addFields(t, nil, 0, "", "")
	}
	ft.methods(pt, false)
	if ft.forType != nil {
		ft.methods(reflect.PointerTo(t), true)
	}
	for _, f := range ft.fields {
		for _, d := range strings.Fields(strings.ReplaceAll(f.tag.Get("depends"), ",", " ")) {
			if p := ft.byGoPath(strings.ReplaceAll(d, ".", "")); p != nil && p != f {
				f.depends = append(f.depends, p.path)
			} else if ft.err == nil {
				ft.err = fmt.Errorf("ui: %s.%s: depends:%q names no field of the form", t.Name(), f.goPath, d)
			}
		}
	}
	return ft
}

var metaType = reflect.TypeFor[Meta]()

// metaOf records the attributes of a form type's ui.Meta members: each
// describes T's (vt's) field of its name in this form.
func (ft *formType) metaOf(t, vt reflect.Type) {
	attrs := vuka.FieldAttrsOf(t)
	for i := range t.NumField() {
		if sf := t.Field(i); sf.Type == metaType {
			if ft.meta == nil {
				ft.meta = map[string][]any{}
			}
			ft.meta[sf.Name] = attrs[sf.Name]
		}
	}
}

// offsetOf is the offset of the field at index in t, and whether it is in
// t's own memory: no embedded pointer on the way.
func offsetOf(t reflect.Type, index []int) (uintptr, bool) {
	var off uintptr
	for _, i := range index {
		if t.Kind() != reflect.Struct {
			return 0, false
		}
		f := t.Field(i)
		off += f.Offset
		t = f.Type
	}
	return off, true
}

// methods records the form's methods of pt: Clean, Clean<Field> and
// <Field>Choices. own: pt is a form type's, whose own methods are called
// on it, and which may not declare one its T does too.
func (ft *formType) methods(pt reflect.Type, own bool) {
	var promoted reflect.Type
	if own {
		promoted = reflect.PointerTo(ft.forType)
	}
	set := func(slot **vuka.Method, m vuka.Method) {
		if own {
			if *slot != nil && ft.err == nil {
				ft.err = fmt.Errorf("ui: %s.%s and %s.%[2]s: a form type and its T declare the same method; keep one", ft.t.Name(), m.Name, ft.t.FieldByIndex(ft.recv).Type.Name())
			}
			if ft.own == nil {
				ft.own = map[*vuka.Method]bool{}
			}
			ft.own[&m] = true
		}
		*slot = &m
	}
	for _, m := range vuka.Methods(pt) {
		if ft.recv == nil && (hasMethod(formStateType, m.Name) || hasMethod(reflect.PointerTo(formStateType), m.Name)) {
			continue
		}
		if promoted != nil && hasMethod(promoted, m.Name) {
			continue // the FormFor's
		}
		switch name := m.Name; {
		case own && name == "Init":
			if !hookShape(m.Type) {
				if ft.err == nil {
					ft.err = fmt.Errorf("ui: %s.Init is the form type's Init hook: want func (f *%[1]s) Init(ctx context.Context, deps…) error", ft.t.Name())
				}
				continue
			}
			ft.init = &m
		case name == "Clean":
			set(&ft.clean, m)
		case strings.HasPrefix(name, "Clean"):
			if f := ft.byGoPath(strings.TrimPrefix(name, "Clean")); f != nil && !f.group {
				slot := ft.cleans[f.path]
				set(&slot, m)
				ft.cleans[f.path] = slot
			}
		case strings.HasSuffix(name, "Choices"):
			if f := ft.byGoPath(strings.TrimSuffix(name, "Choices")); f != nil && !f.group {
				set(&f.choices, m)
				if f.inputTag == "" && f.input != "checkboxes" {
					f.input = "select"
				}
			}
		}
	}
}

// hasMethod reports whether t has the exported method name.
func hasMethod(t reflect.Type, name string) bool {
	_, ok := vuka.MethodByName(t, name)
	return ok
}

// hookShape reports whether a method type (its receiver first) takes a
// context first and returns an error.
func hookShape(t reflect.Type) bool {
	return t.NumIn() >= 2 && t.In(1) == reflect.TypeFor[context.Context]() && t.NumOut() == 1 && t.Out(0) == reflect.TypeFor[error]()
}

// formHooks records a form type embedding a FormFor (at index): where the
// FormFor is.
func (ft *formType) formHooks(t reflect.Type, index []int, direct bool) {
	if !direct {
		ft.err = fmt.Errorf("ui: %s embeds a pointer to its ui.FormFor: embed the FormFor itself", t.Name())
		return
	}
	ft.forType = t.FieldByIndex(index).Type
	ft.forAt, _ = offsetOf(t, index)
}

// recvOf is the value form's method m is called on: the form type for its
// own methods, else what receiver says.
func (ft *formType) recvOf(m *vuka.Method, form reflect.Value) reflect.Value {
	if ft.own[m] {
		return form.Addr()
	}
	return ft.receiver(form)
}

// isParent reports whether other fields' choices depend on the field at
// path (depends:).
func (ft *formType) isParent(path string) bool {
	for _, f := range ft.fields {
		if slices.Contains(f.depends, path) {
			return true
		}
	}
	return false
}

// receiver is the value a form's methods are called on: the form, or a
// ModelForm's Value.
func (ft *formType) receiver(form reflect.Value) reflect.Value {
	if ft.recv == nil {
		return form.Addr()
	}
	return form.FieldByIndex(ft.recv).Addr()
}

// byGoPath is the field a method's name names: Email for CleanEmail,
// AddressCity for CleanAddressCity (its Go path without the dots).
func (ft *formType) byGoPath(name string) *formField {
	for _, f := range ft.fields {
		if strings.ReplaceAll(f.goPath, ".", "") == name {
			return f
		}
	}
	return nil
}

func (ft *formType) addFields(t reflect.Type, index []int, offset uintptr, path, goPath string) {
	attrs := vuka.FieldAttrsOf(t)
	if a, ok := hostAttrs.Load(t); ok { // a host form's (formhost.go)
		attrs = a.(map[string][]any)
	}
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if sf.Type == formStateType || !sf.IsExported() && !sf.Anonymous {
			continue
		}
		idx := append(append([]int(nil), index...), i)
		name, _, _ := strings.Cut(sf.Tag.Get("form"), ",")
		if name == "-" {
			continue
		}
		if sf.Anonymous {
			// an embedded struct's fields are the form's own
			if st := sf.Type; st.Kind() == reflect.Struct && !isLeaf(st) {
				ft.addFields(st, idx, offset+sf.Offset, path, goPath)
			}
			continue
		}
		if name == "" {
			name = lowerCamel(sf.Name)
		}
		f := &formField{
			path: joinPath(path, name), goName: sf.Name, goPath: joinPath(goPath, sf.Name),
			index: idx, offset: offset + sf.Offset, typ: sf.Type, tag: sf.Tag,
			label: sf.Tag.Get("label"), help: sf.Tag.Get("help"), placeholder: sf.Tag.Get("placeholder"),
		}
		if f.label == "" {
			f.label = words(sf.Name)
		}
		rules, err := parseRules(sf.Tag.Get("validate"))
		if err != nil && ft.err == nil {
			ft.err = within(t.Name()+"."+sf.Name, err)
		}
		f.rules = rules
		if m := sf.Tag.Get("msg"); m != "" {
			f.msgs = parseMsgs(m)
		}
		var form []any
		if goPath == "" && ft.meta != nil {
			var ok bool
			if form, ok = ft.meta[sf.Name]; ok {
				delete(ft.meta, sf.Name)
			}
		}
		if err := ft.describe(f, sf, attrs[sf.Name], form); err != nil && ft.err == nil {
			ft.err = within(t.Name()+"."+sf.Name, err)
		}
		if base := derefType(sf.Type); base.Kind() == reflect.Struct && !isLeaf(base) {
			f.group = true
			ft.fields = append(ft.fields, f)
			ft.byPath[f.path] = f
			if sf.Type.Kind() == reflect.Struct {
				ft.addFields(sf.Type, idx, f.offset, f.path, f.goPath)
			}
			continue
		}
		if derefType(sf.Type) == fileType {
			if sf.Type != fileType && ft.err == nil {
				ft.err = fmt.Errorf("ui: %s.%s: a file field is a ui.File, not %s", t.Name(), sf.Name, sf.Type)
			}
			if err := f.fileSpec(sf); err != nil && ft.err == nil {
				ft.err = within(t.Name()+"."+sf.Name, err)
			}
			ft.files = true
		} else {
			f.control(sf)
		}
		if f.options != nil && f.inputTag == "" && f.input != "checkboxes" {
			f.input = "select"
		}
		ft.fields = append(ft.fields, f)
		ft.byPath[f.path] = f
	}
}

// parseMsgs reads a msg: tag, rule=message entries separated by commas. A
// comma ends a message only when the next entry's rule= follows it (spaces
// between allowed), so a message may hold commas: msg:"required=Enter your
// name, as on your ID,max=Too long". \, is a comma that would otherwise
// end it ("…, max=…" in a message's own text), \\ a backslash.
func parseMsgs(tag string) map[string]string {
	out := map[string]string{}
	var b strings.Builder
	rule := ""
	flush := func() {
		if rule != "" {
			out[rule] = strings.TrimSpace(b.String())
		}
		b.Reset()
	}
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		switch {
		case c == '\\' && i+1 < len(tag) && (tag[i+1] == ',' || tag[i+1] == '\\'):
			i++
			b.WriteByte(tag[i])
		case rule == "" && c == '=':
			rule = strings.TrimSpace(b.String())
			b.Reset()
		case c == ',' && (rule == "" || msgRuleAt(tag[i+1:])):
			flush()
			rule = ""
		default:
			b.WriteByte(c)
		}
	}
	flush()
	return out
}

// msgRuleAt reports whether s starts with a msg: entry's rule= (after
// spaces): a name of letters, digits and _, then =.
func msgRuleAt(s string) bool {
	s = strings.TrimLeft(s, " ")
	n := 0
	for n < len(s) && (s[n] == '_' || 'a' <= s[n] && s[n] <= 'z' || 'A' <= s[n] && s[n] <= 'Z' || n > 0 && '0' <= s[n] && s[n] <= '9') {
		n++
	}
	return n > 0 && n < len(s) && s[n] == '='
}

func derefType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// isLeaf reports whether a struct type is one value, not a group of fields:
// a time.Time, a TextUnmarshaler.
func isLeaf(t reflect.Type) bool {
	return t == timeType || t == fileType || isOption(t) || reflect.PointerTo(t).Implements(textUnmarshaler)
}

// control decides a field's input, autocomplete and inputmode from its
// tags, type and name.
func (f *formField) control(sf reflect.StructField) {
	input := cmpOr(sf.Tag.Get("input"), f.inputTag)
	f.inputTag = input
	base := valueType(f.typ)
	f.related = base.Implements(relatedType)
	if input == "" {
		switch {
		case f.related:
			input = "select"
		case base == timeType:
			input = "date"
		case base.Kind() == reflect.Bool:
			input = "checkbox"
		case base.Kind() == reflect.Slice && base.Elem().Kind() != reflect.Uint8:
			input = "checkboxes"
		case base.Kind() == reflect.String && (f.hasRule("email") || strings.EqualFold(sf.Name, "email")):
			input = "email"
		default:
			input = "text"
		}
	}
	f.input = input
	switch input {
	case "password", "new-password", "current-password", "one-time-code":
		f.raw = true
	}
	if t := sf.Tag.Get("trim"); t == "-" {
		f.raw = true
	}
	switch {
	case input == "numeric":
		f.inputmode = "numeric"
	case input == "text" && isInt(base):
		f.inputmode = "numeric"
	case input == "text" && isFloat(base):
		f.inputmode = "decimal"
	}
	f.autocomplete = cmpOr(sf.Tag.Get("autocomplete"), f.autocomplete)
	if f.autocomplete == "" {
		f.autocomplete = inferAutocomplete(sf.Name, input)
	}
}

func (f *formField) hasRule(name string) bool {
	for _, r := range f.rules {
		if r.name == name {
			return true
		}
	}
	return false
}

func (f *formField) rule(name string) (rule, bool) {
	for _, r := range f.rules {
		if r.name == name {
			return r, true
		}
	}
	return rule{}, false
}

// required reports whether the field must be filled.
func (f *formField) required() bool { return f.hasRule("required") || f.needsInput }

// hasChoices reports whether the field's value is one of choices: its
// <Field>Choices method's, or its attributes'.
func (f *formField) hasChoices() bool { return f.choices != nil || f.options != nil || f.related }

// htmlType is the type attribute an <input> for the field has.
func (f *formField) htmlType() string {
	switch f.input {
	case "password", "new-password", "current-password":
		return "password"
	case "one-time-code", "numeric", "text", "select", "textarea":
		return "text"
	case "checkboxes":
		return "checkbox"
	}
	return f.input
}

func isInt(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

func isFloat(t reflect.Type) bool { return t.Kind() == reflect.Float32 || t.Kind() == reflect.Float64 }

// inferAutocomplete is the autocomplete token a field's name and input
// suggest (WCAG 1.3.5); "" when none fits.
func inferAutocomplete(name, input string) string {
	switch input {
	case "password", "current-password":
		return "current-password"
	case "new-password":
		return "new-password"
	case "one-time-code":
		return "one-time-code"
	case "email":
		return "email"
	case "tel":
		return "tel"
	}
	switch strings.ToLower(name) {
	case "name", "fullname":
		return "name"
	case "firstname", "givenname", "forename":
		return "given-name"
	case "lastname", "familyname", "surname":
		return "family-name"
	case "username", "login":
		return "username"
	case "phone", "telephone", "mobile", "tel":
		return "tel"
	case "postcode", "zip", "zipcode", "postalcode":
		return "postal-code"
	case "country":
		return "country"
	case "city", "town":
		return "address-level2"
	case "address", "street", "streetaddress":
		return "street-address"
	case "organization", "organisation", "company":
		return "organization"
	case "birthday", "birthdate", "dob", "dateofbirth":
		return "bday"
	case "website", "url", "homepage":
		return "url"
	}
	return ""
}

// lowerCamel is a Go name as a path element: Email is email, FirstName
// firstName, URL url, UserID userID.
func lowerCamel(s string) string {
	r := []rune(s)
	i := 0
	for i < len(r) && unicode.IsUpper(r[i]) {
		i++
	}
	switch {
	case i == 0:
		return s
	case i == len(r):
		return strings.ToLower(s)
	case i > 1:
		i-- // URLPath: the P starts the next word
	}
	return strings.ToLower(string(r[:i])) + string(r[i:])
}

// words is a Go name as a label: FirstName is "First name", UserID "User ID".
func words(s string) string {
	var out []string
	r := []rune(s)
	start := 0
	for i := 1; i <= len(r); i++ {
		if i == len(r) || unicode.IsUpper(r[i]) && (!unicode.IsUpper(r[i-1]) || i+1 < len(r) && unicode.IsLower(r[i+1])) {
			out = append(out, string(r[start:i]))
			start = i
		}
	}
	for i := 1; i < len(out); i++ {
		if strings.ToUpper(out[i]) != out[i] || utf8.RuneCountInString(out[i]) == 1 {
			out[i] = strings.ToLower(out[i])
		}
	}
	return strings.Join(out, " ")
}

// kebab is a name as part of an id: SignupForm is signup-form, address.city
// address-city.
func kebab(s string) string {
	var b strings.Builder
	r := []rune(s)
	for i, c := range r {
		switch {
		case c == '.' || c == '_' || c == ' ':
			b.WriteByte('-')
		case unicode.IsUpper(c):
			if i > 0 && r[i-1] != '.' && (!unicode.IsUpper(r[i-1]) || i+1 < len(r) && unicode.IsLower(r[i+1])) {
				b.WriteByte('-')
			}
			b.WriteRune(unicode.ToLower(c))
		case unicode.IsLetter(c) || unicode.IsDigit(c) || c == '-':
			b.WriteRune(c)
		}
	}
	return b.String()
}

// fieldAt is the field of the form at offset off whose type is t: what a
// pointer to one of its fields names.
func (ft *formType) fieldAt(off uintptr, t reflect.Type) *formField {
	for _, f := range ft.fields {
		if f.offset == off && f.typ == t {
			return f
		}
	}
	return nil
}

// errorFor is a field's error, its key from the msg: tag when the tag
// names the rule.
func (f *formField) errorFor(r rule, kind string) forms.Error {
	e := forms.Error{Path: f.path, Rule: r.name, Params: map[string]string{}}
	if r.param != "" {
		e.Params["n"] = r.param
	}
	if kind != "" {
		e.Params["kind"] = kind
	}
	if r.name == "oneof" {
		e.Params["values"] = strings.Join(r.set, ", ")
	}
	if k := f.msgs[r.name]; k != "" {
		e.Key = k
	}
	return e
}

// String is the field as a diagnostic names it.
func (f *formField) String() string { return fmt.Sprintf("%s (%s)", f.goPath, f.path) }
