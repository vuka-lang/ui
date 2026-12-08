package host

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Islands (vuka-lang/vuka docs/design/host-engine.md, "Islands"): browser
// components the vuka command builds from a host build's islands
// directory (vuka islands), which a tree places with an island node:
//
//	island  {"t":"island", "name":"Counter", "client":"load", "arg":"…", "props":{"count":<value-or-literal>…},
//	         "events":{"onPick":"Pick"}, "once":false, "fallback":<tree-or-null>, "children":<tree-or-null>}
//
// It renders the host element the browser runtime mounts an island in —
// the markup ui.MountIsland renders for a Go page's island, attribute for
// attribute: its placement (data-vk-s), name, strategy, props as JSON
// (each value read from the state at render), once, a function prop's
// handler (data-vk-on-<prop>, the live component's event, sent with the
// call's first argument), the fallback, and the component's own content
// in a <template data-vk-slot>. The props are the tree's one dynamic a
// re-render changes, so a patch carries only them, and the runtime hands
// the mounted component its new props without remounting it, as for a Go
// page. The manifest's "islands" names the built islands the engine
// serves (Islands).

// TIsland is an island node's type.
const TIsland = "island"

// Island is an island node's own members.
type Island struct {
	Name     string             `json:"name"`
	Client   string             `json:"client"`
	Arg      string             `json:"arg,omitempty"`
	Props    map[string]Operand `json:"props"`
	Events   map[string]string  `json:"events,omitempty"`
	Once     bool               `json:"once,omitempty"`
	Fallback *Tree              `json:"fallback"`

	// what Check works out: the host element's statics around its
	// dynamics (the props, each function prop's handler, the fallback and
	// the content), their fingerprint, the events in order
	site   string
	s      []string
	key    uint64
	events []string
}

// Strategies are the hydration strategies an island node names.
var Strategies = []string{"load", "idle", "visible", "media", "only"}

// Islands is the manifest's islands: Dir, a directory the host keeps
// built by vuka islands — its manifest.json and the chunks under i/,
// laid out as a Go app's built islands — absolute or relative to the
// engine's working directory. The engine serves it as a Go app's.
type Islands struct {
	Dir string `json:"dir"`
}

func init() {
	nodeFields[TIsland] = struct{ required, optional []string }{
		[]string{"t", "name", "client", "props"},
		[]string{"arg", "events", "once", "fallback", "children"},
	}
}

// decodeIsland reads an island's members, m, into d.
func (d *Dyn) decodeIsland(m map[string]json.RawMessage, at string) error {
	is := &Island{}
	str := func(name string, dst *string) error {
		if err := json.Unmarshal(m[name], dst); err != nil {
			return fmt.Errorf("%s.%s: want a string: %v", at, name, err)
		}
		return nil
	}
	if err := str("name", &is.Name); err != nil {
		return err
	}
	if !isIdent(is.Name) {
		return fmt.Errorf("%s.name: %q isn't an island's name", at, is.Name)
	}
	if err := str("client", &is.Client); err != nil {
		return err
	}
	if !slices.Contains(Strategies, is.Client) {
		return fmt.Errorf("%s.client: %q, not %s", at, is.Client, strings.Join(Strategies, ", "))
	}
	if _, ok := m["arg"]; ok {
		if err := str("arg", &is.Arg); err != nil {
			return err
		}
	}
	switch {
	case is.Arg != "" && is.Client != "visible" && is.Client != "media":
		return fmt.Errorf("%s.arg: the %s strategy takes none (visible a root margin, media a query)", at, is.Client)
	case is.Client == "media" && is.Arg == "":
		return fmt.Errorf("%s: the media strategy takes its query (arg)", at)
	}
	var props map[string]json.RawMessage
	if err := json.Unmarshal(m["props"], &props); err != nil || props == nil {
		return fmt.Errorf("%s.props: want an object of the props' values", at)
	}
	is.Props = make(map[string]Operand, len(props))
	for name, raw := range props {
		if name == "" {
			return fmt.Errorf("%s.props: an empty prop name", at)
		}
		o, err := decodeOperand(raw, at+".props."+name)
		if err != nil {
			return err
		}
		is.Props[name] = o
	}
	if e, ok := m["events"]; ok && !isNull(e) {
		if err := json.Unmarshal(e, &is.Events); err != nil {
			return fmt.Errorf("%s.events: want an object of the function props' events: %v", at, err)
		}
		for prop, ev := range is.Events {
			switch {
			case prop == "" || emitNorm(prop) == "":
				return fmt.Errorf("%s.events: %q isn't a prop's name", at, prop)
			case !isIdent(ev):
				return fmt.Errorf("%s.events.%s: %q isn't an event's name", at, prop, ev)
			}
			if _, ok := is.Props[prop]; ok {
				return fmt.Errorf("%s.events.%s: %s is a prop too", at, prop, prop)
			}
		}
	}
	if o, ok := m["once"]; ok {
		if err := json.Unmarshal(o, &is.Once); err != nil {
			return fmt.Errorf("%s.once: want a bool: %v", at, err)
		}
	}
	for _, f := range []struct {
		name string
		dst  **Tree
	}{{"fallback", &is.Fallback}, {"children", &d.Children}} {
		if raw, ok := m[f.name]; ok && !isNull(raw) {
			t, err := decodeTree(raw, at+"."+f.name)
			if err != nil {
				return err
			}
			*f.dst = t
		}
	}
	d.Island = is
	return nil
}

