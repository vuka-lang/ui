package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// Client components inside frames (vuka's docs/rfc/client-components.md
// §11, step 6). A client component placed in an arm or a keyed row of
// another's frame is an instance the browser may make itself, when the
// row or the arm is new: from the inner's own markup, its program's root
// template ("r", compiled here like a frame's), and a prototype the
// outer's mount carries (z), the inner rendered once with its props the
// server's alone — its zero props and the tag's constants, its states'
// references, the values its markup takes from the server.
//
// An instance's states are named by its place, never by a count of the
// renders: the outer's scope (its mount's i), the tag's slot and the keys
// of the rows around it, so the server and the browser name them alike and
// a row keeps its states however the list moves. The prototype's are
// named under a placeholder the browser replaces with the instance's place.

// protoPlace is the place a prototype's states are named under.
const protoPlace = "~vkp~"

// clientScope is the place of a client component instance whose frames
// make instances: what their states are named under.
type clientScope struct {
	once sync.Once
	k    string
	cell stateCell
}

func newClientScope() *clientScope { return &clientScope{cell: stateCell{site: "vkc"}} }

// key is the scope's place, given the first time it is asked for under
// ctx: the instance's own when it is itself made by a frame, else one the
// page's host names as it names a state.
func (s *clientScope) key(ctx context.Context) string {
	s.once.Do(func() {
		if in := clientInstanceOf(ctx); in != nil {
			s.k = in.prefix
			return
		}
		s.k = keyEsc(s.cell.keyIn(ctx))
	})
	return s.k
}

// clientInstance names the states rendered for one instance a frame
// makes: its place and each site's count.
type clientInstance struct {
	prefix string
	mu     sync.Mutex
	n      map[string]int
}

func (in *clientInstance) stateKey(site string) string {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.n == nil {
		in.n = map[string]int{}
	}
	in.n[site]++
	return in.prefix + ":" + site + ":" + strconv.Itoa(in.n[site])
}

type instanceKey struct{}

func clientInstanceOf(ctx context.Context) *clientInstance {
	if ctx == nil {
		return nil
	}
	in, _ := ctx.Value(instanceKey{}).(*clientInstance)
	return in
}

func withInstance(ctx context.Context, prefix string) context.Context {
	return context.WithValue(ctx, instanceKey{}, &clientInstance{prefix: prefix})
}

// clientIn is client component n placed in a frame of another (slot its
// "comp" slot of the outer's program), keys the keys of the rows around
// it, outermost first: rendered as clientChild renders it, its states
// named by its place.
func clientIn(scope *clientScope, slot int, n Node, keys []any) Node {
	out := clientChild(slot, n)
	if _, failed := out.(TryNode); failed {
		return out
	}
	return withContext(func(ctx context.Context) context.Context {
		return withInstance(ctx, instancePlace(scope.key(ctx), slot, keys))
	}, out)
}

// instancePlace is the place of the instance of slot with keys in scope,
// as the browser writes it too.
func instancePlace(scope string, slot int, keys []any) string {
	var b strings.Builder
	b.WriteString(scope + "/" + strconv.Itoa(slot))
	for _, k := range keys {
		b.WriteString("/" + keyEsc(fmt.Sprint(k)))
	}
	return b.String()
}

