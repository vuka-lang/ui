package host

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Showing, lazily rendering and forgetting (docs/ui/state.md "Showing and
// Hiding", "Rendering When First Shown"; docs/web/live.md "Content Sent
// Once"), as nodes of the IR rendered by the same code a Go component's
// ui.Show, show=, ui.Lazy and ui.Temporary are, so the markup and the
// protocol are the Go components'.
//
//	show      {"t":"show", "x":<expr>, "as":"attr"|"el"}
//	temporary {"t":"temporary", "of":<value-or-literal>, "tree":<tree>}
//	lazy      {"t":"lazy", "when":<expr>, "tree":<tree>, "loading":<tree-or-null>, "each":true, "seen":true, "bare":true}
//	scope     {"t":"scope", "name":"ui.Dialog", "states":["Show"]}
//	bclass    {"t":"bclass", "parts":[<value-or-literal>…], "on":{"selected":<expr>}}
//
// A bclass node is an element's class attribute with class:name toggles
// reading signals, between its start tag's attributes: the class list of
// its parts (a cat's, whose parts may toggle on a condition of the
// server's) with each name of "on" whose expression holds, and the
// runtime's data-vk-b-class, which the browser follows as the signals
// change, toggling the names and leaving the element's other classes be.
//
// A show node renders between a start tag's attributes: the show=
// attribute's hidden and data-vk-v ("attr"), or <ui.Show>'s <vk-show>
// attributes ("el": data-vk-show and display: contents, or hidden), for
// the static start tag it sits in. Its expression reads signals as a
// binding's does; the browser shows and hides the element as they change.
// An expression reading none is rendered hidden or not, with no binding.
//
// A temporary node is content the browser keeps and the server forgets:
// its tree renders and is sent whole the first time and whenever the value
// of "of" is another one, which the engine compares by content (the host
// returns the state afresh at each call, so a Go value's identity says
// nothing); each later render leaves it as the browser has it.
//
// A lazy node is a region rendered when the browser first shows it
// (ui.Lazy): its first render holds an empty region in the tree's place,
// busy, showing the loading tree (or the default placeholder), and the
// runtime asks for the content over the page's connection when "when"
// holds (and, with seen, when the region is near the viewport); "each"
// renders it again each time it shows, "bare" leaves showing to the
// element around it.

// Node types (Dyn.T) of this file.
const (
	TShow      = "show"
	TTemporary = "temporary"
	TLazy      = "lazy"
	TBindClass = "bclass"
	TScope     = "scope"
)

// The forms of a show node (Dyn.As).
const (
	ShowAttr = "attr"
	ShowEl   = "el"
)

func init() {
	nodeFields[TShow] = struct{ required, optional []string }{[]string{"t", "x"}, []string{"as"}}
	nodeFields[TTemporary] = struct{ required, optional []string }{[]string{"t", "of", "tree"}, nil}
	nodeFields[TBindClass] = struct{ required, optional []string }{[]string{"t", "parts", "on"}, nil}
	nodeFields[TScope] = struct{ required, optional []string }{[]string{"t", "name"}, []string{"states"}}
	nodeFields[TLazy] = struct{ required, optional []string }{[]string{"t", "when", "tree"}, []string{"loading", "each", "seen", "bare", "init"}}
}

func (d *Dyn) decodeShow(m map[string]json.RawMessage, at string) error {
	var err error
	switch d.T {
	case TScope:
		if err := json.Unmarshal(m["name"], &d.As); err != nil || strings.TrimSpace(d.As) == "" || strings.ContainsAny(d.As, " \t\n\"'<>") {
			return fmt.Errorf("%s.name: want a component's name", at)
		}
		if raw, ok := m["states"]; ok {
			if err := json.Unmarshal(raw, &d.Names); err != nil {
				return fmt.Errorf("%s.states: want a list of signal names", at)
			}
		}
		return nil
	case TBindClass:
		if d.Parts, err = decodeOperands(m["parts"], at+".parts"); err != nil {
			return err
		}
		d.Classes = true
		var on map[string]json.RawMessage
		if err := json.Unmarshal(m["on"], &on); err != nil || len(on) == 0 {
			return fmt.Errorf("%s.on: want an object of class names and expressions", at)
		}
		d.Toggles = make(map[string]*Expr, len(on))
		for n, raw := range on {
			if strings.TrimSpace(n) == "" || strings.ContainsAny(n, " \t\n\"'<>") {
				return fmt.Errorf("%s.on: %q isn't a class's name", at, n)
			}
			if d.Toggles[n], err = decodeExpr(raw, at+".on."+n); err != nil {
				return err
			}
		}
		return nil
	case TShow:
		d.As = ShowAttr
		if a, ok := m["as"]; ok {
			if err := json.Unmarshal(a, &d.As); err != nil || d.As != ShowAttr && d.As != ShowEl {
				return fmt.Errorf("%s.as: %s, not attr or el", at, short(a))
			}
		}
		d.X, err = decodeExpr(m["x"], at+".x")
		return err
	case TTemporary:
		if d.Parts, err = decodeOperands(append(append([]byte{'['}, m["of"]...), ']'), at+".of"); err != nil {
			return err
		}
		d.Tree, err = decodeTree(m["tree"], at+".tree")
		return err
	}
	if d.X, err = decodeExpr(m["when"], at+".when"); err != nil {
		return err
	}
	if d.Tree, err = decodeTree(m["tree"], at+".tree"); err != nil {
		return err
	}
	if l, ok := m["loading"]; ok && !isNull(l) {
		if d.Else, err = decodeTree(l, at+".loading"); err != nil {
			return err
		}
	}
	if i, ok := m["init"]; ok && !isNull(i) {
		if d.Init, err = decodeTree(i, at+".init"); err != nil {
			return err
		}
	}
	for name, dst := range map[string]*bool{"each": &d.Each, "seen": &d.Seen, "bare": &d.Bare} {
		if v, ok := m[name]; ok {
			if err := json.Unmarshal(v, dst); err != nil {
				return fmt.Errorf("%s.%s: want a bool", at, name)
			}
		}
	}
	return nil
}

func (d *Dyn) checkShow(at string, tk *tokenizer, sc *scope) error {
	switch d.T {
	case TScope:
		if d.hc.kind != stInTag {
			return fmt.Errorf("%s: a scope renders between a start tag's attributes, not %s", at, tk.where())
		}
		for _, n := range d.Names {
			if err := sc.signal(Path{n}, at+".states", ""); err != nil {
				return err
			}
		}
		return nil
	case TBindClass:
		if d.hc.kind != stInTag {
			return fmt.Errorf("%s: a class binding renders between a start tag's attributes, not %s", at, tk.where())
		}
		for i, o := range d.Parts {
			if err := checkOperand(o, fmt.Sprintf("%s.parts[%d]", at, i), sc); err != nil {
				return err
			}
		}
		for _, n := range slices.Sorted(maps.Keys(d.Toggles)) {
			if err := checkExpr(d.Toggles[n], at+".on."+n, sc); err != nil {
				return err
			}
		}
		return nil
	case TShow:
		if d.hc.kind != stInTag {
			return fmt.Errorf("%s: a show renders between a start tag's attributes, not %s", at, tk.where())
		}
		return checkExpr(d.X, at+".x", sc)
	case TTemporary:
		if d.hc.kind != stText {
			return fmt.Errorf("%s: a temporary region renders between tags, not %s", at, tk.where())
		}
		if err := checkOperand(d.Parts[0], at+".of", sc); err != nil {
			return err
		}
		return armBalanced(d.Tree, at+".tree", *tk, sc)
	}
	if d.hc.kind != stText {
		return fmt.Errorf("%s: a lazy region renders between tags, not %s", at, tk.where())
	}
	if sc != nil && sc.slots != nil {
		return fmt.Errorf("%s: a layout holds no lazy region: layouts are stateless", at)
	}
	if err := checkExpr(d.X, at+".when", sc); err != nil {
		return err
	}
	for _, arm := range []struct {
		name string
		t    *Tree
	}{{"tree", d.Tree}, {"loading", d.Else}} {
		if arm.t == nil {
			continue
		}
		if err := armBalanced(arm.t, at+"."+arm.name, *tk, sc); err != nil {
			return err
		}
	}
	if d.Init != nil {
		var in tokenizer
		if err := in.feed("<x "); err != nil {
			return err
		}
		return armBalanced(d.Init, at+".init", in, sc)
	}
	return nil
}

// exprSignals reports whether x reads a signal: the browser's to follow.
func exprSignals(x *Expr) bool {
	if x.Sig != nil {
		return true
	}
	for i := range x.Args {
		if exprSignals(&x.Args[i]) {
			return true
		}
	}
	return false
}

// bclass renders a class attribute with toggles reading signals, and the
// binding the browser follows.
func (r *renderer) bclass(d *Dyn) (any, error) {
	list, err := r.catClasses(d)
	if err != nil {
		return nil, &RenderError{"class list", err}
	}
	on := map[string]bool{}
	for _, n := range strings.Fields(list) {
		on[n] = true
	}
	obj := map[string]any{}
	for _, n := range slices.Sorted(maps.Keys(d.Toggles)) {
		x, err := r.exprJSON(d.Toggles[n])
		if err != nil {
			return nil, &RenderError{"class " + n, err}
		}
		obj[n] = x
		for _, w := range strings.Fields(n) {
			on[w] = jsTruthy(r.eval(d.Toggles[n]))
		}
	}
	names := make([]string, 0, len(on))
	for n, ok := range on {
		if ok {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	j, err := marshal([]any{"class", obj})
	if err != nil {
		return nil, &RenderError{"class binding", err}
	}
	return ` class="` + ui.EscapeText(strings.Join(names, " ")) + `" data-vk-b-class="` + ui.EscapeText(string(j)) + `"`, nil
}

// show renders a show node's attributes.
func (r *renderer) show(d *Dyn) (any, error) {
	on, err := r.showWhen(d.X, "show")
	if err != nil {
		return nil, err
	}
	var j string
	if exprSignals(d.X) {
		x, err := r.exprJSON(d.X)
		if err != nil {
			return nil, &RenderError{"show", err}
		}
		b, err := marshal(x)
		if err != nil {
			return nil, &RenderError{"show", err}
		}
		j = ui.EscapeText(string(b))
	}
	var s string
	switch {
	case d.As == ShowEl && on:
		s = ` style="display: contents"`
	case !on:
		s = ` hidden`
	}
	if j != "" {
		if d.As == ShowEl {
			s = ` data-vk-show="` + j + `"` + s
		} else {
			s += ` data-vk-v="` + j + `"`
		}
	}
	return s, nil
}

// showWhen is the bool a show's expression has at render.
func (r *renderer) showWhen(x *Expr, what string) (bool, error) {
	switch v := r.eval(x).(type) {
	case bool:
		return v, nil
	case nil:
		return false, nil
	default:
		return false, &RenderError{what, fmt.Errorf("it reads %s, not a bool", jsonType(v))}
	}
}

// temporary renders a temporary region: its content's frames marked with
// what it shows, which the session compares and drops once sent.
func (r *renderer) temporary(d *Dyn) (any, error) {
	v := r.operand(d.Parts[0])
	b, err := marshal(v)
	if err != nil {
		return nil, &RenderError{"temporary", err}
	}
	h := fnv.New64a()
	h.Write(b)
	stamp := "t" + strconv.FormatUint(h.Sum64(), 36)
	if r.ctx != nil {
		ui.NoteTempRegion(r.ctx)
	}
	t, err := r.tree(d.Tree)
	if err != nil {
		return nil, err
	}
	return &ui.TreeList{Items: []*ui.Tree{t}, Temp: stamp}, nil
}

// lazy renders a lazy region as ui.Lazy renders it for the instance.
func (r *renderer) lazy(d *Dyn) (any, error) {
	on, err := r.showWhen(d.X, "lazy")
	if err != nil {
		return nil, err
	}
	var when any = on
	if exprSignals(d.X) {
		x, err := r.exprJSON(d.X)
		if err != nil {
			return nil, &RenderError{"lazy", err}
		}
		j, err := marshal(x)
		if err != nil {
			return nil, &RenderError{"lazy", err}
		}
		when = ui.BindExpr(on, string(j))
	}
	p := ui.LazyProps{When: when, Each: d.Each, Seen: d.Seen, Bare: d.Bare, Children: r.markup(d.Tree, "", nil)}
	if d.Else != nil {
		p.Loading = r.markup(d.Else, "", nil)
	}
	t, err := ui.BuildTree(r.context(), ui.Lazy(p), false)
	if err != nil {
		return nil, &RenderError{"lazy", err}
	}
	if d.Init != nil {
		attrs, err := r.flat(d.Init)
		if err != nil {
			return nil, &RenderError{"lazy", err}
		}
		t = ui.WithStartAttrs(t, attrs)
	}
	return t, nil
}

// scope renders what the component's script finds its root by: the
// component's name (data-vk-s) and its signals by name (data-vk-st),
// which ctx.state(name) reaches.
func (r *renderer) scope(d *Dyn) (any, error) {
	out := make(map[string]any, len(d.Names))
	for _, n := range d.Names {
		v, err := r.stateProp(&Expr{Sig: Path{n}})
		if err != nil {
			return nil, &RenderError{"state " + n, err}
		}
		out[scriptStateName(n)] = v
	}
	s := ` data-vk-s="` + ui.EscapeText(d.As) + `"`
	if len(out) == 0 {
		return s, nil
	}
	b, err := marshal(out)
	if err != nil {
		return nil, &RenderError{"states", err}
	}
	return s + ` data-vk-st="` + ui.EscapeText(string(b)) + `"`, nil
}

// scriptStateName is a signal's name as a script asks for it: the field's
// with its first letter lower-cased.
func scriptStateName(n string) string {
	if n == "" {
		return n
	}
	return strings.ToLower(n[:1]) + n[1:]
}
