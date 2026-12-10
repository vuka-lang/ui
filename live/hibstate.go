package live

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"time"
	"unsafe"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/forms"
)

// A component of plain data, the usual case, is put to sleep as bytes: its
// fields (the unexported ones, and a routed page's exported ones: a parent
// owns the exported fields of the components it renders, and sets them again
// when it renders) written in declaration order, and read back into a new
// copy of the type. What a copy can't stand for is not written: a pointer,
// an interface, a func or a channel that is set, a field two components or
// one component's fields share the memory of. The component then stays
// awake, whole, and nothing is lost.

// errNotPlain is why a component can't be written: what it holds is not data.
type errNotPlain struct{ what string }

func (e errNotPlain) Error() string { return "live: not plain data: " + e.what }

var timeType = reflect.TypeFor[time.Time]()

// stateWriter writes the fields of the components of one page, and what they
// share the memory of.
type stateWriter struct {
	ctx    context.Context // carries the injector that fills the services a component holds
	b      []byte
	ranges []memRange // the slices and maps written, to find two that share memory
}

type memRange struct{ lo, hi uintptr }

func (w *stateWriter) uvarint(n uint64) { w.b = binary.AppendUvarint(w.b, n) }
func (w *stateWriter) varint(n int64)   { w.b = binary.AppendVarint(w.b, n) }
func (w *stateWriter) str(s string)     { w.uvarint(uint64(len(s))); w.b = append(w.b, s...) }

// shared reports whether the memory [lo, hi) overlaps what was written before,
// and records it.
func (w *stateWriter) shared(lo, hi uintptr) bool {
	if lo == hi {
		return false
	}
	for _, r := range w.ranges {
		if lo < r.hi && r.lo < hi {
			return true
		}
	}
	w.ranges = append(w.ranges, memRange{lo, hi})
	return false
}

// field is the field i of the struct v, readable and settable though it is
// unexported.
func field(v reflect.Value, i int) reflect.Value {
	f := v.Field(i)
	if f.CanSet() {
		return f
	}
	return reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
}

// value writes v, which must be addressable.
func (w *stateWriter) value(v reflect.Value) error {
	t := v.Type()
	if t == timeType {
		b, err := v.Interface().(time.Time).MarshalBinary()
		if err != nil {
			return err
		}
		w.uvarint(uint64(len(b)))
		w.b = append(w.b, b...)
		return nil
	}
	switch v.Kind() {
	case reflect.Bool:
		if v.Bool() {
			w.b = append(w.b, 1)
		} else {
			w.b = append(w.b, 0)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		w.varint(v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		w.uvarint(v.Uint())
	case reflect.Float32, reflect.Float64:
		w.b = binary.LittleEndian.AppendUint64(w.b, math.Float64bits(v.Float()))
	case reflect.Complex64, reflect.Complex128:
		c := v.Complex()
		w.b = binary.LittleEndian.AppendUint64(w.b, math.Float64bits(real(c)))
		w.b = binary.LittleEndian.AppendUint64(w.b, math.Float64bits(imag(c)))
	case reflect.String:
		w.str(v.String())
	case reflect.Slice:
		if v.IsNil() {
			w.b = append(w.b, 0)
			return nil
		}
		w.b = append(w.b, 1)
		w.uvarint(uint64(v.Len()))
		if n := v.Len(); n > 0 {
			p := uintptr(v.UnsafePointer())
			if w.shared(p, p+uintptr(n)*t.Elem().Size()) {
				return errNotPlain{"two fields share a slice's memory"}
			}
		}
		return w.elems(v)
	case reflect.Array:
		return w.elems(v)
	case reflect.Map:
		if v.IsNil() {
			w.b = append(w.b, 0)
			return nil
		}
		w.b = append(w.b, 1)
		p := uintptr(v.UnsafePointer())
		if w.shared(p, p+1) {
			return errNotPlain{"two fields share a map"}
		}
		w.uvarint(uint64(v.Len()))
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return lessKey(keys[i], keys[j]) })
		for _, k := range keys {
			kc := reflect.New(k.Type()).Elem()
			kc.Set(k)
			if err := w.value(kc); err != nil {
				return err
			}
			ec := reflect.New(t.Elem()).Elem()
			ec.Set(v.MapIndex(k))
			if err := w.value(ec); err != nil {
				return err
			}
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if err := w.value(field(v, i)); err != nil {
				return err
			}
		}
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			w.b = append(w.b, 0)
			return nil
		}
		if !w.injected(v) {
			return errNotPlain{"a " + v.Kind().String() + " of type " + t.String() + " is set, and isn't a service the app injects"}
		}
		w.b = append(w.b, 1) // a service: filled by the injector again when the page wakes
	default: // func, chan, unsafe pointer: only nothing
		if !v.IsZero() {
			return errNotPlain{"a " + v.Kind().String() + " of type " + t.String() + " is set"}
		}
	}
	return nil
}

