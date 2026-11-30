package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/vuka-lang/ui/v2/internal/bridge"
)

// Frames of a client component's program (vuka's
// docs/rfc/client-components.md §5, step 2): a branch whose arms are
// markup, ["if", [[cond, T], …, [null, T]]], and a keyed range over a list,
// ["for", list, key, value, T], where the key and the value name the
// loop's locals (["l", name] in its expressions) and T each item's markup.
// The compiler writes each T as {"tpl": i, "h": [arg…]}: the i-th template
// it handed ClientProgram — the source of the ui.HTML call the Go render
// makes for that markup — and what each of the template's values is to
// the browser: ["h", x], an expression; ["f", slot], a frame; ["k", m],
// the m-th value the mount renders on the server (a handler, a constant).
// registerProgram compiles each T against its template's plan, the
// statics the HTML renderer writes around its dynamics, so the browser
// writes exactly what the server does:
//
//	{"s": [static…], "d": [["t", x] | ["a", name, x] | ["u", name, x, media] | ["k", m] | ["f", slot] | null…]}
//
// "t" is text, "a" an attribute written whole as attrValue writes it, "u"
// a URL attribute sanitized as sanitizeURL does, null a dynamic the
// browser writes nothing for (the key attribute, whose data-vk-key the
// compiler writes beside it).
//
// The Go render marks each frame's place with comments, <!--vk-c:slot-->
// and <!--/vk-c-->, so the browser finds it in the server's markup.

// clientSlotCtx is where a mount's server value goes in its template: an
// attribute of a tag, else a child.
type clientSlotCtx struct {
	attr      bool
	tag, name string
}

