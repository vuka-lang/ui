package host

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"html"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Field errors a host's handler returns (vuka-lang/ui#164): a submit's
// result may carry "errors" — {"email": ["That address is already
// registered"], "": ["We couldn't create your account"]} — which the
// engine keeps for the form that sent it and shows as a Go struct form
// shows a handler's errors (ui.FormState's SetError and Fail):
//
//   - a field's first message under its control's error, before the
//     control (ui.FieldErrorNode), the control aria-invalid and described
//     by it;
//   - the error summary at the top of the form (ui.FormSummaryNode): the
//     form's own messages ("") first, then those of fields with no control
//     in the form, then each field's message in the order of the controls,
//     linking to its control; the runtime moves focus to it and starts the
//     page's title with "Error: ", as after a struct form's failed submit;
//   - kept, through every render of the instance (events, infos, updates),
//     until the form is submitted again: the next submit's result replaces
//     them, one without errors clearing them; a reset button clears them
//     without asking the host.
//
// A field is a control's name in the form (input, select or textarea; a
// hidden input is none). Host markup needs nothing for this: the engine
// finds the form by its submit binding and its controls by their names
// in the rendered tree, and writes into a copy of the tree's statics only
// while the form shows errors — a render without errors is the tree as
// the IR renders it.
//
// While it shows errors the form carries data-vk-form, its identity (the
// component's and the event's names in kebab case, register-save), which
// makes the runtime treat it as a struct form: what was typed stays after
// the reply, a second submit waits for the first, and focus follows the
// errors. The controls' ids start with the identity when they have none.
//
// Limits: forms rendered by a loop that submit one event share their
// errors, shown in the first; the summary goes at the top of the form
// (there is no summary tag); a control whose name is dynamic isn't found,
// so its field's error shows in the summary only.

// formErrs are the errors a form shows, as its submit's result gave them.
type formErrs struct {
	Form   []string            // "": the form's own
	Fields map[string][]string // by control name
}

// formErrors are the errors of an event's result, checked: nil for none.
func (h *HostComponent) formErrors(event string, ev ui.Event, m map[string][]string) (*formErrs, error) {
	if len(m) == 0 {
		return nil, nil
	}
	if ev.Type != "submit" {
		return nil, fmt.Errorf("host: %s.%s: field errors answer a form's submit, and the event was a %s", h.def.Name, event, cmpOr(ev.Type, "call"))
	}
	return checkFormErrs(h.def.Name+"."+event, m)
}

// checkFormErrs checks the field errors m, which where names in an error.
func checkFormErrs(where string, m map[string][]string) (*formErrs, error) {
	fe := &formErrs{Fields: map[string][]string{}}
	for name, msgs := range m {
		if len(msgs) == 0 {
			return nil, fmt.Errorf("host: %s: the errors of %q list no message", where, name)
		}
		for _, s := range msgs {
			if strings.TrimSpace(s) == "" {
				return nil, fmt.Errorf("host: %s: an error of %q has no message", where, name)
			}
		}
		if strings.HasPrefix(name, "_vk") {
			return nil, fmt.Errorf("host: %s: %q is the runtime's field, never the form's", where, name)
		}
		if name == "" {
			fe.Form = slices.Clone(msgs)
		} else {
			fe.Fields[name] = slices.Clone(msgs)
		}
	}
	return fe, nil
}

// feedback is what a page's mount brings for its forms (MountResult's
// Errors and Old): a redirect from a form's handler, back to the page that
// has it, with the errors it found and the input it was sent.
type feedback struct {
	errs *formErrs
	old  map[string][]string // by control name: what the visitor typed
}

// mountFeedback keeps what a mount's result brings for the page's forms.
// A submit's result replaces it, as it does an event's errors, and a page
// showing it is the visitor's own: no shared render.
func (h *HostComponent) mountFeedback(ctx context.Context, errs map[string][]string, old map[string]any) error {
	if h.rr().fb != nil {
		h.rw().fb = nil
	}
	if len(errs) == 0 && len(old) == 0 {
		return nil
	}
	fb := &feedback{old: flattenOld(old)}
	if len(errs) > 0 {
		fe, err := checkFormErrs(h.def.Name+" mount", errs)
		if err != nil {
			return err
		}
		fb.errs = fe
	}
	if fb.errs != nil || len(fb.old) > 0 {
		h.rw().fb = fb
		ui.ReadPersonal(ctx)
	}
	return nil
}