// keyEsc is s with every byte but ASCII letters, digits and -._~ written
// %XX: a place reads the same in JSON, in HTML and to the browser.
func keyEsc(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

// clientProto is the prototype of the client component a frame's slot
// makes, n the tag with its props the browser computes left out.
type clientProto struct {
	slot int
	n    Node
}

// doc is the prototype as the outer's mount writes it: the inner's mount
// ("m") and the values its markup takes from the server ("r"), its states
// named under protoPlace.
func (pr clientProto) doc(ctx context.Context) (out map[string]any, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("ui: %T, inside a client component's frame, rendered with its props the server's alone (the prototype the browser makes its instances from): %v", pr.n, r)
		}
	}()
	lf, _ := unview(clientChild(pr.slot, pr.n)).(*lazyFrame)
	if lf == nil {
		return nil, fmt.Errorf("ui: %T, inside a client component's frame, isn't a client component's markup", pr.n)
	}
	var m clientMount
	for _, d := range lf.dyns {
		if mm, ok := d.(clientMount); ok {
			m = mm
			break
		}
	}
	p := m.p
	switch {
	case p == nil:
		return nil, fmt.Errorf("ui: %T, inside a client component's frame, isn't a client component (@ui.Client)", pr.n)
	case p.root == nil:
		why := p.rootWhy
		if why == "" {
			why = "its program has no markup for the browser"
		}
		return nil, fmt.Errorf("ui: %T can't be inside a client component's frame: the browser makes its instances there, and %s", pr.n, why)
	}
	root, err := p.variant(p.root, lf.fp)
	if err != nil {
		return nil, err
	}
	if root == nil {
		return nil, fmt.Errorf("ui: %T, inside a client component's frame, rendered markup other than its program's", pr.n)
	}
	ctx = withInstance(ctx, protoPlace)
	md, err := m.doc(ctx)
	if err != nil {
		return nil, err
	}
	rk := make([]string, len(root.ks))
	for i, k := range root.ks {
		if rk[i], err = p.mountValue(ctx, k, lf.dyns[root.at[i]]); err != nil {
			return nil, err
		}
	}
	out = map[string]any{"m": md, "r": rk}
	if root != p.root || root.tpl == nil {
		out["t"] = root.tpl // the variant it renders, the program's r without its empty attribute sets
	}
	return out, nil
}

// clientRoot is a program's own markup compiled for the browser: where
// each value its template takes from the server goes, and which of the
// template's dynamics it is. A template whose attribute sets render empty
// renders a variant without them (elide): each variant a prototype renders
// is compiled once, and the prototype carries it.
type clientRoot struct {
	fp    uint64
	mount int
	ks    []clientSlotCtx
	at    []int

	src      string
	h        []any
	mu       sync.Mutex
	variants map[uint64]*clientRoot // by fingerprint, each with its compiled template in tpl
	tpl      map[string]any
	err      error // why the full template can't be compiled, when only its variants render
}

// variant is the root compiled for the template variant of fingerprint
// fp, nil when the template has none.
func (p *clientProgram) variant(r *clientRoot, fp uint64) (*clientRoot, error) {
	if fp == r.fp {
		return r, r.err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if v := r.variants[fp]; v != nil {
		return v, nil
	}
	t, err := htmlTemplate(r.src)
	if err != nil {
		return nil, err
	}
	var found *tmpl
	t.variants.Range(func(_, v any) bool {
		if vt := v.(*tmpl); vt.fp == fp {
			found = vt
		}
		return found == nil
	})
	if found == nil {
		return nil, nil
	}
	v := &clientRoot{}
	if v.tpl, err = p.compileTemplate(found, r.h, v); err != nil {
		return nil, err
	}
	if r.variants == nil {
		r.variants = map[uint64]*clientRoot{}
	}
	r.variants[fp] = v
	return v, nil
}

// compileRoot compiles the program's root template, {"tpl": i, "h": […]},
// for the browser; nil, with rootWhy set, when it can't be.
func (p *clientProgram) compileRoot(raw json.RawMessage, tmpls []string) json.RawMessage {
	var ref struct {
		Tpl int   `json:"tpl"`
		H   []any `json:"h"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&ref); err != nil || ref.Tpl < 0 || ref.Tpl >= len(tmpls) {
		panic(fmt.Sprintf("ui: a client program's root template %s: the program has %d", raw, len(tmpls)))
	}
	root := &clientRoot{src: tmpls[ref.Tpl], h: ref.H}
	t, err := htmlTemplate(root.src)
	if err == nil {
		root.tpl, err = p.compileTemplate(t, ref.H, root)
	}
	if err != nil && (t == nil || len(t.elide) == 0) {
		p.rootWhy = err.Error()
		return nil
	}
	p.root = root
	if err != nil {
		// only its variants render: each prototype carries the one it renders
		root.err, root.fp = err, t.fp
		return nil
	}
	b, err := json.Marshal(root.tpl)
	if err != nil {
		panic("ui: a client program: " + err.Error())
	}
	return b
}