// injected reports whether v, a pointer or interface that is set, is what the
// app's injector gives for its type now: a service the component was handed,
// which the injector hands again when the page wakes. A value it doesn't fill,
// or fills with another one (something the component made or loaded), is
// state that can't be rebuilt.
func (w *stateWriter) injected(v reflect.Value) bool {
	if w.ctx == nil {
		return false
	}
	inj := ui.InjectorOf(w.ctx)
	if inj == nil {
		return false
	}
	fill := inj.Inject(v.Type())
	if fill == nil {
		return false
	}
	got, err := fill(w.ctx)
	if err != nil || !got.IsValid() {
		return false
	}
	return sameService(v, got)
}

// sameService reports whether a and b, values of one pointer or interface
// type, are the same value.
func sameService(a, b reflect.Value) bool {
	if a.Type() != b.Type() {
		if b.Type().AssignableTo(a.Type()) {
			b = b.Convert(a.Type())
		} else {
			return false
		}
	}
	if a.Kind() == reflect.Interface {
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		ea, eb := a.Elem(), b.Elem()
		if ea.Type() != eb.Type() {
			return false
		}
		if ea.Kind() == reflect.Pointer {
			return ea.UnsafePointer() == eb.UnsafePointer()
		}
		return ea.Comparable() && ea.Equal(eb)
	}
	return a.UnsafePointer() == b.UnsafePointer()
}

func (w *stateWriter) elems(v reflect.Value) error {
	for i := 0; i < v.Len(); i++ {
		if err := w.value(v.Index(i)); err != nil {
			return err
		}
	}
	return nil
}

// lessKey orders map keys so that a state is written the same every time.
func lessKey(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.String:
		return a.String() < b.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return a.Int() < b.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return a.Uint() < b.Uint()
	case reflect.Float32, reflect.Float64:
		return a.Float() < b.Float()
	case reflect.Bool:
		return !a.Bool() && b.Bool()
	}
	return fmt.Sprint(a.Interface()) < fmt.Sprint(b.Interface())
}

// stateReader reads what a stateWriter wrote.
type stateReader struct {
	ctx context.Context // the injector that fills the services again
	b   []byte
	err error
}

var errShort = errors.New("live: a hibernated state is cut short")

func (r *stateReader) fail(err error) {
	if r.err == nil {
		r.err = err
	}
	r.b = nil
}

func (r *stateReader) uvarint() uint64 {
	n, k := binary.Uvarint(r.b)
	if k <= 0 {
		r.fail(errShort)
		return 0
	}
	r.b = r.b[k:]
	return n
}

func (r *stateReader) varint() int64 {
	n, k := binary.Varint(r.b)
	if k <= 0 {
		r.fail(errShort)
		return 0
	}
	r.b = r.b[k:]
	return n
}

func (r *stateReader) bytes(n int) []byte {
	if n < 0 || n > len(r.b) {
		r.fail(errShort)
		return nil
	}
	b := r.b[:n]
	r.b = r.b[n:]
	return b
}

func (r *stateReader) str() string { return string(r.bytes(int(r.uvarint()))) }

func (r *stateReader) byte() byte {
	if b := r.bytes(1); len(b) == 1 {
		return b[0]
	}
	return 0
}