// flattenOld is the input a form was sent as the strings its controls
// show, by name: a nested object's members under "a.b" (and "a[b]"), a
// list's items each. Null and the runtime's fields are left out.
func flattenOld(old map[string]any) map[string][]string {
	out := map[string][]string{}
	var put func(name string, v any)
	put = func(name string, v any) {
		switch x := v.(type) {
		case nil:
		case string:
			out[name] = append(out[name], x)
		case bool:
			out[name] = append(out[name], strconv.FormatBool(x))
		case float64:
			out[name] = append(out[name], strconv.FormatFloat(x, 'f', -1, 64))
		case []any:
			for _, it := range x {
				put(name, it)
			}
		case map[string]any:
			for k, it := range x {
				put(name+"."+k, it)
				put(name+"["+k+"]", it)
			}
		}
	}
	for k, v := range old {
		if !strings.HasPrefix(k, "_vk") {
			put(k, v)
		}
	}
	return out
}

// setFormErrors makes fe the errors of the form the submit ev sent: a
// submit's result replaces what its form showed.
func (h *HostComponent) setFormErrors(event string, ev ui.Event, fe *formErrs) {
	if ev.Type != "submit" {
		return
	}
	h.rw().fb = nil
	if fe == nil && h.rr().forms[event] == nil {
		return
	}
	m := maps.Clone(h.rr().forms) // renders and broadcast keys may hold the old map
	if m == nil {
		m = map[string]*formErrs{}
	}
	if fe == nil {
		delete(m, event)
	} else {
		m[event] = fe
	}
	if len(m) == 0 {
		m = nil
	}
	h.rw().forms = m
}

