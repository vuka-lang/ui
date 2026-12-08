package host

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"html"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/vuka-lang/ui/v2"
)

// Deferred groups in the markup (vuka-lang/web#185): the await node is a
// section of a page showing deferred groups — what a Go page's
// <ui.Await key="orders"> and live <ui.Suspense> compile to:
//
//	await  {"t":"await", "groups":["orders"], "then":<tree>, "fallback":<tree-or-null>,
//	        "error":<tree-or-null>, "let":"err", "wait":200, "delay":150, "minShow":400}
//
// groups names the groups it waits for; fields (in place of groups) names
// deferred fields, which wait for their groups; with neither it waits for
// the groups of the deferred fields its then tree reads (none: then renders
// at once). fallback shows while any of them loads, error once a loader
// failed — inside it, the path [let] is the error's message — and then
// once all have loaded. wait, delay and minShow are milliseconds: a
// <ui.Suspense>'s timings, delay 0 showing the fallback at once. It
// renders as a ui.Await of the instance does, so it patches, holds the
// first render (wait) and hides a fast fallback (delay, minShow) exactly as
// a Go page's section does.

func init() {
	nodeFields[TAwait] = struct{ required, optional []string }{
		[]string{"t", "then"},
		[]string{"groups", "fields", "fallback", "error", "let", "wait", "delay", "minShow"},
	}
}

func (d *Dyn) decodeAwait(m map[string]json.RawMessage, at string) error {
	var err error
	names := func(f string) ([]string, error) {
		raw, ok := m[f]
		if !ok || isNull(raw) {
			return nil, nil
		}
		var out []string
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("%s.%s: want a list of names: %v", at, f, err)
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("%s.%s: an empty list (leave the key out)", at, f)
		}
		for _, n := range out {
			if !isIdent(n) {
				return nil, fmt.Errorf("%s.%s: %q isn't a name", at, f, n)
			}
		}
		return out, nil
	}
	if d.Groups, err = names("groups"); err != nil {
		return err
	}
	if d.Fields, err = names("fields"); err != nil {
		return err
	}
	if d.Groups != nil && d.Fields != nil {
		return fmt.Errorf("%s: an await names groups or fields, one of them", at)
	}
	if d.Then, err = decodeTree(m["then"], at+".then"); err != nil {
		return err
	}
	for _, t := range []struct {
		name string
		dst  **Tree
	}{{"fallback", &d.Fallback}, {"error", &d.Error}} {
		if raw, ok := m[t.name]; ok && !isNull(raw) {
			if *t.dst, err = decodeTree(raw, at+"."+t.name); err != nil {
				return err
			}
		}
	}
	if raw, ok := m["let"]; ok && !isNull(raw) {
		if err := json.Unmarshal(raw, &d.Let); err != nil || !isIdent(d.Let) {
			return fmt.Errorf("%s.let: %s isn't a name", at, short(raw))
		}
		if d.Error == nil {
			return fmt.Errorf("%s.let: names the error, and the await has no error tree", at)
		}
	}
	for _, t := range []struct {
		name string
		dst  **int64
	}{{"wait", &d.Wait}, {"delay", &d.Delay}, {"minShow", &d.MinShow}} {
		raw, ok := m[t.name]
		if !ok || isNull(raw) {
			continue
		}
		var ms float64
		if err := json.Unmarshal(raw, &ms); err != nil || ms < 0 || ms != float64(int64(ms)) || ms > 1<<40 {
			return fmt.Errorf("%s.%s: %s, not a whole number of milliseconds", at, t.name, short(raw))
		}
		v := int64(ms)
		*t.dst = &v
	}
	return nil
}