// value reads into v, which must be settable and zero.
func (r *stateReader) value(v reflect.Value) {
	t := v.Type()
	if t == timeType {
		var tm time.Time
		if err := tm.UnmarshalBinary(r.bytes(int(r.uvarint()))); err != nil {
			r.fail(err)
			return
		}
		v.Set(reflect.ValueOf(tm))
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(r.byte() == 1)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(r.varint())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		v.SetUint(r.uvarint())
	case reflect.Float32, reflect.Float64:
		if b := r.bytes(8); len(b) == 8 {
			v.SetFloat(math.Float64frombits(binary.LittleEndian.Uint64(b)))
		}
	case reflect.Complex64, reflect.Complex128:
		if b := r.bytes(16); len(b) == 16 {
			v.SetComplex(complex(math.Float64frombits(binary.LittleEndian.Uint64(b)), math.Float64frombits(binary.LittleEndian.Uint64(b[8:]))))
		}
	case reflect.String:
		v.SetString(r.str())
	case reflect.Slice:
		if r.byte() == 0 {
			return
		}
		n := int(r.uvarint())
		if n > len(r.b) { // every element is at least a byte
			if t.Elem().Size() != 0 {
				r.fail(errShort)
				return
			}
		}
		s := reflect.MakeSlice(t, n, n)
		for i := 0; i < n && r.err == nil; i++ {
			r.value(s.Index(i))
		}
		v.Set(s)
	case reflect.Array:
		for i := 0; i < v.Len() && r.err == nil; i++ {
			r.value(v.Index(i))
		}
	case reflect.Map:
		if r.byte() == 0 {
			return
		}
		n := int(r.uvarint())
		if n > len(r.b) {
			r.fail(errShort)
			return
		}
		m := reflect.MakeMapWithSize(t, n)
		for i := 0; i < n && r.err == nil; i++ {
			k, e := reflect.New(t.Key()).Elem(), reflect.New(t.Elem()).Elem()
			r.value(k)
			r.value(e)
			m.SetMapIndex(k, e)
		}
		v.Set(m)
	case reflect.Struct:
		for i := 0; i < v.NumField() && r.err == nil; i++ {
			r.value(field(v, i))
		}
	case reflect.Pointer, reflect.Interface:
		if r.byte() == 0 {
			return
		}
		r.service(v)
	}
}

// service fills v, a pointer or interface that held a service, from the
// injector.
func (r *stateReader) service(v reflect.Value) {
	var inj ui.Injector
	if r.ctx != nil {
		inj = ui.InjectorOf(r.ctx)
	}
	var fill func(context.Context) (reflect.Value, error)
	if inj != nil {
		fill = inj.Inject(v.Type())
	}
	if fill == nil {
		r.fail(fmt.Errorf("live: nothing injects a %s to wake the page with", v.Type()))
		return
	}
	got, err := fill(r.ctx)
	if err != nil {
		r.fail(err)
		return
	}
	if !got.IsValid() || !got.Type().AssignableTo(v.Type()) {
		r.fail(fmt.Errorf("live: the injector gave no %s to wake the page with", v.Type()))
		return
	}
	v.Set(got)
}

// stateFields is the fields of a component's struct that make up its own
// state: the unexported ones, and a routed page's exported ones too (a page
// is its own parent, nothing sets its fields again). The Live handle is the
// session's; a deferred field or a form belongs to something this doesn't
// write, so a component with one is never put to sleep.
func stateFieldsOf(t reflect.Type, routed bool) (idx []int, err error) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		switch {
		case ui.IsLiveType(f.Type):
		case ui.IsDerivedType(f.Type): // made again by the mount's initStates
		case ui.IsDeferred(reflect.PointerTo(t), i):
			return nil, errNotPlain{"field " + f.Name + " is a deferred group"}
		case f.IsExported() && !routed:
			// a prop: its parent sets it from the tag
		default:
			idx = append(idx, i)
		}
	}
	return idx, nil
}

// saveState writes the state of the component c, a pointer to a struct.
func (w *stateWriter) save(c reflect.Value, routed bool) error {
	v := c.Elem()
	idx, err := stateFieldsOf(v.Type(), routed)
	if err != nil {
		return err
	}
	for _, i := range idx {
		f := field(v, i)
		var err error
		if ui.IsStateType(f.Type()) {
			err = w.state(f)
		} else if ui.IsFormField(f.Type()) {
			err = w.form(f)
		} else {
			err = w.value(f)
		}
		if err != nil {
			return fmt.Errorf("%s.%s: %w", v.Type().Name(), v.Type().Field(i).Name, err)
		}
	}
	return nil
}