// emitNorm is a function prop's name as the host element's attribute
// spells it, data-vk-on-<emitNorm>: its letters lower-cased and digits,
// as ui's emitAttr; the runtime finds it by the same.
func emitNorm(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r - 'A' + 'a')
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// checkIsland checks an island where it stands — in text, outside a
// layout — its props' paths in the scope, its events the component's,
// its fallback and content balanced.
func (d *Dyn) checkIsland(at string, tk *tokenizer, sc *scope) error {
	is := d.Island
	if d.hc.kind != stText {
		return fmt.Errorf("%s: an island renders in text, not %s", at, tk.where())
	}
	if sc != nil && sc.slots != nil {
		return fmt.Errorf("%s: a layout places no islands: layouts are stateless (place %s in the page)", at, is.Name)
	}
	for _, name := range sortedKeys(is.Props) {
		if o := is.Props[name]; o.X != nil {
			if err := checkExpr(o.X, at+".props."+name, sc); err != nil {
				return err
			}
		} else if !o.IsLit {
			if err := sc.check(o.P, at+".props."+name); err != nil {
				return err
			}
		}
	}
	is.events = sortedKeys(is.Events)
	if sc != nil && sc.events != nil {
		for _, p := range is.events {
			if e := is.Events[p]; !sc.events[e] {
				return fmt.Errorf("%s.events.%s: event %q isn't one the component declares (events)", at, p, e)
			}
		}
	}
	for _, sub := range []struct {
		name string
		t    *Tree
	}{{"fallback", is.Fallback}, {"children", d.Children}} {
		if sub.t != nil {
			if err := armBalanced(sub.t, at+"."+sub.name, *tk, sc); err != nil {
				return err
			}
		}
	}
	return nil
}

// placeIslands gives each island of t, in order, its placement — the
// stable id the browser runtime and the diff know it by, owner's and its
// place in owner's trees, as a Go template's hole gives its island its
// site — and its host element's statics.
func placeIslands(t *Tree, owner string) {
	n := 0
	walk(t, func(d *Dyn) {
		if d.T != TIsland {
			return
		}
		d.Island.site = "host:" + owner + "#i" + strconv.Itoa(n)
		n++
		d.Island.statics(d.Children != nil)
	})
}

// statics works out the host element's statics, ui.MountIsland's markup:
//
//	<vk-island data-vk-s="…" data-vk-island="…" data-vk-client="…"[ data-vk-media|rootmargin="…"]
//	  data-vk-props="PROPS"[ data-vk-once]HANDLER…>FALLBACK[<template data-vk-slot>CONTENT</template>]</vk-island>
func (is *Island) statics(content bool) {
	var b strings.Builder
	b.WriteString(`<vk-island data-vk-s="` + ui.EscapeText(is.site) + `" data-vk-island="` + ui.EscapeText(is.Name) + `" data-vk-client="` + ui.EscapeText(is.Client) + `"`)
	switch {
	case is.Client == "media" && is.Arg != "":
		b.WriteString(` data-vk-media="` + ui.EscapeText(is.Arg) + `"`)
	case is.Client == "visible" && is.Arg != "":
		b.WriteString(` data-vk-rootmargin="` + ui.EscapeText(is.Arg) + `"`)
	}
	b.WriteString(` data-vk-props="`)
	s := []string{b.String()}
	tail := `"`
	if is.Once {
		tail += ` data-vk-once`
	}
	s = append(s, tail)
	for range is.events {
		s = append(s, "")
	}
	s[len(s)-1] += ">"
	if is.Fallback != nil {
		s = append(s, "")
	}
	if content {
		s[len(s)-1] += `<template data-vk-slot>`
		s = append(s, `</template>`)
	}
	s[len(s)-1] += `</vk-island>`
	is.s = s
	h := fnv.New64a()
	h.Write([]byte("vuka host island\x00"))
	for _, x := range s {
		h.Write([]byte(strconv.Itoa(len(x))))
		h.Write([]byte{0})
		h.Write([]byte(x))
	}
	is.key = h.Sum64()
}