// resetForm answers a form's reset (the runtime sends a reset button's
// as a submit with the intent "reset" while the form carries
// data-vk-form): its errors go, nothing is asked of the host, and the
// browser resets the form once the reply drops data-vk-form.
func (h *HostComponent) resetForm(event string, ev ui.Event) bool {
	if ev.Type != "submit" || ev.Form.Get(ui.FormIntentField) != "reset" {
		return false
	}
	h.setFormErrors(event, ev, nil)
	return true
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// formID is the identity of the form of a component submitting event.
func formID(comp, event string) string { return kebabID(comp) + "-" + kebabID(event) }

// kebabID is a name as part of an id: words in lower case joined by -,
// anything but letters, digits, - and _ as _.
func kebabID(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'A' <= c && c <= 'Z':
			if i > 0 && (s[i-1] >= 'a' && s[i-1] <= 'z' || s[i-1] >= '0' && s[i-1] <= '9') {
				b.WriteByte('-')
			}
			b.WriteByte(c + 'a' - 'A')
		case 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '-', c == '_':
			b.WriteByte(c)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// showFormErrors writes the errors of forms into t, a fresh render of the
// instance id of component comp: each form that shows errors, found by its
// submit binding, gets them (see the top of the file). The trees it
// changes get new statics and keys; the IR's are never modified.
//
// What a mount brought (fb) goes to the forms of the component's events
// that have a control it names, the errors beside their controls and the
// old input as the controls' values — a text control with no value of its
// own, a checkbox or radio with no checked of its own, an empty textarea;
// with no such form, to the first form the page renders. A plain form (one
// with no submit binding, posting to the app's own route) is such a form
// too: it gets the same, and the runtime is left to treat it as the browser
// does.
func showFormErrors(ctx context.Context, t *ui.Tree, id, comp string, forms map[string]*formErrs, fb *feedback, def *Component) {
	if id == "" || t == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	events := slices.Sorted(maps.Keys(forms))
	ins := map[*ui.Tree][]insert{}
	seq := 0
	add := func(at spot, prio int, s string) {
		if s == "" {
			return
		}
		seq++
		ins[at.t] = append(ins[at.t], insert{at: at, prio: prio, seq: seq, s: s})
	}
	scan := func(ev string) *formScan {
		fs := &formScan{marker: ` data-vk-on-submit="` + ui.EscapeText(id+":"+ev) + `"`}
		fs.tree(t)
		if fs.phase == 0 {
			return nil // the form isn't rendered now: its errors wait
		}
		return fs
	}
	show := func(ev string, fs *formScan, fe *formErrs, old map[string][]string) {
		fid := formID(comp, ev)
		fs.form.Dyn[fs.dynAt] = fs.marker + ` data-vk-form="` + ui.EscapeText(fid) + `"`
		fs.show(ctx, fid, fe, old, add)
	}
	plains := func() []*formScan {
		var out []*formScan
		for i := 0; ; i++ {
			fs := &formScan{plain: true, index: i}
			fs.tree(t)
			if fs.phase == 0 {
				return out
			}
			out = append(out, fs)
		}
	}
	for _, ev := range events {
		if fs := scan(ev); fs != nil {
			show(ev, fs, forms[ev], nil)
		}
	}
	if fb != nil && def != nil {
		var found []string
		scans := map[string]*formScan{}
		for _, ev := range slices.Sorted(maps.Keys(def.events)) {
			if forms[ev] != nil {
				continue
			}
			if fs := scan(ev); fs != nil {
				found = append(found, ev)
				scans[ev] = fs
			}
		}
		var chosen []string
		for _, ev := range found {
			if scans[ev].names(fb) {
				chosen = append(chosen, ev)
			}
		}
		others := plains()
		var named []*formScan
		for _, fs := range others {
			if fs.names(fb) {
				named = append(named, fs)
			}
		}
		if len(chosen) == 0 && len(named) == 0 && fb.errs != nil {
			switch {
			case len(found) > 0:
				chosen = found[:1]
			case len(others) > 0:
				named = others[:1]
			}
		}
		for _, ev := range chosen {
			show(ev, scans[ev], fb.errs, fb.old)
		}
		for _, fs := range named {
			fs.show(ctx, formID(comp, "form-"+strconv.Itoa(fs.index+1)), fb.errs, fb.old, add)
		}
	}
	for tr, list := range ins {
		applyInserts(tr, list)
	}
}

// names reports whether the form has a control the feedback names, by an
// error or by old input.
func (fs *formScan) names(fb *feedback) bool {
	for _, c := range fs.controls {
		if fb.errs != nil && len(fb.errs.Fields[c.name]) > 0 {
			return true
		}
		if _, ok := oldOf(fb.old, c.name); ok {
			return true
		}
	}
	return false
}

// oldOf is the old input of a control: by its name, a list control's
// ("tags[]") by the name without the brackets as well.
func oldOf(old map[string][]string, name string) ([]string, bool) {
	if v, ok := old[name]; ok {
		return v, true
	}
	v, ok := old[strings.TrimSuffix(name, "[]")]
	return v, ok && strings.HasSuffix(name, "[]")
}

// show writes fe, and the old input, into the form fs found.
func (fs *formScan) show(ctx context.Context, fid string, fe *formErrs, old map[string][]string, add func(spot, int, string)) {
	if fe == nil {
		fe = &formErrs{}
	}
	for _, c := range fs.controls {
		fs.fill(c, old, add)
	}
	firsts := map[string]int{} // by name: its first control's index
	var order []string
	for i, c := range fs.controls {
		if _, ok := firsts[c.name]; !ok {
			firsts[c.name] = i
			order = append(order, c.name)
		}
	}
	var items []ui.SummaryItem
	for _, m := range fe.Form {
		items = append(items, ui.SummaryItem{Text: ui.FormErrorText(ctx, m)})
	}
	var loose []string // fields with errors and no control here: the form's own, as Go's unknown paths are
	for name := range fe.Fields {
		if _, ok := firsts[name]; !ok {
			loose = append(loose, name)
		}
	}
	sort.Strings(loose)
	for _, name := range loose {
		for _, m := range fe.Fields[name] {
			items = append(items, ui.SummaryItem{Text: ui.FormErrorText(ctx, m)})
		}
	}
	errID := map[string]string{} // by name: its error's id
	for _, name := range order {
		msgs := fe.Fields[name]
		if len(msgs) == 0 {
			continue
		}
		c := fs.controls[firsts[name]]
		cid, attrs := c.id, ""
		if cid == "" && !c.idDyn {
			cid = fid + "-" + kebabID(name)
			attrs = ` id="` + ui.EscapeText(cid) + `"`
		}
		eid := cmpOr(cid, fid+"-"+kebabID(name)) + "-error"
		errID[name] = eid
		text := ui.FormErrorText(ctx, msgs[0])
		add(c.start, 1, nodeHTML(ctx, ui.FieldErrorNode(ctx, eid, msgs[0], text)))
		add(c.end, 1, attrs)
		it := ui.SummaryItem{Text: text}
		if cid != "" {
			it.Href = "#" + cid
		}
		items = append(items, it)
	}
	for _, c := range fs.controls {
		eid, ok := errID[c.name]
		if !ok {
			continue
		}
		a := ` aria-invalid="true"`
		if !c.described {
			a += ` aria-describedby="` + ui.EscapeText(eid) + `"`
		}
		add(c.end, 1, a)
	}
	if len(items) > 0 {
		add(fs.sumAt, 0, nodeHTML(ctx, ui.FormSummaryNode(ctx, fid, "", items)))
	}
}

// fill gives the control c the old input of its name, where the markup
// left its value to the browser.
func (fs *formScan) fill(c control, old map[string][]string, add func(spot, int, string)) {
	vals, ok := oldOf(old, c.name)
	if !ok {
		return
	}
	switch {
	case c.tag == "textarea":
		if c.emptyText && len(vals) > 0 {
			add(c.textAt, 1, ui.EscapeText(vals[0]))
		}
	case c.tag != "input":
	case c.typ == "checkbox" || c.typ == "radio":
		if c.hasChecked {
			return
		}
		want := cmpOr(c.value, "on")
		if slices.Contains(vals, want) {
			add(c.end, 1, " checked")
		}
	case c.typ == "password" || c.typ == "file":
	default:
		if !c.hasValue && len(vals) > 0 {
			add(c.end, 1, ` value="`+ui.EscapeText(vals[0])+`"`)
		}
	}
}

func nodeHTML(ctx context.Context, n ui.Node) string {
	var b strings.Builder
	n.Render(ctx, &b)
	return b.String()
}

// A spot is a place in a tree's statics: the byte off of static i.
type spot struct {
	t   *ui.Tree
	i   int
	off int
}

type insert struct {
	at   spot
	prio int // at one spot: the summary before a control's error
	seq  int
	s    string
}

// applyInserts gives t new statics, its own with the inserts, and a key of
// its own for them: derived from its key and the inserts, so one form's
// errors over one tree key one set of statics.
func applyInserts(t *ui.Tree, list []insert) {
	sort.SliceStable(list, func(a, b int) bool {
		x, y := list[a], list[b]
		if x.at.i != y.at.i {
			return x.at.i < y.at.i
		}
		if x.at.off != y.at.off {
			return x.at.off < y.at.off
		}
		if x.prio != y.prio {
			return x.prio < y.prio
		}
		return x.seq < y.seq
	})
	h := fnv.New64a()
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], t.Key)
	h.Write(n[:])
	h.Write([]byte("vk-form-errors"))
	statics := slices.Clone(t.Statics)
	for j := 0; j < len(list); {
		i := list[j].at.i
		src := t.Statics[i]
		var b strings.Builder
		last := 0
		for ; j < len(list) && list[j].at.i == i; j++ {
			in := list[j]
			b.WriteString(src[last:in.at.off])
			b.WriteString(in.s)
			last = in.at.off
			binary.LittleEndian.PutUint64(n[:], uint64(i)<<32|uint64(in.at.off))
			h.Write(n[:])
			h.Write([]byte(in.s))
			h.Write([]byte{0})
		}
		b.WriteString(src[last:])
		statics[i] = b.String()
	}
	t.Statics = statics
	t.Key = h.Sum64()
}