// state writes s, a ui.State field: its value and path, and its cell's key
// and replica. The cell itself is made again by the mount's code when the
// page wakes.
func (w *stateWriter) state(s reflect.Value) error {
	snap, ok := ui.SnapState(s)
	if !ok {
		return errNotPlain{"a state that is shared, kept, notified or derived"}
	}
	w.str(snap.Key)
	w.b = append(w.b, boolByte(snap.Synced)|boolByte(snap.HasCur)<<1|boolByte(snap.Srv)<<2)
	w.uvarint(snap.Ver)
	w.uvarint(snap.LastN)
	if snap.HasCur {
		cv := reflect.New(ui.CellType(s)).Elem()
		if snap.Cur != nil {
			cv.Set(reflect.ValueOf(snap.Cur))
		}
		if err := w.value(cv); err != nil {
			return err
		}
	}
	if s.NumField() != 3 {
		return errNotPlain{"a state of an unknown layout"}
	}
	if err := w.value(field(s, 1)); err != nil {
		return err
	}
	return w.value(field(s, 2))
}

// state reads what state wrote into s, whose cell a mount's code made.
func (r *stateReader) state(s reflect.Value) {
	snap := ui.StateSnap{Key: r.str()}
	fl := r.byte()
	snap.Synced, snap.HasCur, snap.Srv = fl&1 != 0, fl&2 != 0, fl&4 != 0
	snap.Ver = r.uvarint()
	snap.LastN = r.uvarint()
	if snap.HasCur {
		if t := ui.CellType(s); t != nil {
			cv := reflect.New(t).Elem()
			r.value(cv)
			snap.Cur = cv.Interface()
		} else {
			r.fail(errors.New("live: a state with no cell to wake"))
		}
	}
	if s.NumField() != 3 {
		r.fail(errors.New("live: a state of an unknown layout"))
		return
	}
	r.value(field(s, 1))
	r.value(field(s, 2))
	ui.ApplyStateSnap(s, snap)
}

// load reads the state of c, a pointer to a struct, from r.
func (r *stateReader) load(c reflect.Value, routed bool) error {
	v := c.Elem()
	idx, err := stateFieldsOf(v.Type(), routed)
	if err != nil {
		return err
	}
	if st, ok := c.Interface().(ui.Stateful); ok {
		ui.ReinitStates(st)
	}
	for _, i := range idx {
		f := field(v, i)
		if ui.IsStateType(f.Type()) {
			r.state(f)
		} else if ui.IsFormField(f.Type()) {
			r.form(f)
		} else {
			r.value(f)
		}
	}
	return r.err
}

// formFields calls fn with each field of the form struct f but its FormState.
func formFields(f reflect.Value, fn func(reflect.Value) error) error {
	for i := 0; i < f.NumField(); i++ {
		if ui.IsFormStateType(f.Type().Field(i).Type) {
			continue
		}
		if err := fn(field(f, i)); err != nil {
			return err
		}
	}
	return nil
}

