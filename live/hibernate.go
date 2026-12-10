package live

import (
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/vuka-lang/ui/v2"
)

// Hibernator is a component that writes its own state when its page is put
// to sleep (Session.Hibernate): a host component, whose state is JSON, does.
// WakeState gets a copy made as a mount makes one, from the tag's props, and
// restores the state HibernateState wrote; the component's mount is not run
// again, and its Unmount isn't either when the page goes to sleep: end, when
// not nil, is what the component does at its end instead, called if the page
// ends asleep (Hibernation.Release), and holding nothing of the component
// itself. HibernateState reports false when the component holds something it
// can't write, which keeps the page awake.
type Hibernator interface {
	HibernateState() (state []byte, end func(), ok bool)
	WakeState(state []byte) error
}

// ErrAwake is why a page was not put to sleep: what it holds can't be written
// down and read back exactly.
type ErrAwake struct{ Why string }

func (e *ErrAwake) Error() string { return "live: the page stays awake: " + e.Why }

func awake(format string, a ...any) error { return &ErrAwake{fmt.Sprintf(format, a...)} }

// Hibernation is a page's session put to sleep: its components' state, the
// ids the browser holds of the markup it was sent, and the trees the browser
// shows, which stay in the table of stored trees under one hold each. Wake
// makes the session again; Release lets the trees go when the page ends
// asleep. A page's hibernation is a few hundred bytes plus about two for each
// component, where its session held tens of kilobytes.
type Hibernation struct {
	ctx     context.Context
	render  func(ctx context.Context) ui.Node
	idp     string
	blob    []byte
	packed  bool
	types   []reflect.Type
	shadows []*ui.Tree
	topics  []string
	ends    []func()
	nodes   *treeStore
	gone    atomic.Bool
}

// Size is the bytes the hibernation holds, apart from the trees (which the
// table holds once for every page that shows them).
func (h *Hibernation) Size() int {
	return len(h.blob) + 8*len(h.shadows) + 16*len(h.types)
}

// Topics is what the sleeping page's components subscribe to.
func (h *Hibernation) Topics() []string { return h.topics }

// Release ends a page that is asleep: it lets go of the trees the sleeping
// page held, and does what its components do when a page ends. A page that
// wakes needs not call it.
func (h *Hibernation) Release() {
	if h == nil || !h.gone.CompareAndSwap(false, true) {
		return
	}
	for _, t := range h.shadows {
		h.nodes.release(t)
	}
	h.shadows = nil
	for _, end := range h.ends {
		end()
	}
	h.ends = nil
}

const hibVersion = 1

// compressAbove is the size of a hibernated record above which it is
// compressed: a page's states repeat names and markers, and small ones don't
// gain.
const compressAbove = 192

// hibRec is a component's record read back.
type hibRec struct {
	i       int
	parent  int
	place   string
	id      string
	typ     reflect.Type
	topics  []string
	pageKey int
	pushSeq int
	renders int
	lazy    []string
	state   []byte
	shadow  *ui.Tree
	used    bool
}