// compileFrames replaces each template reference in the program's slots
// with the template compiled, and notes where each mount value goes.
func (p *clientProgram) compileFrames(slots []json.RawMessage, tmpls []string) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, len(slots))
	for i, s := range slots {
		var v any
		dec := json.NewDecoder(bytes.NewReader(s))
		dec.UseNumber()
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		v, err := p.compileRefs(v, tmpls)
		if err != nil {
			return nil, fmt.Errorf("slot %d: %w", i, err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		out[i] = b
	}
	return out, nil
}

func (p *clientProgram) compileRefs(v any, tmpls []string) (any, error) {
	switch x := v.(type) {
	case []any:
		for i := range x {
			y, err := p.compileRefs(x[i], tmpls)
			if err != nil {
				return nil, err
			}
			x[i] = y
		}
		return x, nil
	case map[string]any:
		n, ok := x["tpl"].(json.Number)
		if !ok {
			return x, nil
		}
		i, err := n.Int64()
		if err != nil || i < 0 || int(i) >= len(tmpls) {
			return nil, fmt.Errorf("template %s: the program has %d", n, len(tmpls))
		}
		h, _ := x["h"].([]any)
		t, err := htmlTemplate(tmpls[i])
		if err != nil {
			return nil, err
		}
		return p.compileTemplate(t, h, nil)
	}
	return v, nil
}

// compileTemplate is template src compiled for the browser, its values
// as h says. With root, src is the component's own markup (a root's
// template, §11): its values are also the mount, ["m"], and its spots,
// ["x", slot], and its server values go to root, which renders them from
// a prototype of the component.
func (p *clientProgram) compileTemplate(t *tmpl, h []any, root *clientRoot) (map[string]any, error) {
	if len(h) != len(t.labels) {
		return nil, fmt.Errorf("template %s takes %d values; the program gives %d", t.site, len(t.labels), len(h))
	}
	statics := []string{""}
	var dyns []any
	if t.static != nil || t.plan == nil {
		if root != nil {
			return nil, fmt.Errorf("template %s: a component's markup has its mount", t.site)
		}
		var b strings.Builder
		if err := Walk(context.Background(), t.static, &HTMLRenderer{w: &b}); err != nil {
			return nil, err
		}
		statics[0] = b.String()
		return map[string]any{"s": statics, "d": []any{}}, nil
	}
	if len(t.plan.slots) != len(t.slots) {
		return nil, fmt.Errorf("template %s: its plan has %d dynamics for %d slots", t.site, len(t.plan.slots), len(t.slots))
	}
	if root != nil {
		root.fp, root.mount = t.fp, -1
	}
	statics = t.plan.statics
	for i, s := range t.slots {
		ps := t.plan.slots[i]
		if s.op == nil || s.kind != kChild && s.kind != kValue {
			if root != nil && s.kind != kText && s.kind != kSet {
				// a server value made of parts: the whole attribute, the prototype's
				root.ks, root.at = append(root.ks, clientSlotCtx{attr: true, tag: ps.tag, name: ps.name}), append(root.at, i)
				dyns = append(dyns, []any{"k", len(root.ks) - 1})
				continue
			}
			return nil, fmt.Errorf("template %s: %s can't be a client component's (a toggled class, part of a value, an attribute set or text in a title)", t.site, s.where)
		}
		arg, _ := h[s.op.arg].([]any)
		if len(arg) < 1 || len(arg) < 2 && (root == nil || arg[0] != "m") {
			return nil, fmt.Errorf("template %s: value %d is %v", t.site, s.op.arg, h[s.op.arg])
		}
		kind, _ := arg[0].(string)
		switch {
		case s.kind == kValue && ps.name == "key":
			dyns = append(dyns, nil)
		case root != nil && kind == "m" && s.kind == kValue && ps.name == "data-vk-c":
			root.mount = i
			dyns = append(dyns, []any{"m"})
		case root != nil && kind == "x" && s.kind == kChild:
			dyns = append(dyns, []any{"s", arg[1]})
		case root != nil && kind == "x" && ps.name != "style" && !s.event:
			url, media := 0, 0
			if isURLAttr(ps.tag, ps.name) {
				url = 1
			}
			if mediaAttr(ps.tag, ps.name) {
				media = 1
			}
			dyns = append(dyns, []any{"b", ps.name, arg[1], url, media})
		case root != nil && kind == "k":
			root.ks, root.at = append(root.ks, clientSlotCtx{attr: s.kind == kValue, tag: ps.tag, name: ps.name}), append(root.at, i)
			dyns = append(dyns, []any{"k", len(root.ks) - 1})
		case kind == "k":
			n, _ := arg[1].(json.Number)
			m, err := n.Int64()
			if err != nil {
				return nil, fmt.Errorf("template %s: mount value %v", t.site, arg[1])
			}
			for int(m) >= len(p.kctx) {
				p.kctx = append(p.kctx, clientSlotCtx{})
			}
			p.kctx[m] = clientSlotCtx{attr: s.kind == kValue, tag: ps.tag, name: ps.name}
			dyns = append(dyns, []any{"k", arg[1]})
		case kind == "f" && s.kind == kChild:
			dyns = append(dyns, []any{"f", arg[1]})
		case kind == "c" && s.kind == kChild && root == nil:
			dyns = append(dyns, []any{"c", arg[1]})
		case kind == "h" && s.kind == kChild && root == nil:
			dyns = append(dyns, []any{"t", arg[1]})
		case kind == "h" && root == nil && isURLAttr(ps.tag, ps.name):
			dyns = append(dyns, []any{"u", ps.name, arg[1], mediaAttr(ps.tag, ps.name)})
		case kind == "h" && root == nil && ps.name != "style" && !s.event:
			dyns = append(dyns, []any{"a", ps.name, arg[1]})
		default:
			return nil, fmt.Errorf("template %s: %s can't take %s", t.site, s.where, kind)
		}
	}
	if root != nil && root.mount < 0 {
		return nil, fmt.Errorf("template %s: no mount on the component's root", t.site)
	}
	return map[string]any{"s": statics, "d": dyns}, nil
}

// mountValue is the HTML the server writes for a mount's value v, placed
// as k says: an attribute as its template's element writes it, else a
// child.
func (p *clientProgram) mountValue(ctx context.Context, k clientSlotCtx, v any) (string, error) {
	if !k.attr {
		return String(ctx, Child(v))
	}
	s, err := String(ctx, &Element{Tag: k.tag, Attrs: []Attr{{Name: k.name, Value: v}}})
	if err != nil {
		return "", err
	}
	s = strings.TrimPrefix(s, "<"+k.tag)
	if i := strings.IndexByte(s, '>'); i >= 0 {
		s = s[:i]
	}
	return s, nil
}

// clientFrame is a frame's place in the Go render: its nodes between the
// comments the browser finds it by.
func clientFrame(slot int, n any) Node {
	mark := RawHTML("<!--vk-c:" + strconv.Itoa(slot) + "-->")
	switch x := n.(type) {
	case []Node:
		return &clientRows{slot: slot, items: x}
	case Node:
		return Group{mark, x, RawHTML("<!--/vk-c-->")}
	}
	return Group{mark, RawHTML("<!--/vk-c-->")}
}

// A client component's view: the component the program is the markup of,
// made from a mount's inputs, so the server renders what the browser
// shows (the dev verifier, web's /_vuka/p/<hash>/render).
var (
	viewsMu sync.RWMutex
	views   = map[string]func(*bridge.ClientInputs) any{}
)

// ClientRender is the HTML the component of program hash renders with
// props and states, a mount's values; false when the program has no view
// (it reads a page's state, or none is registered).
func ClientRender(ctx context.Context, hash string, props json.RawMessage, states map[string]json.RawMessage) (string, bool, error) {
	viewsMu.RLock()
	fn := views[hash]
	viewsMu.RUnlock()
	if fn == nil {
		return "", false, nil
	}
	n, ok := fn(&bridge.ClientInputs{Props: props, States: states}).(Node)
	if !ok {
		return "", false, fmt.Errorf("ui: client program %s's view is no Node", hash)
	}
	s, err := String(ctx, n)
	return s, true, err
}

func init() {
	bridge.ClientFrame = func(slot int, n any) any { return clientFrame(slot, n) }
	bridge.ClientView = func(p any, fn func(*bridge.ClientInputs) any) {
		viewsMu.Lock()
		defer viewsMu.Unlock()
		views[p.(*clientProgram).hash] = fn
	}
}

// clientRows is a for frame's items in the Go render. In a live render
// tree it is a frame of the marks around a keyed list of the items, so a
// live parent's patch moves the rows with the list's steps ({"k": …}) and
// the browser applies them without a diff of its own (§11); elsewhere it
// renders as the marks and the items.
type clientRows struct {
	slot  int
	items []Node
}

func (n *clientRows) View() Node {
	return Group{RawHTML("<!--vk-c:" + strconv.Itoa(n.slot) + "-->"), Group(n.items), RawHTML("<!--/vk-c-->")}
}

func (n *clientRows) Render(ctx context.Context, w io.Writer) error {
	return renderHTML(ctx, w, n.View())
}

// rowsTree is n as a render tree's frame: its marks, the statics, around
// its items as a list, keyed by the key of each item's element.
func (b *treeBuilder) rowsTree(ctx context.Context, n *clientRows) (any, error) {
	l := &TreeList{Items: make([]*Tree, len(n.items)), Keys: make([]string, len(n.items))}
	for i, it := range n.items {
		f, ok := unview(it).(*lazyFrame)
		var fr *Frame
		if ok && f != nil {
			fr, _ = f.frame().(*Frame)
		} else {
			fr, _ = unview(it).(*Frame)
		}
		if fr == nil {
			return b.html(ctx, n.View())
		}
		t, err := b.frame(ctx, fr)
		if err != nil {
			return nil, err
		}
		l.Items[i] = t
		if k, ok := clientRowKey(fr); ok && l.Keys != nil {
			l.Keys[i] = k
		} else {
			l.Keys = nil
		}
	}
	if len(n.items) == 0 {
		l.Keys = nil
	}
	mark := "<!--vk-c:" + strconv.Itoa(n.slot) + "-->"
	return &Tree{Key: mix(0x636c69656e74 ^ uint64(n.slot)<<8), Statics: []string{mark, "<!--/vk-c-->"}, Dyn: []any{l}}, nil
}

// clientRowKey is the key of a for item's one element, past the text around it.
func clientRowKey(f *Frame) (string, bool) {
	for _, k := range f.Kids {
		if t, ok := k.(TextNode); ok && strings.TrimSpace(string(t)) == "" {
			continue
		}
		if el, ok := k.(*Element); ok {
			if v, ok := elementKey(el); ok && v != nil {
				return KeyText(v), true
			}
		}
		return "", false
	}
	return "", false
}