// form writes f, a form field (or a pointer to a form): its values, and
// what a quiet form keeps beyond them.
func (w *stateWriter) form(f reflect.Value) error {
	if f.Kind() == reflect.Pointer {
		if f.IsNil() {
			w.b = append(w.b, 0)
			return nil
		}
		w.b = append(w.b, 1)
		p := uintptr(f.UnsafePointer())
		if w.shared(p, p+f.Type().Elem().Size()) {
			return errNotPlain{"two fields share a form"}
		}
		f = f.Elem()
	}
	snap, ok := ui.SnapForm(f)
	if !ok {
		return errNotPlain{"a form that has errors, a record or a submit under way"}
	}
	if err := formFields(f, w.value); err != nil {
		return err
	}
	w.b = append(w.b, boolByte(snap.Attached))
	if !snap.Attached {
		return nil
	}
	base := reflect.New(f.Type()).Elem()
	base.Set(snap.Base)
	if err := formFields(base, w.value); err != nil {
		return err
	}
	w.varint(int64(snap.Gen))
	w.varint(snap.Seq)
	w.str(snap.Key)
	w.str(snap.Idem)
	w.str(snap.ElemID)
	w.b = append(w.b, boolByte(snap.Inited)|boolByte(snap.Defaulted)<<1|boolByte(snap.Submitted)<<2|boolByte(snap.Summary)<<3)
	tb, err := snap.SavedUntil.MarshalBinary()
	if err != nil {
		return err
	}
	w.uvarint(uint64(len(tb)))
	w.b = append(w.b, tb...)
	for _, keys := range [][]string{snap.Used, snap.Vis, snap.Shown} {
		w.uvarint(uint64(len(keys)))
		for _, p := range keys {
			w.str(p)
		}
	}
	w.formErrs(snap.Errs)
	w.formErrs(snap.Failed)
	w.uvarint(uint64(len(snap.Raw)))
	for _, k := range sortedKeys(snap.Raw) {
		w.str(k)
		w.str(snap.Raw[k])
	}
	w.uvarint(uint64(len(snap.Parsed)))
	for _, k := range sortedKeys(snap.Parsed) {
		w.str(k)
		w.formErr(snap.Parsed[k])
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (w *stateWriter) formErrs(es []forms.Error) {
	w.b = append(w.b, boolByte(es != nil))
	w.uvarint(uint64(len(es)))
	for _, e := range es {
		w.formErr(e)
	}
}

func (w *stateWriter) formErr(e forms.Error) {
	w.str(e.Path)
	w.str(e.Rule)
	w.str(e.Key)
	w.b = append(w.b, boolByte(e.Params != nil))
	w.uvarint(uint64(len(e.Params)))
	for _, k := range sortedKeys(e.Params) {
		w.str(k)
		w.str(e.Params[k])
	}
}

func (r *stateReader) formErrs() []forms.Error {
	isNil := r.byte() == 0
	n := int(r.uvarint())
	if isNil || r.err != nil {
		return nil
	}
	if n > len(r.b) {
		r.fail(errShort)
		return nil
	}
	es := make([]forms.Error, n)
	for i := range es {
		es[i] = r.formErr()
	}
	return es
}

func (r *stateReader) formErr() forms.Error {
	e := forms.Error{Path: r.str(), Rule: r.str(), Key: r.str()}
	hasParams := r.byte() == 1
	n := int(r.uvarint())
	if hasParams && r.err == nil && n <= len(r.b) {
		e.Params = make(map[string]string, n)
		for i := 0; i < n && r.err == nil; i++ {
			k := r.str()
			e.Params[k] = r.str()
		}
	}
	return e
}

// form reads what form wrote into f.
func (r *stateReader) form(f reflect.Value) {
	if f.Kind() == reflect.Pointer {
		if r.byte() == 0 {
			return
		}
		f.Set(reflect.New(f.Type().Elem()))
		f = f.Elem()
	}
	formFields(f, func(v reflect.Value) error { r.value(v); return nil })
	if r.byte() == 0 {
		return
	}
	var snap ui.FormSnap
	snap.Attached = true
	snap.Base = reflect.New(f.Type()).Elem()
	formFields(snap.Base, func(v reflect.Value) error { r.value(v); return nil })
	snap.Gen = int(r.varint())
	snap.Seq = r.varint()
	snap.Key = r.str()
	snap.Idem = r.str()
	snap.ElemID = r.str()
	fl := r.byte()
	snap.Inited, snap.Defaulted, snap.Submitted, snap.Summary = fl&1 != 0, fl&2 != 0, fl&4 != 0, fl&8 != 0
	if err := snap.SavedUntil.UnmarshalBinary(r.bytes(int(r.uvarint()))); err != nil {
		r.fail(err)
		return
	}
	for _, dst := range []*[]string{&snap.Used, &snap.Vis, &snap.Shown} {
		for i, n := 0, int(r.uvarint()); i < n && r.err == nil; i++ {
			*dst = append(*dst, r.str())
		}
	}
	snap.Errs, snap.Failed = r.formErrs(), r.formErrs()
	if n := int(r.uvarint()); n > 0 && n <= len(r.b) {
		snap.Raw = make(map[string]string, n)
		for i := 0; i < n && r.err == nil; i++ {
			k := r.str()
			snap.Raw[k] = r.str()
		}
	}
	if n := int(r.uvarint()); n > 0 && n <= len(r.b) {
		snap.Parsed = make(map[string]forms.Error, n)
		for i := 0; i < n && r.err == nil; i++ {
			k := r.str()
			snap.Parsed[k] = r.formErr()
		}
	}
	if r.err == nil {
		ui.ApplyFormSnap(f, snap)
	}
}