// Hibernate puts the page to sleep: it writes down what the session holds
// that its next render can't make again, and gives the session up with the
// holds of the trees the browser shows handed to the Hibernation. The session
// is closed (its components are not unmounted, nothing of them is ended); it
// is not to be used again. When the page can't be written down exactly (a
// component holds a pointer, an event is under way, a load is running) the
// error says why, the session is as it was, and the page stays awake.
func (s *Session) Hibernate() (*Hibernation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.sleepy(); err != nil {
		return nil, err
	}
	s.untrim()
	h := &Hibernation{ctx: s.ctx, render: s.render, idp: s.idp, nodes: s.nodes}
	w := &stateWriter{ctx: s.ctx}
	w.b = append(w.b, hibVersion)
	w.uvarint(uint64(s.next))
	w.uvarint(uint64(s.pass))
	w.str(s.callNonce)
	w.uvarint(uint64(s.callSeq))
	w.b = append(w.b, boolByte(s.compact))
	if s.url != nil {
		w.str(s.url.String())
	} else {
		w.str("")
	}
	w.b = append(w.b, boolByte(s.url != nil))
	writeIDs(w, s.c.ids)
	writeIDs(w, s.c.strs)

	var recs []*instance
	var parents, orig []int
	var places []string
	var walk func(in *instance, parent int, place string) error
	walk = func(in *instance, parent int, place string) error {
		if err := in.sleepy(); err != nil {
			return err
		}
		i := len(recs)
		recs = append(recs, in)
		parents = append(parents, parent)
		places = append(places, place)
		orig = append(orig, i)
		keys := make([]string, 0, len(in.children))
		for k := range in.children {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if c := in.children[k]; s.byID[c.id] == c {
				if err := walk(c, i, k); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(s.root, -1, ""); err != nil {
		return nil, err
	}
	if len(recs) != len(s.byID) {
		return nil, awake("%d of its %d components aren't in the tree", len(s.byID)-len(recs), len(s.byID))
	}
	w.uvarint(uint64(len(recs)))
	typeIdx := map[reflect.Type]int{}
	for i, in := range recs {
		w.varint(int64(parents[i]))
		w.str(places[i])
		w.str(strings.TrimPrefix(in.id, s.idp+"c"))
		ti := -1
		var state []byte
		if in.comp != nil {
			var ok bool
			if ti, ok = typeIdx[in.typ]; !ok {
				ti = len(h.types)
				typeIdx[in.typ] = ti
				h.types = append(h.types, in.typ)
			}
			var err error
			var end func()
			if state, end, err = writeComp(w, in); err != nil {
				return nil, err
			}
			if end != nil {
				h.ends = append(h.ends, end)
			}
		}
		w.varint(int64(ti))
		topics := in.subscribed()
		w.uvarint(uint64(len(topics)))
		for _, t := range topics {
			w.str(t)
		}
		w.uvarint(uint64(in.pageKeys))
		w.uvarint(uint64(in.pushSeq))
		w.uvarint(uint64(in.renders))
		lazy := make([]string, 0, len(in.lazy))
		for k, shown := range in.lazy {
			if shown {
				lazy = append(lazy, k)
			}
		}
		slices.Sort(lazy)
		w.uvarint(uint64(len(lazy)))
		for _, k := range lazy {
			w.str(k)
		}
		w.uvarint(uint64(len(state)))
		w.b = append(w.b, state...)
		for _, t := range topics {
			if !slices.Contains(h.topics, t) {
				h.topics = append(h.topics, t)
			}
		}
	}
	h.blob, h.packed = pack(w.b)
	slices.Sort(h.topics)
	// the browser's trees stay, one hold each; the session's own go
	for _, in := range recs {
		h.shadows = append(h.shadows, in.shadow)
		if in.tree != nil && s.nodes != nil {
			s.nodes.release(in.tree)
		}
		in.shadow, in.tree, in.guards = nil, nil, nil
	}
	s.closed = true
	s.byID, s.root, s.ord = map[string]*instance{}, nil, nil
	return h, nil
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

func writeIDs(w *stateWriter, m map[uint64]int) {
	w.uvarint(uint64(len(m)))
	keys := make([]uint64, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		w.uvarint(k)
		w.uvarint(uint64(m[k]))
	}
}

// writeComp is the state of the instance's component: its own when it
// writes it (Hibernator), else its fields.
func writeComp(w *stateWriter, in *instance) ([]byte, func(), error) {
	if hb, ok := in.comp.(Hibernator); ok {
		b, end, ok := hb.HibernateState()
		if !ok {
			return nil, nil, awake("%s can't write its state", tagName(in.comp))
		}
		return b, end, nil
	}
	own := &stateWriter{ctx: w.ctx, ranges: w.ranges}
	if err := own.save(reflect.ValueOf(in.comp), in.routed); err != nil {
		return nil, nil, awake("%s: %v", tagName(in.comp), err)
	}
	w.ranges = own.ranges
	var end func()
	if u, ok := in.comp.(interface{ Unmount() }); ok {
		// Unmount runs when the page ends asleep, on a copy holding the state
		// the component had (everything it can reach is data or a service)
		c, _ := ui.CopyLive(in.comp).(interface{ Unmount() })
		if c == nil {
			c = u
		}
		end = c.Unmount
	}
	return own.b, end, nil
}

// sleepy is why the session can't be put to sleep now, nil when it can.
func (s *Session) sleepy() error {
	switch {
	case s.closed:
		return awake("it is closed")
	case !s.trees || s.frag != nil:
		return awake("it isn't a page on protocol v2")
	case s.undiffed:
		return awake("its last render isn't sent yet")
	case s.behind, s.inPass.Load():
		return awake("a render is under way")
	case len(s.calls) > 0:
		return awake("a Call is open")
	case len(s.loading) > 0 || len(s.held) > 0 || len(s.stops) > 0:
		return awake("a deferred load is running")
	case len(s.reloads) > 0 || len(s.afterRender) > 0 || len(s.js) > 0:
		return awake("a reply's commands are waiting")
	case s.updates != nil || s.from != nil || s.prior != nil:
		return awake("a navigation is under way")
	case len(s.attached) > 0:
		return awake("it shows a shared fragment")
	case s.c.global:
		return awake("it is a fragment's connection")
	}
	return nil
}

// sleepy is why the instance can't be put to sleep.
func (in *instance) sleepy() error {
	switch {
	case in.shadow == nil:
		return awake("%s has sent the browser nothing yet", in.id)
	case len(in.js) > 0, in.unsent:
		return awake("%s has commands or markup waiting", in.id)
	case len(in.pushes) > 0:
		return awake("%s keeps handlers of the commands it pushed", in.id)
	case in.call != nil || len(in.acts) > 0:
		return awake("%s opened a Call", in.id)
	case in.temps || len(in.shared) > 0:
		return awake("%s has a Temporary region or a shared fragment", in.id)
	case in.tables != nil && in.tables.Some():
		return awake("%s keeps a DataTable's parameters in the address", in.id)
	}
	if in.comp == nil {
		return nil
	}
	if _, ok := in.comp.(Hibernator); !ok {
		if ui.HasURLFields(in.comp) || ui.HasStreams(in.comp) || ui.IsIsland(in.typ) {
			return awake("%s keeps fields in the address, streams or an island", tagName(in.comp))
		}
	}
	if ui.IsShared(in.comp) {
		return awake("%s is a shared component", tagName(in.comp))
	}
	return nil
}

// The compressor and the decompressor each hold hundreds of kilobytes of
// tables: a page asleep borrows them, as the live sockets do theirs.
var (
	deflaters = sync.Pool{New: func() any { w, _ := flate.NewWriter(io.Discard, flate.BestSpeed); return w }}
	inflaters = sync.Pool{New: func() any { return flate.NewReader(bytes.NewReader(nil)) }}
)

// pack compresses b when that is worth it.
func pack(b []byte) ([]byte, bool) {
	if len(b) <= compressAbove {
		return slices.Clone(b), false
	}
	var out bytes.Buffer
	out.Grow(len(b) / 2)
	fw := deflaters.Get().(*flate.Writer)
	fw.Reset(&out)
	fw.Write(b)
	fw.Close()
	deflaters.Put(fw)
	if out.Len() >= len(b) {
		return slices.Clone(b), false
	}
	return slices.Clone(out.Bytes()), true
}

func (h *Hibernation) unpack() ([]byte, error) {
	if !h.packed {
		return h.blob, nil
	}
	fr := inflaters.Get().(io.ReadCloser)
	defer inflaters.Put(fr)
	if err := fr.(flate.Resetter).Reset(bytes.NewReader(h.blob), nil); err != nil {
		return nil, err
	}
	return io.ReadAll(fr)
}

// woken is what a session being woken still has to place: its components'
// records by their places.
type woken struct {
	byAt map[string]*hibRec
	recs []*hibRec
}

// Wake makes the session the hibernation was written from: the same
// components with the same state and ids, the browser's trees as its shadows,
// the statics it holds as the connection's. The page renders once before it
// returns, so that its handlers exist for the event that woke it; the
// render's difference from what the browser shows, normally none, goes out
// with that event's reply. The hibernation is spent. ctx and render replace
// the ones the session had when a page's context must (nil keeps them).
func Wake(h *Hibernation, ctx context.Context, render func(ctx context.Context) ui.Node) (*Session, error) {
	if h == nil || h.gone.Load() {
		return nil, errors.New("live: the hibernation is spent")
	}
	b, err := h.unpack()
	if err != nil {
		h.Release()
		return nil, err
	}
	if ctx == nil {
		ctx = h.ctx
	}
	if render == nil {
		render = h.render
	}
	s := newSession(ctx, render, h.idp)
	s.trees = true
	r := &stateReader{b: b}
	if r.byte() != hibVersion {
		h.Release()
		return nil, errors.New("live: a hibernation of another version")
	}
	s.next = int(r.uvarint())
	s.pass = int(r.uvarint())
	s.callNonce = r.str()
	s.callSeq = int(r.uvarint())
	s.compact = r.byte() == 1
	if u := r.str(); r.byte() == 1 {
		s.url = parseURL(u)
	}
	s.c.reset()
	readIDs(r, s.c.ids)
	readIDs(r, s.c.strs)
	n := int(r.uvarint())
	if r.err != nil || n > len(h.shadows) {
		h.Release()
		return nil, cmpErr(r.err, errShort)
	}
	wk := &woken{byAt: make(map[string]*hibRec, n), recs: make([]*hibRec, n)}
	ats := make([]string, n)
	for i := 0; i < n; i++ {
		rec := &hibRec{i: i, parent: int(r.varint()), place: r.str(), shadow: h.shadows[i]}
		rec.id = s.idp + "c" + r.str()
		if ti := int(r.varint()); ti >= 0 && ti < len(h.types) {
			rec.typ = h.types[ti]
		}
		for j, k := 0, int(r.uvarint()); j < k && r.err == nil; j++ {
			rec.topics = append(rec.topics, r.str())
		}
		rec.pageKey = int(r.uvarint())
		rec.pushSeq = int(r.uvarint())
		rec.renders = int(r.uvarint())
		for j, k := 0, int(r.uvarint()); j < k && r.err == nil; j++ {
			rec.lazy = append(rec.lazy, r.str())
		}
		rec.state = r.bytes(int(r.uvarint()))
		if r.err != nil {
			h.Release()
			return nil, r.err
		}
		wk.recs[i] = rec
		if i > 0 {
			ats[i] = ats[rec.parent] + "/" + rec.place
			wk.byAt[ats[i]] = rec
		}
	}
	h.gone.Store(true) // the holds are the session's now
	ends := h.ends
	h.shadows, h.ends = nil, nil
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waking = wk
	if err := s.applyRoot(wk.recs[0]); err != nil {
		s.abandon(wk, ends)
		return nil, err
	}
	err = s.renderAll()
	s.waking = nil
	if err != nil {
		s.abandon(wk, ends)
		return nil, err
	}
	for _, rec := range wk.recs[1:] {
		if !rec.used {
			s.nodes.release(rec.shadow) // a component the page no longer renders
		}
	}
	same := s.nodes != nil // without the table a tree is never the stored one: nothing says it is the browser's
	for _, in := range s.order() {
		if s.nodes != nil && in.tree != in.shadow {
			if s.verify {
				s.close()
				return nil, fmt.Errorf("live: %s rendered differently after hibernation than the browser shows (a render that isn't a function of its state)", in.id)
			}
			same = false
		}
	}
	if same && s.nodes != nil {
		// what the browser shows is what rendered: nothing to send for it
		s.undiffed = false
		s.settle()
	}
	return s, nil
}

func cmpErr(err, or error) error {
	if err != nil {
		return err
	}
	return or
}

func readIDs(r *stateReader, m map[uint64]int) {
	for i, n := 0, int(r.uvarint()); i < n && r.err == nil; i++ {
		k := r.uvarint()
		m[k] = int(r.uvarint())
	}
}

// abandon lets go of the shadows a failed wake took, and tells the components
// that had not been made again that the page is over, as the end of a page
// asleep does (the ones that had are unmounted with the session).
func (s *Session) abandon(wk *woken, ends []func()) {
	s.close() // the instances attached let go of their own
	for _, rec := range wk.recs {
		if !rec.used {
			s.nodes.release(rec.shadow)
		}
	}
	for _, end := range ends {
		end()
	}
}

// applyRoot gives the page's own instance its record's.
func (s *Session) applyRoot(rec *hibRec) error {
	rec.used = true
	in := s.root
	in.shadow = rec.shadow
	in.topics, in.pageKeys, in.pushSeq, in.renders = rec.topics, rec.pageKey, rec.pushSeq, rec.renders
	for _, k := range rec.lazy {
		if in.lazy == nil {
			in.lazy = map[string]bool{}
		}
		in.lazy[k] = true
	}
	return nil
}

// restore is the instance a tag at its place gets when the page was put to
// sleep with one there: made as a mount makes it, from the tag's props, but
// with the state it had, and no mount.
func (s *Session) restore(rec *hibRec, n *ui.ComponentNode, at string) (*instance, error) {
	in := &instance{s: s, id: rec.id, typ: rec.typ, comp: ui.CopyLive(n.Props), fresh: true, at: at}
	_, in.scoper = in.comp.(KeyScoper)
	ui.FillAutoIDs(in.comp, in.id)
	ui.AttachLive(in.comp, in)
	in.trackMethods(n.Props)
	s.fillURL(in, n)
	if hb, ok := in.comp.(Hibernator); ok {
		if err := hb.WakeState(rec.state); err != nil {
			return nil, err
		}
	} else if err := (&stateReader{ctx: s.ctx, b: rec.state}).load(reflect.ValueOf(in.comp), n.Routed); err != nil {
		return nil, err
	}
	rec.used = true
	in.shadow = rec.shadow
	in.topics, in.pageKeys, in.pushSeq, in.renders = rec.topics, rec.pageKey, rec.pushSeq, rec.renders
	for _, k := range rec.lazy {
		if in.lazy == nil {
			in.lazy = map[string]bool{}
		}
		in.lazy[k] = true
	}
	return in, nil
}

// woke is the record of the component that was at the place at, when the
// session is being woken and the type is the one it had.
func (s *Session) woke(at string, typ reflect.Type) *hibRec {
	if s.waking == nil {
		return nil
	}
	if rec := s.waking.byAt[at]; rec != nil && !rec.used && rec.typ == typ {
		return rec
	}
	return nil
}

func parseURL(u string) *url.URL {
	p, err := url.Parse(u)
	if err != nil {
		return nil
	}
	return p
}