// formScan finds a form in a rendered tree by its submit binding (marker,
// the attribute the submit node rendered) and the controls in it, reading
// the statics as HTML far enough for that.
type formScan struct {
	marker string
	plain  bool // look for a form with no submit binding: the index'th of them
	index  int
	seen   int
	phase  int // 0: looking for the form; 1: in it; 2: past it

	form   *ui.Tree // the tree its start tag is in
	dynAt  int      // the dynamic of form holding the submit binding
	sumAt  spot     // after its start tag
	fdepth int      // the elements open in form, its own included

	controls []control
}

// control is a form control with a name written in the markup.
type control struct {
	name      string
	start     spot // its <
	end       spot // where attributes go: its > or the / of />
	id        string
	idDyn     bool // its id is a dynamic value
	described bool // it has aria-describedby

	tag        string // input, select or textarea
	typ        string // an input's type, lower case; "text" when it has none
	value      string // its written value
	hasValue   bool   // it has a value, written or dynamic
	hasChecked bool   // it has checked, written or dynamic
	emptyText  bool   // a textarea with nothing between its tags
	textAt     spot   // where its text goes, when emptyText
}

// the tag scanner's states
const (
	fText uint8 = iota
	fTagOpen
	fTagName
	fEndTag
	fInTag
	fAttrName
	fAfterName
	fBeforeValue
	fQuoted
	fUnquoted
	fBang
	fComment
	fRaw
)

