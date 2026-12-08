package ui

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/vuka-lang/ui/v2/forms"
)

// HostRows is a host form's formset: many rows of one declared row type
// edited in one form, as a Go form's Rows[T] is (formrows.go): each row a
// host form of its own, with its own fields, rules and errors, bound, checked
// and submitted with the form it is a field of. A rows field's value in the
// host's state is the list of its rows' values; the visitor adds and
// removes rows (Append, Delete), and the form's submit takes them all.
type HostRows struct {
	rt       *HostFormType
	rows     []*HostForm
	keys     []string
	next     int
	path     string
	min, max int
}

// Each is the rows, in order.
func (r *HostRows) Each() []*HostForm { return r.rows }

// Len is how many rows there are.
func (r *HostRows) Len() int { return len(r.rows) }

// Values are the rows' values, in order.
func (r *HostRows) Values() []any {
	out := make([]any, len(r.rows))
	for i, row := range r.rows {
		out[i] = row.Values()
	}
	return out
}

// Add is the event adding a row. Beyond Max it adds none.
func (r *HostRows) Add() func(context.Context) error {
	return func(ctx context.Context) error {
		r.Append()
		return nil
	}
}

// Remove is the event removing row.
func (r *HostRows) Remove(row *HostForm) func(context.Context) error {
	return func(context.Context) error {
		r.Delete(row)
		return nil
	}
}

// Append adds a new, empty row and returns it; none, and nil, at the rows'
// Max.
func (r *HostRows) Append() *HostForm {
	if r.max > 0 && len(r.rows) >= r.max {
		return nil
	}
	return r.newRow()
}

// Delete removes row.
func (r *HostRows) Delete(row *HostForm) {
	for i, x := range r.rows {
		if x == row {
			r.rows = append(r.rows[:i:i], r.rows[i+1:]...)
			r.keys = append(r.keys[:i:i], r.keys[i+1:]...)
			return
		}
	}
}

func (r *HostRows) newRow() *HostForm {
	r.next++
	row := NewHostForm(r.rt)
	r.rows = append(r.rows, row)
	r.keys = append(r.keys, "r"+strconv.Itoa(r.next))
	r.prepRow(row, r.keys[len(r.keys)-1])
	return row
}

// prepRow gives a row its state as a row of the form: its controls' names
// under the field's path and its key, its ids its key's.
func (r *HostRows) prepRow(row *HostForm, key string) {
	if r.path != "" {
		st := row.state()
		st.prefix = r.path + "." + key + "."
		st.key = r.path + "-" + key
	}
}

// set makes vals the rows, each a record its row edits, as Rows.Load does.
func (r *HostRows) set(vals []any) error {
	rows := make([]*HostForm, 0, len(vals))
	probe := &HostRows{rt: r.rt}
	for i, v := range vals {
		m, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("rows[%d] is %s, not an object of the row's fields' values", i, hostJSONType(v))
		}
		row := probe.newRow()
		if err := row.Load(m); err != nil {
			return fmt.Errorf("rows[%d]: %v", i, err)
		}
		rows = append(rows, row)
	}
	r.rows, r.keys, r.next = nil, nil, 0
	for _, row := range rows {
		r.next++
		r.rows = append(r.rows, row)
		r.keys = append(r.keys, "r"+strconv.Itoa(r.next))
		r.prepRow(row, r.keys[len(r.keys)-1])
	}
	return nil
}

func (r *HostRows) rowsPrep(path string, min, max int) {
	r.path, r.min, r.max = path, min, max
	for i, row := range r.rows {
		r.prepRow(row, r.keys[i])
	}
}

func (r *HostRows) rowsBegin() {
	for _, row := range r.rows {
		st := row.state()
		st.applyDefaults(row.ptr.Elem())
		st.beginRender()
	}
}

func (r *HostRows) rowsFinish() {
	for _, row := range r.rows {
		st := row.state()
		st.rendered, st.inRender, st.memo, st.results = st.rendering, false, nil, nil
	}
}

func (r *HostRows) rowsBind(ctx context.Context, vals url.Values) {
	for _, row := range r.rows {
		st := row.state()
		st.usedFrom(vals)
		st.bind(ctx, row.ptr.Elem(), vals, st.rendered)
	}
}

func (r *HostRows) rowsCheck(ctx context.Context, live, submitted bool) (bool, error) {
	bad := false
	for _, row := range r.rows {
		st := row.state()
		st.submitted = st.submitted || submitted
		if err := st.check(ctx, row.ptr.Elem(), live); err != nil {
			return false, err
		}
		bad = bad || len(st.all()) > 0
	}
	return bad, nil
}

func (r *HostRows) rowsSummary(ctx context.Context) []SummaryItem {
	var out []SummaryItem
	for _, row := range r.rows {
		st := row.state()
		if !st.submitted {
			continue
		}
		for _, e := range st.shownErrors() {
			it := SummaryItem{Text: st.message(ctx, e)}
			if e.Path != "" && st.ft.byPath[e.Path] != nil {
				it.Href = "#" + st.id(e.Path)
			}
			out = append(out, it)
		}
	}
	return out
}

func (r *HostRows) rowsCount() int { return len(r.rows) }

func (r *HostRows) rowsLoad(context.Context, string) error { return nil }
func (r *HostRows) rowsSave(context.Context, string) error { return nil }
func (r *HostRows) rowsTx() func(context.Context, func(context.Context) error) error {
	return nil
}
func (r *HostRows) rowsClear() { r.rows, r.keys = nil, nil }

var _ rowSet = (*HostRows)(nil)
var _ = forms.Error{}