// checkAwait checks an await where it renders: between tags, in a page's
// tree (a template or a layout shows no group: it has none), each arm
// closing what it opens; against the component, its groups and fields
// are its own, and the groups it waits for are worked out.
func (d *Dyn) checkAwait(at string, tk *tokenizer, sc *scope) error {
	if d.hc.kind != stText {
		return fmt.Errorf("%s: an await renders between tags, not %s", at, tk.where())
	}
	switch {
	case sc != nil && sc.tpl != nil:
		return fmt.Errorf("%s: an await shows a live page's deferred groups, and template %s has none: show the group in the page", at, sc.tpl.Name)
	case sc != nil && sc.slots != nil:
		return fmt.Errorf("%s: an await shows a live page's deferred groups, and a layout has none: show the group in the page", at)
	}
	if d.Fallback != nil {
		d.Fallback.armRoot = rootTag(d.Fallback)
	}
	inner := sc
	if sc != nil {
		in := *sc
		in.inArm = true
		inner = &in
	}
	for _, arm := range []struct {
		name string
		t    *Tree
	}{{"then", d.Then}, {"fallback", d.Fallback}} {
		if arm.t != nil {
			if err := armBalanced(arm.t, at+"."+arm.name, *tk, inner); err != nil {
				return err
			}
		}
	}
	if d.Error != nil {
		errSc := inner
		if d.Let != "" && sc != nil {
			in := *inner
			in.loops = append(slices.Clip(inner.loops), d.Let)
			errSc = &in
		}
		if err := armBalanced(d.Error, at+".error", *tk, errSc); err != nil {
			return err
		}
	}
	if sc == nil || sc.deferred == nil {
		d.groups = d.Groups // no manifest: as written
		return nil
	}
	return d.resolveGroups(at, sc)
}

// resolveGroups works out the groups the await waits for, in order:
// groups as named, the groups of the fields named, or of the deferred
// fields then reads.
func (d *Dyn) resolveGroups(at string, sc *scope) error {
	d.groups = nil
	add := func(g string) {
		if !slices.Contains(d.groups, g) {
			d.groups = append(d.groups, g)
		}
	}
	switch {
	case d.Groups != nil:
		for _, g := range d.Groups {
			if !sc.groups[g] {
				return fmt.Errorf("%s.groups: the component defers no group %q%s", at, g, didYouMean(g, sortedKeys(sc.groups)))
			}
			add(g)
		}
	case d.Fields != nil:
		for _, f := range d.Fields {
			g, ok := sc.deferred[f]
			if !ok {
				what := "isn't a field of the component's state"
				if _, declared := sc.fields[f]; declared {
					what = "isn't deferred (deferred)"
				}
				return fmt.Errorf("%s.fields: %s %s%s", at, f, what, didYouMean(f, sortedKeys(sc.deferred)))
			}
			add(g)
		}
	default:
		treeReads(d.Then, slices.Clone(sc.loops), func(f string) {
			if g, ok := sc.deferred[f]; ok {
				add(g)
			}
		})
	}
	return nil
}

// treeReads calls read with the first segment of every path t reads that
// no loop (or await's let) around it binds, in the order they are written.
func treeReads(t *Tree, bound []string, read func(string)) {
	if t == nil {
		return
	}
	path := func(p Path) {
		if len(p) > 0 && !slices.Contains(bound, p[0]) {
			read(p[0])
		}
	}
	ops := func(os []Operand) {
		for _, o := range os {
			if !o.IsLit {
				path(o.P)
			}
		}
	}
	for i := range t.D {
		d := &t.D[i]
		switch d.T {
		case TValue:
			path(d.P)
		case TCat:
			ops(d.Parts)
		case TSend:
			ops(d.Args)
		case TIf:
			if d.C.Op == "" {
				path(d.C.P)
			} else {
				ops([]Operand{d.C.L, d.C.R})
			}
			treeReads(d.Then, bound, read)
			treeReads(d.Else, bound, read)
		case TFor:
			if d.Count != nil {
				ops([]Operand{*d.Count})
			} else {
				path(d.Over)
			}
			inner := append(slices.Clip(bound), d.As)
			if d.Index != "" {
				inner = append(inner, d.Index)
			}
			treeReads(d.Tree, inner, read)
		case TLet:
			bound = append(slices.Clip(bound), d.Name)
		case TTemporary:
			ops(d.Parts)
			treeReads(d.Tree, bound, read)
		case TLazy:
			treeReads(d.Tree, bound, read)
			treeReads(d.Else, bound, read)
			treeReads(d.Init, bound, read)
		case TCall:
			for _, n := range sortedKeys(d.Bind) {
				if o := d.Bind[n]; !o.IsLit {
					path(o.P)
				}
			}
			treeReads(d.Children, bound, read)
			for _, st := range d.slotTrees() {
				treeReads(st, bound, read)
			}
		case TCSlot:
			treeReads(d.Fallback, bound, read)
		case TAct:
			path(d.P)
		case TPart:
			treeReads(d.Fallback, bound, read)
			treeReads(d.Then, append(slices.Clip(bound), d.As), read)
			treeReads(d.Error, bound, read)
		case TAwait:
			treeReads(d.Then, bound, read)
			treeReads(d.Fallback, bound, read)
			eb := bound
			if d.Let != "" {
				eb = append(slices.Clip(bound), d.Let)
			}
			treeReads(d.Error, eb, read)
		}
	}
}

