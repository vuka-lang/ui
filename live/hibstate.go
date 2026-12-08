package live

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"time"
	"unsafe"

	"github.com/vuka-lang/ui/v2"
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
	default: // pointer, interface, func, chan, unsafe pointer: only nothing
		if !v.IsZero() {
			return errNotPlain{"a " + v.Kind().String() + " of type " + t.String() + " is set"}
		}
	}
	return nil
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
	}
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
		case ui.IsFormField(f.Type), ui.IsDeferred(reflect.PointerTo(t), i):
			return nil, errNotPlain{"field " + f.Name + " is a form or a deferred group"}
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
		if err := w.value(field(v, i)); err != nil {
			return fmt.Errorf("%s.%s: %w", v.Type().Name(), v.Type().Field(i).Name, err)
		}
	}
	return nil
}

// load reads the state of c, a pointer to a struct, from r.
func (r *stateReader) load(c reflect.Value, routed bool) error {
	v := c.Elem()
	idx, err := stateFieldsOf(v.Type(), routed)
	if err != nil {
		return err
	}
	for _, i := range idx {
		r.value(field(v, i))
	}
	return r.err
}