type tagScan struct {
	st      uint8
	name    []byte // the tag's name, or the attribute's
	end     bool   // an end tag
	tag     string
	start   spot
	attr    string
	val     []byte
	quote   byte
	attrs   map[string]string
	dyn     map[string]bool
	slash   spot
	slashed bool
	isForm  bool
	bound   bool   // a form with a submit binding
	raw     string // in a raw text element: its tag
	window  []byte // its content's last bytes, to find its end tag
	rawN    int    // the bytes of raw text seen, its end tag's start included
	rawDyn  bool   // a dynamic value came in it
	rawCtl  int    // the textarea control it is the text of, as an index+1; 0: none
	dashes  int    // in <!…>: the dashes right after <!; in a comment: the dashes seen
	depth   int    // the elements open in this tree
}

var voidTags = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true, "link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true}

func (fs *formScan) tree(t *ui.Tree) {
	if t == nil || fs.phase == 2 {
		return
	}
	var tk tagScan
	for i, s := range t.Statics {
		for off := 0; off < len(s) && fs.phase < 2; off++ {
			fs.byte(&tk, t, spot{t, i, off}, s[off])
		}
		if fs.phase == 2 || i >= len(t.Dyn) {
			continue
		}
		fs.dyn(&tk, t, i, t.Dyn[i])
		if fs.phase == 2 {
			return
		}
	}
}

func (fs *formScan) dyn(tk *tagScan, t *ui.Tree, k int, d any) {
	if tk.st == fRaw {
		tk.rawDyn = true
		return
	}
	switch v := d.(type) {
	case string:
		switch tk.st {
		case fInTag, fAfterName, fTagName, fAttrName:
			tk.slashed = false
			if strings.Contains(v, " data-vk-on-submit=") {
				tk.bound = true
			}
			if fs.phase == 0 && !fs.plain && v == fs.marker && !tk.end {
				tk.isForm = true
				fs.form, fs.dynAt = t, k
			}
		case fQuoted, fUnquoted, fBeforeValue:
			if tk.dyn == nil {
				tk.dyn = map[string]bool{}
			}
			tk.dyn[tk.attr] = true
		}
	case *ui.Tree:
		if tk.st == fText {
			fs.tree(v)
		}
	case *ui.TreeList:
		if v == nil || tk.st != fText {
			return
		}
		for _, it := range v.Items {
			fs.tree(it)
		}
	}
}

