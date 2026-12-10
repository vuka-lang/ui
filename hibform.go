package ui

import (
	"reflect"
	"slices"
	"time"

	"github.com/vuka-lang/ui/v2/forms"
)

// A form a component holds as a field sleeps when it is quiet: no errors
// shown or pinned, no record behind it, no submit under way. What it keeps
// that its values don't say (its baseline, the fields the visitor used) is
// written down; its render bookkeeping is made again by the render that wakes
// the page.

// FormSnap is what a quiet form keeps beyond its fields' values.
type FormSnap struct {
	Attached   bool // the form was attached to the page: it has a baseline
	Base       reflect.Value
	Gen        int
	Seq        int64
	Key, Idem  string
	Inited     bool
	Defaulted  bool
	Submitted  bool
	Used       []string
	Summary    bool
	ElemID     string
	SavedUntil time.Time

	// the errors a check or a failed submit left, and what the visitor typed
	// that didn't parse: all plain data
	Errs, Failed []forms.Error
	Raw          map[string]string
	Parsed       map[string]forms.Error
	Vis, Shown   []string
}

// IsFormStateType reports whether t is the FormState a form embeds.
func IsFormStateType(t reflect.Type) bool { return t == formStateType }

// SnapForm is the snapshot of form, an addressable struct embedding
// FormState; ok is false when the form isn't quiet or isn't a plain Go form.
func SnapForm(form reflect.Value) (snap FormSnap, ok bool) {
	t := form.Type()
	pt := reflect.PointerTo(t)
	if !isForm(t) || isHostForm(t) || pt.Implements(modelFormType) || pt.Implements(formForType) {
		return FormSnap{}, false
	}
	sf, found := t.FieldByName("FormState")
	if !found || len(sf.Index) != 1 {
		return FormSnap{}, false
	}
	fs := (*FormState)(form.Field(sf.Index[0]).Addr().UnsafePointer())
	st := fs.st
	if st == nil {
		return FormSnap{}, true
	}
	if len(st.pinned) > 0 || st.pending.IsValid() || st.record.IsValid() || st.submitting || st.saved || st.inRender ||
		len(st.parts) > 0 || len(st.blank) > 0 || st.prefix != "" {
		return FormSnap{}, false
	}
	snap = FormSnap{Attached: st.ft != nil, Base: st.base, Gen: st.gen, Seq: st.seq, Key: st.key, Idem: st.idem,
		Inited: st.inited, Defaulted: st.defaulted, Submitted: st.submitted, Summary: st.summary, ElemID: st.elemID, SavedUntil: st.savedUntil}
	snap.Used = trueKeys(st.used)
	slices.Sort(snap.Used)
	snap.Errs, snap.Failed, snap.Raw, snap.Parsed = st.errs, st.failed, st.raw, st.parsed
	snap.Vis, snap.Shown = trueKeys(st.vis), trueKeys(st.shown)
	if snap.Attached && !snap.Base.IsValid() {
		return FormSnap{}, false
	}
	return snap, true
}

func trueKeys(m map[string]bool) []string {
	var out []string
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func keySet(keys []string) map[string]bool {
	if len(keys) == 0 {
		return nil
	}
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// ApplyFormSnap makes form, a fresh copy holding the values it had, the form
// snap was taken of: attached, with its baseline.
func ApplyFormSnap(form reflect.Value, snap FormSnap) {
	if !snap.Attached {
		return
	}
	st := attachForm(form.Addr())
	if snap.Base.IsValid() {
		st.base = cloneValue(snap.Base)
	}
	st.gen, st.seq, st.key, st.idem = snap.Gen, snap.Seq, snap.Key, snap.Idem
	st.inited, st.defaulted, st.submitted, st.summary, st.elemID, st.savedUntil = snap.Inited, snap.Defaulted, snap.Submitted, snap.Summary, snap.ElemID, snap.SavedUntil
	st.used, st.vis, st.shown = keySet(snap.Used), keySet(snap.Vis), keySet(snap.Shown)
	st.errs, st.failed, st.raw, st.parsed = snap.Errs, snap.Failed, snap.Raw, snap.Parsed
}