// island renders an island's host element: a tree of its own, its props
// read in the scope it stands in.
func (r *renderer) island(d *Dyn) (any, error) {
	is := d.Island
	if is.s == nil {
		return nil, &RenderError{"island " + is.Name, fmt.Errorf("the island isn't placed: decode its tree in a manifest")}
	}
	props := make(map[string]any, len(is.Props)+len(is.Events))
	for name, o := range is.Props {
		if o.X != nil && exprSignals(o.X) {
			p, err := r.stateProp(o.X)
			if err != nil {
				return nil, &RenderError{"island " + is.Name, fmt.Errorf("prop %s: %w", name, err)}
			}
			props[name] = p
			continue
		}
		props[name] = r.operand(o)
	}
	for _, p := range is.events {
		props[p] = map[string]string{"$vk": "fn", "e": emitNorm(p)}
	}
	j, err := marshal(props)
	if err != nil {
		return nil, &RenderError{"island " + is.Name, err}
	}
	dyn := make([]any, 0, len(is.s)-1)
	dyn = append(dyn, ui.EscapeText(string(j)))
	for _, p := range is.events {
		if r.id == "" {
			dyn = append(dyn, "")
			continue
		}
		dyn = append(dyn, ` data-vk-on-`+emitNorm(p)+`="`+ui.EscapeText(r.id+":"+is.Events[p])+`"`)
	}
	for _, t := range []*Tree{is.Fallback, d.Children} {
		if t == nil {
			continue
		}
		tr, err := r.tree(t)
		if err != nil {
			return nil, err
		}
		dyn = append(dyn, &ui.TreeList{Items: []*ui.Tree{tr}})
	}
	return &ui.Tree{Key: is.key, Statics: is.s, Dyn: dyn}, nil
}

// PlacedIslands are the names of the islands the manifest's trees place,
// sorted: what its islands must have built.
func (m *Manifest) PlacedIslands() []string {
	set := map[string]bool{}
	visit := func(t *Tree) {
		walk(t, func(d *Dyn) {
			if d.T == TIsland {
				set[d.Island.Name] = true
			}
		})
	}
	for _, c := range m.Components {
		if c != nil {
			visit(c.IR)
		}
	}
	for _, t := range m.Templates {
		if t != nil {
			visit(t.IR)
		}
	}
	return sortedKeys(set)
}

// checkIslands checks the manifest's islands against its trees: a tree
// placing one needs them declared.
func (m *Manifest) checkIslands() error {
	if m.Islands != nil && m.Islands.Dir == "" {
		return fmt.Errorf("islands.dir: an empty path (leave \"islands\" out for none)")
	}
	if placed := m.PlacedIslands(); len(placed) > 0 && m.Islands == nil {
		return fmt.Errorf("the trees place islands (%s), and the manifest declares none: \"islands\": {\"dir\": …}, the directory vuka islands builds them into", strings.Join(placed, ", "))
	}
	return nil
}

// decodeIslands reads the manifest's islands.
func decodeIslands(raw json.RawMessage) (*Islands, error) {
	if len(raw) == 0 || isNull(raw) {
		return nil, nil
	}
	var is Islands
	if err := strict(raw, &is); err != nil {
		return nil, fmt.Errorf("host: manifest: islands: %v", err)
	}
	return &is, nil
}

// fallback is the island's fallback; nil for no island.
func (is *Island) fallback() *Tree {
	if is == nil {
		return nil
	}
	return is.Fallback
}

// marshal is the node as the IR writes it, children its content.
func (is *Island) marshal(children *Tree) ([]byte, error) {
	props := is.Props
	if props == nil {
		props = map[string]Operand{}
	}
	return json.Marshal(struct {
		T        string             `json:"t"`
		Name     string             `json:"name"`
		Client   string             `json:"client"`
		Arg      string             `json:"arg,omitempty"`
		Props    map[string]Operand `json:"props"`
		Events   map[string]string  `json:"events,omitempty"`
		Once     bool               `json:"once,omitempty"`
		Fallback *Tree              `json:"fallback"`
		Children *Tree              `json:"children"`
	}{TIsland, is.Name, is.Client, is.Arg, props, is.Events, is.Once, is.Fallback, children})
}