func isNameChar(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_' || c == ':' || c == '.'
}

func isWS(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func (fs *formScan) byte(tk *tagScan, t *ui.Tree, at spot, c byte) {
	switch tk.st {
	case fText:
		if c == '<' {
			tk.st, tk.start = fTagOpen, at
		}
	case fTagOpen:
		switch {
		case c == '/':
			tk.st, tk.end, tk.name = fEndTag, true, tk.name[:0]
		case c == '!':
			tk.st, tk.dashes = fBang, 0
		case isNameChar(c):
			tk.st, tk.end = fTagName, false
			tk.name = append(tk.name[:0], c)
			tk.attrs, tk.dyn, tk.slashed, tk.isForm, tk.bound = nil, nil, false, false, false
		default:
			tk.st = fText
		}
	case fTagName:
		switch {
		case isNameChar(c):
			tk.name = append(tk.name, c)
		default:
			tk.tag = strings.ToLower(string(tk.name))
			tk.st = fInTag
			fs.inTag(tk, t, at, c)
		}
	case fEndTag:
		switch {
		case c == '>':
			fs.endTag(tk, t, strings.ToLower(string(tk.name)))
			tk.st = fText
		case isNameChar(c):
			tk.name = append(tk.name, c)
		}
	case fInTag:
		fs.inTag(tk, t, at, c)
	case fAttrName:
		switch {
		case isNameChar(c):
			tk.name = append(tk.name, c)
		case c == '=':
			tk.attr, tk.st, tk.val = strings.ToLower(string(tk.name)), fBeforeValue, tk.val[:0]
		default:
			tk.attr = strings.ToLower(string(tk.name))
			tk.setAttr("")
			tk.st = fAfterName
			fs.afterName(tk, t, at, c)
		}
	case fAfterName:
		fs.afterName(tk, t, at, c)
	case fBeforeValue:
		switch {
		case isWS(c):
		case c == '"' || c == '\'':
			tk.st, tk.quote = fQuoted, c
		case c == '>':
			tk.setAttr("")
			fs.startTag(tk, t, at)
		default:
			tk.st, tk.val = fUnquoted, append(tk.val[:0], c)
		}
	case fQuoted:
		if c == tk.quote {
			tk.setAttr(string(tk.val))
			tk.st = fInTag
			return
		}
		tk.val = append(tk.val, c)
	case fUnquoted:
		switch {
		case isWS(c):
			tk.setAttr(string(tk.val))
			tk.st = fInTag
		case c == '>':
			tk.setAttr(string(tk.val))
			fs.startTag(tk, t, at)
		default:
			tk.val = append(tk.val, c)
		}
	case fBang:
		switch {
		case c == '-' && tk.dashes < 2:
			tk.dashes++
			if tk.dashes == 2 {
				tk.st, tk.dashes = fComment, 0
			}
		case c == '>':
			tk.st = fText
		default:
			tk.dashes = 3 // a doctype or the like: to its >
		}
	case fComment:
		switch {
		case c == '-':
			tk.dashes++
		case c == '>' && tk.dashes >= 2:
			tk.st = fText
		default:
			tk.dashes = 0
		}
	case fRaw:
		tk.window = append(tk.window, c)
		tk.rawN++
		end := "</" + tk.raw
		if len(tk.window) > len(end) {
			tk.window = tk.window[len(tk.window)-len(end):]
		}
		if len(tk.window) == len(end) && strings.EqualFold(string(tk.window), end) {
			if i := tk.rawCtl; i > 0 && i <= len(fs.controls) && tk.rawN == len(end) && !tk.rawDyn {
				fs.controls[i-1].emptyText = true
				fs.controls[i-1].textAt = spot{t, at.i, at.off - len(end) + 1}
			}
			tk.rawCtl = 0
			tk.st, tk.end, tk.name, tk.window = fEndTag, true, append(tk.name[:0], tk.raw...), nil
		}
	}
}

func (tk *tagScan) setAttr(v string) {
	if tk.attrs == nil {
		tk.attrs = map[string]string{}
	}
	if _, ok := tk.attrs[tk.attr]; !ok {
		tk.attrs[tk.attr] = html.UnescapeString(v)
	}
}

func (fs *formScan) inTag(tk *tagScan, t *ui.Tree, at spot, c byte) {
	switch {
	case isWS(c):
	case c == '/':
		tk.slash, tk.slashed = at, true
	case c == '>':
		fs.startTag(tk, t, at)
	case isNameChar(c):
		tk.slashed = false
		tk.st, tk.name = fAttrName, append(tk.name[:0], c)
	}
}

func (fs *formScan) afterName(tk *tagScan, t *ui.Tree, at spot, c byte) {
	switch {
	case isWS(c):
	case c == '=':
		tk.st, tk.val = fBeforeValue, tk.val[:0]
		delete(tk.attrs, tk.attr) // set by its value
	case c == '/':
		tk.st, tk.slash, tk.slashed = fInTag, at, true
	case c == '>':
		fs.startTag(tk, t, at)
	case isNameChar(c):
		tk.slashed = false
		tk.st, tk.name = fAttrName, append(tk.name[:0], c)
	}
}

// startTag ends a start tag at its >.
func (fs *formScan) startTag(tk *tagScan, t *ui.Tree, at spot) {
	tk.st = fText
	end := at
	if tk.slashed {
		end = tk.slash
	}
	opens := !voidTags[tk.tag] && !tk.slashed
	if opens {
		tk.depth++
	}
	if fs.plain && fs.phase == 0 && tk.tag == "form" && !tk.bound {
		if _, ok := tk.attrs["data-vk-on-submit"]; !ok {
			if fs.seen == fs.index {
				tk.isForm = true
				fs.form, fs.dynAt = t, -1
			}
			fs.seen++
		}
	}
	switch {
	case tk.isForm:
		fs.phase = 1
		fs.sumAt = spot{t, at.i, at.off + 1}
		fs.fdepth = tk.depth
		if !opens {
			fs.phase = 2
		}
	case fs.phase == 1:
		if c, ok := tk.control(); ok {
			c.start, c.end = tk.start, end
			fs.controls = append(fs.controls, c)
			if opens && tk.tag == "textarea" {
				tk.rawCtl = len(fs.controls)
			}
		}
	}
	if opens && (tk.tag == "script" || tk.tag == "style" || tk.tag == "textarea" || tk.tag == "title") {
		tk.st, tk.raw, tk.window, tk.rawN, tk.rawDyn = fRaw, tk.tag, nil, 0, false
	}
}

func (fs *formScan) endTag(tk *tagScan, t *ui.Tree, tag string) {
	if voidTags[tag] {
		return
	}
	if fs.phase == 1 && t == fs.form && tk.depth <= fs.fdepth {
		fs.phase = 2
	}
	if tk.depth > 0 {
		tk.depth--
	}
}

// control is the start tag just read as a form control with a written
// name; false for anything else.
func (tk *tagScan) control() (control, bool) {
	switch tk.tag {
	case "select", "textarea":
	case "input":
		if !tk.dyn["type"] {
			switch strings.ToLower(strings.TrimSpace(tk.attrs["type"])) {
			case "hidden", "submit", "button", "reset", "image":
				return control{}, false
			}
		}
	default:
		return control{}, false
	}
	name, ok := tk.attrs["name"]
	if !ok || name == "" || tk.dyn["name"] {
		return control{}, false
	}
	_, described := tk.attrs["aria-describedby"]
	_, hasValue := tk.attrs["value"]
	_, hasChecked := tk.attrs["checked"]
	typ := "text"
	if tk.tag == "input" {
		if t := strings.ToLower(strings.TrimSpace(tk.attrs["type"])); t != "" {
			typ = t
		}
	}
	return control{name: name, id: tk.attrs["id"], idDyn: tk.dyn["id"], described: described || tk.dyn["aria-describedby"],
		tag: tk.tag, typ: typ, value: tk.attrs["value"], hasValue: hasValue || tk.dyn["value"], hasChecked: hasChecked || tk.dyn["checked"]}, true
}