// await renders an await as a ui.Await of the instance rendering it:
// its fallback, its error or its then tree as the groups stand, with the
// section's timings. Rendered outside an instance, or waiting for no
// group, it is its then tree.
func (r *renderer) await(d *Dyn) (any, error) {
	if r.of == nil || len(d.groups) == 0 {
		t, err := r.tree(d.Then)
		if err != nil {
			return nil, err
		}
		return &ui.TreeList{Items: []*ui.Tree{t}}, nil
	}
	var failed error
	arm := func(t *Tree, let *loopVar) ui.Node {
		return &armNode{r: r, t: t, let: let, fail: &failed}
	}
	aw := ui.Await{
		Of:       r.of,
		Key:      d.groups[0],
		And:      d.groups[1:],
		Children: func() ui.Node { return arm(d.Then, nil) },
		Wait:     ms(d.Wait),
		Delay:    ms(d.Delay),
		MinShow:  ms(d.MinShow),
	}
	if d.Delay != nil && *d.Delay == 0 {
		aw.Delay = ui.Instant
	}
	seen := r.seenGroup(d.groups)
	switch {
	case d.Fallback != nil && seen != "":
		aw.Pending = &armNode{r: r, t: d.Fallback, fail: &failed, seen: seen}
	case d.Fallback != nil:
		aw.Pending = arm(d.Fallback, nil)
	case seen != "":
		aw.Pending = ui.RawHTML(`<span aria-busy="true" data-vk-seen="` + html.EscapeString(seen) + `"></span>`)
	}
	if d.Error != nil {
		aw.Error = func(err error) ui.Node {
			var let *loopVar
			if d.Let != "" {
				let = &loopVar{name: d.Let, item: err.Error()}
			}
			return arm(d.Error, let)
		}
	}
	t, err := ui.BuildTree(r.ctx, aw, false)
	if failed != nil {
		return nil, failed
	}
	return t, err
}

// seenGroup is the first of groups that loads when seen: its fallback is
// what the browser watches.
func (r *renderer) seenGroup(groups []string) string {
	if r.def == nil {
		return ""
	}
	for _, g := range groups {
		if dg := r.def.Deferred[g]; dg != nil && dg.When == WhenVisible {
			return g
		}
	}
	return ""
}

func ms(p *int64) time.Duration {
	if p == nil {
		return 0
	}
	return time.Duration(*p) * time.Millisecond
}

// armNode is an arm of an await rendered by the renderer of the tree
// holding it, its error's let bound; seen marks its root element as the
// fallback of a group loading when seen. A render error is kept in fail,
// for the await to return, as an if's arm's is.
type armNode struct {
	r    *renderer
	t    *Tree
	let  *loopVar
	seen string
	fail *error
}

func (a *armNode) RenderTree(ctx context.Context) (*ui.Tree, error) {
	r := *a.r
	if a.let != nil {
		r.vars = append(slices.Clip(a.r.vars), *a.let)
	}
	t, err := r.tree(a.t)
	if err != nil {
		*a.fail = err
		return nil, err
	}
	if a.seen != "" {
		t = markSeen(a.t, t, a.seen)
	}
	return t, nil
}

func (a *armNode) Render(ctx context.Context, w io.Writer) error {
	t, err := a.RenderTree(ctx)
	if err != nil {
		return err
	}
	var b strings.Builder
	t.HTML(&b, nil)
	_, err = io.WriteString(w, b.String())
	return err
}

// markSeen is t, the render of ir, with data-vk-seen="group" on its root
// element, when ir's markup is one element; t as it is otherwise (the
// fallback marks itself, data-vk-seen="group" written in its markup).
func markSeen(ir *Tree, t *ui.Tree, group string) *ui.Tree {
	at := ir.armRoot
	if at == 0 {
		return t
	}
	s := slices.Clone(t.Statics)
	s[0] = s[0][:at] + ` data-vk-seen="` + html.EscapeString(group) + `"` + s[0][at:]
	return &ui.Tree{Key: t.Key ^ seenKey(group), Statics: s, Dyn: t.Dyn}
}

func seenKey(group string) uint64 {
	h := fnv.New64a()
	h.Write([]byte("vuka host seen\x00" + group))
	return h.Sum64()
}
