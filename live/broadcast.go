package live

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"sync"

	"github.com/vuka-lang/ui/v2"
)

// Shared broadcast renders (vuka-lang/ui#137). A broadcast delivered to K
// sessions of the same page renders it K times, each render the same work;
// only the diff against what each browser holds, and its JSON, is each
// connection's own. A page that promises its render is the same for every
// session with the same key (BroadcastKeyer) can render a batch once: the
// first session of a key to take the batch renders it as InfoBatch does, and
// every other session of the key takes the trees that render changed, diffs
// them against its own shadows and sends the change to its browser.
//
// Every session still runs the batch's Update methods on its own components,
// so its state is the batch's. What it skips is the render: its instances keep
// their last render's handlers, props and kids, and are marked to render
// again (instance.set) at the session's next render, which the session runs
// before it resolves an event's handler (catchUp). That render's trees are
// what the client should hold already; one that isn't goes in the next reply
// (instance.unsent), so a broken promise costs a stale page until the
// visitor's next event, never a wrong handler.
//
// A session takes another's trees only when sharing is sound by what it can
// see, and renders on its own otherwise:
//
//   - the same key, the same instances in the same render order (ids and
//     types: a session that mounted something the other didn't numbers its
//     instances apart, and is another group), and the same scope: the page
//     URL, and the props (exported fields but funcs) of the keyer and of
//     every instance outside its subtree, which no key speaks for. The key
//     the session groups by is everything that scopes its components — the
//     URL for a page, the props for an embed — plus the declared Key, so a
//     prop an Update reads but no tree shows can't put two sessions in one
//     group;
//   - the render mounted and unmounted nothing, changed nothing the page's
//     own render function draws (a layout around the page, which no key
//     speaks for), and rendered nothing per-session: forms (their
//     idempotency keys), Calls (their tokens), lazy regions, streams,
//     Temporary regions or shared fragments;
//   - each instance whose tree the render changed held, in this session, the
//     tree it held in the rendering one: the same markup before, the same
//     change, the same markup after;
//   - the batch's Update methods returned no error and edited no URL, in
//     either session.
//
// With Verify on, a session of the group renders on its own and fails the
// batch when its trees aren't the ones the group's render made: what a
// broken promise does in tests.
//
// State a component holds that no exported field shows — a host
// component's JSON object (KeyScoper) — is in the key too, hashed by value
// as props are: two sessions in one group hold the same state in every
// instance, shown or not.
//
// Shared calls (GroupCall). A session's Update methods run on its own
// components, but a TopicReceiver whose work is a function of its scope and
// the message — a host component's info call, a round trip to another
// process — can make it once per group: before an instance of the batch
// calls, its session's key is taken as above (once per batch, at the first
// GroupCall: what the batch's Update methods ran before it changed is in
// it), and the call is claimed in the group by that key, the instance's id,
// the delivery's place in the batch and the hash of the instance's scope as
// it stands. The first session to claim it runs it; the others wait for it
// and take its result, or its error, as their own call's — a failing call
// fails every taker's delivery, each keeping its previous state, as its own
// failing call would have. The scope in the claim makes each call sound by
// itself: sessions whose instances diverged within a batch (another
// subscription, an earlier delivery taken differently) claim different
// calls. A session whose page has no key, or a component whose sessions
// never share one (a host component without a manifest key), makes its own
// calls. The call runs with the ctx of the session making it; when that
// ended before the call returned (its connection went), the others claim it
// again, the next of them making it. What it returns is shared, so each
// taker copies what it keeps (a host component canonicalises the state it
// accepts). Verify doesn't call again: the calls a host is asked are the
// point, and the key holds the state that decides them.

// BroadcastKeyer is a page component taking part in shared broadcast renders
// (Session.InfoBatchShared): sessions whose pages return the same key render
// alike, given the same broadcasts. The key speaks for everything the
// session's components render: state they hold that the page doesn't show
// the same for every session (the visitor's permissions, a selection, a
// filter) belongs in it. The first instance in render order implementing it
// gives the session's key.
type BroadcastKeyer interface {
	BroadcastKey() string
}

// BroadcastGroup is where the sessions taking one batch of broadcasts meet
// (Session.InfoBatchShared): the trees the first session of each key
// rendered, for the others. A transport makes one per batch it delivers to
// several sessions, hands it to each delivery, and closes it once every
// delivery returned. Its methods are safe to call from several goroutines.
type BroadcastGroup struct {
	mu     sync.Mutex
	closed bool
	m      map[string]*shareEntry
	calls  map[string]*callEntry // GroupCall's, by claim; made at the first
}

// NewBroadcastGroup is an empty group, for one batch.
func NewBroadcastGroup() *BroadcastGroup {
	return &BroadcastGroup{m: map[string]*shareEntry{}}
}

// Close lets go of the trees and results the group holds. A delivery
// handed the group after it closed renders and calls on its own.
func (g *BroadcastGroup) Close() {
	g.mu.Lock()
	es := g.m
	g.m, g.calls, g.closed = nil, nil, true
	g.mu.Unlock()
	for _, e := range es {
		<-e.ready
		e.release()
	}
}

// shareEntry is a key's render: the instances of the session that rendered
// it, in render order, and the trees they had before and after.
type shareEntry struct {
	ready chan struct{} // closed once the render is done
	ok    bool          // the render may be shared
	store *treeStore
	items []shareItem
}

type shareItem struct {
	id        string
	typ       reflect.Type
	pre, post *ui.Tree // held by the entry
	rendered  bool     // the render ran its Render
}

func (e *shareEntry) release() {
	for _, it := range e.items {
		e.store.release(it.pre)
		e.store.release(it.post)
	}
	e.items = nil
}

// claim is the entry of key, and whether the caller is to render it: the
// first to claim a key renders it, the others wait for it (ready). nil when
// the group is closed.
func (g *BroadcastGroup) claim(key string) (e *shareEntry, mine bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, false
	}
	if e = g.m[key]; e != nil {
		return e, false
	}
	e = &shareEntry{ready: make(chan struct{})}
	g.m[key] = e
	return e, true
}

// BroadcastKeyError is a session of a shared broadcast render whose own
// render, with Verify on, isn't the one its group's render made: its page's
// BroadcastKey promised the same render for a session that renders another.
type BroadcastKeyError struct {
	Type string // the component whose tree differs
	ID   string // its instance
	Key  string // the session's key
}

func (e *BroadcastKeyError) Error() string {
	return fmt.Sprintf("live: %s (%s) renders differently in two sessions of the broadcast key %q: does the page show state its BroadcastKey leaves out? (VUKA_LIVE_VERIFY)", e.Type, e.ID, e.Key)
}

// InfoBatchShared is InfoBatch for one of the sessions a batch of broadcasts
// is delivered to, all of them given the same ds and the same g: a session
// whose page is a BroadcastKeyer renders the batch once per key and
// structure in the group, as the comment atop broadcast.go describes, and
// any other renders on its own, as InfoBatch does. The patch is the
// session's own, the change to what its client holds. A nil g is InfoBatch.
//
// A session whose key another session is rendering waits for that render:
// the transport must not hold, while it calls InfoBatchShared, anything the
// rendering session needs before its own call returns.
func (s *Session) InfoBatchShared(ds []Delivery, g *BroadcastGroup) (Patch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.infoBatch(ds, g)
}

// broadcastKey is the session's key in a group after a batch's Update
// methods ran, and whether it may share at all: everything that scopes the
// components it renders — the URL for the page, the props for an embed —
// plus the declared Key, with the instances it renders in order. The props
// are those no key speaks for: the keyer's own (a parent outside it set
// them) and every instance's outside the keyer's subtree. A session whose
// props are too large or too deep to hash (keyBudget, keyDepth) doesn't
// share.
func (s *Session) broadcastKey() (group, key string, ok bool) {
	if !s.trees || s.whole || s.nodes == nil || s.undiffed || s.closed || s.frag != nil || len(s.calls) > 0 || len(s.reloads) > 0 {
		return "", "", false
	}
	ord := s.order()
	for _, in := range ord {
		if in.private || in.temps || len(in.shared) > 0 {
			return "", "", false
		}
	}
	return s.groupKey(ord)
}

// groupKey is broadcastKey's key for the instances ord, whatever the
// session renders: what GroupCall claims a call by, which no render
// follows.
func (s *Session) groupKey(ord []*instance) (group, key string, ok bool) {
	var typ reflect.Type
	keyer := -1
	for i, in := range ord {
		if k, ok := in.comp.(BroadcastKeyer); ok && typ == nil {
			key, typ, keyer = k.BroadcastKey(), in.typ, i
		}
	}
	if typ == nil {
		return "", "", false
	}
	// The keyer's descendants (its subtree, contiguous in render order) got
	// their props from renders its key speaks for, and on a session that
	// took a shared render they are its last own render's until it renders
	// again (instance.set): their props are left out.
	under := keyer + subtreeLen(ord[keyer])
	h, budget := newKeyHash(), keyBudget
	for i, in := range ord {
		h.str(in.id)
		// The scope is the instance's own state, never a parent's render:
		// every instance's is written, the keyer's subtree's too.
		if in.scoper && !h.scope(in.comp.(KeyScoper), &budget) {
			return "", "", false
		}
		if i > keyer && i < under {
			continue
		}
		if !h.props(in.comp, &budget) {
			return "", "", false
		}
	}
	u := ""
	if pu := s.pageURL(); pu != nil {
		u = pu.String()
	}
	return fmt.Sprintf("%s\x00%q\x00%x\x00%d\x00%s", typeName(typ), key, uint64(h), len(ord), u), key, true
}

// subtreeLen is how many instances in's subtree holds, in included.
func subtreeLen(in *instance) int {
	n := 1
	for _, c := range in.kids {
		n += subtreeLen(c)
	}
	return n
}

// keyBudget is how many values broadcastKey hashes across a session's
// props before it gives up sharing, and keyDepth how deep it follows
// pointers, interfaces and containers into one prop: a bound on the cost of
// the key, and on a cyclic value.
const (
	keyBudget = 1 << 16
	keyDepth  = 32
)

// keyHash is FNV-1a over what broadcastKey writes, written without the
// hash.Hash interface so the bytes it hashes stay on the stack. Strings and
// containers are written with their lengths, so two sequences of values
// hash apart unless they are the same values.
type keyHash uint64

func newKeyHash() keyHash { return 14695981039346656037 }

func (h *keyHash) byte(b byte) { *h = (*h ^ keyHash(b)) * 1099511628211 }

func (h *keyHash) u64(x uint64) {
	for i := 0; i < 64; i += 8 {
		h.byte(byte(x >> i))
	}
}

// uvarint writes x in as few bytes as it takes: a length, mostly one.
func (h *keyHash) uvarint(x uint64) {
	for x >= 0x80 {
		h.byte(byte(x) | 0x80)
		x >>= 7
	}
	h.byte(byte(x))
}

func (h *keyHash) str(s string) {
	h.uvarint(uint64(len(s)))
	x := *h // in a register across the loop
	for i := 0; i < len(s); i++ {
		x = (x ^ keyHash(s[i])) * 1099511628211
	}
	*h = x
}

func (h *keyHash) bool(b bool) {
	if b {
		h.byte(1)
	} else {
		h.byte(0)
	}
}

// props writes the props of an instance's component: the fields its
// placement plan copies and compares (planOf), but its funcs, which are
// handlers a shared render never hands over (instance.set). false when
// budget ran out.
func (h *keyHash) props(c ui.Stateful, budget *int) bool {
	if c == nil {
		h.byte(0)
		return true
	}
	h.byte(1)
	v := reflect.ValueOf(c)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		return true
	}
	ps := planOf(v.Type()).props
	v = v.Elem()
	for _, pf := range ps {
		if pf.kind == propFunc {
			continue
		}
		h.uvarint(uint64(pf.i))
		if !h.value(v.Field(pf.i), 0, budget) {
			return false
		}
	}
	return true
}

// scope writes the state a KeyScoper holds outside its props, by value,
// after a mark no prop's id writes: an instance's scope can't hash as
// another's props. false when budget ran out.
func (h *keyHash) scope(ks KeyScoper, budget *int) bool {
	h.byte(0xff)
	return h.value(reflect.ValueOf(ks.KeyScope()), 0, budget)
}

// value writes v by value, as sameValue compares it, and further: what a
// pointer, a slice, a map or an interface holds is written too, since two
// sessions' props never share their memory and their contents are what
// their Update methods read. A func is written as whether it is nil (a
// handler, as in props); a channel or an unsafe pointer as its address.
// false when budget ran out or v is deeper than keyDepth.
func (h *keyHash) value(v reflect.Value, depth int, budget *int) bool {
	if *budget--; *budget < 0 || depth > keyDepth {
		return false
	}
	h.byte(byte(v.Kind()))
	switch v.Kind() {
	case reflect.Bool:
		h.bool(v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		h.u64(uint64(v.Int()))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		h.u64(v.Uint())
	case reflect.Float32, reflect.Float64:
		h.float(v.Float())
	case reflect.Complex64, reflect.Complex128:
		c := v.Complex()
		h.float(real(c))
		h.float(imag(c))
	case reflect.String:
		h.str(v.String())
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			if ui.IsLiveType(t.Field(i).Type) {
				continue // a nested component's handle on its session
			}
			if !h.value(v.Field(i), depth+1, budget) {
				return false
			}
		}
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			if !h.value(v.Index(i), depth+1, budget) {
				return false
			}
		}
	case reflect.Slice:
		h.bool(v.IsNil())
		h.uvarint(uint64(v.Len()))
		if v.Type().Elem().Kind() == reflect.Uint8 {
			for _, b := range v.Bytes() {
				h.byte(b)
			}
			break
		}
		for i := 0; i < v.Len(); i++ {
			if !h.value(v.Index(i), depth+1, budget) {
				return false
			}
		}
	case reflect.Pointer:
		h.bool(v.IsNil())
		if !v.IsNil() {
			return h.value(v.Elem(), depth+1, budget)
		}
	case reflect.Interface:
		h.bool(v.IsNil())
		if !v.IsNil() {
			e := v.Elem()
			h.u64(uint64(reflect.ValueOf(e.Type()).Pointer())) // the dynamic type
			return h.value(e, depth+1, budget)
		}
	case reflect.Map:
		h.bool(v.IsNil())
		h.uvarint(uint64(v.Len()))
		var sum uint64 // the entries in any order: the sum of their own hashes
		for it := v.MapRange(); it.Next(); {
			e := newKeyHash()
			if !e.value(it.Key(), depth+1, budget) || !e.value(it.Value(), depth+1, budget) {
				return false
			}
			sum += uint64(e)
		}
		h.u64(sum)
	case reflect.Func:
		h.bool(v.IsNil())
	case reflect.Chan, reflect.UnsafePointer:
		h.u64(uint64(v.Pointer()))
	}
	return true
}

// float writes f by its bits, with -0 as 0, so equal floats hash alike.
func (h *keyHash) float(f float64) {
	if f == 0 {
		f = 0
	}
	h.u64(math.Float64bits(f))
}

// renderShared renders the batch for the group's other sessions of key, as
// patch does, and keeps what it changed in e.
func (s *Session) renderShared(e *shareEntry) (p Patch, err error) {
	e.store = s.nodes
	defer func() {
		if !e.ok {
			e.release()
		}
		close(e.ready)
	}()
	ord := slices.Clone(s.order()) // the render walks the order again into the same slice
	e.items = make([]shareItem, len(ord))
	renders := make([]int, len(ord))
	for i, in := range ord {
		retainTree(in.tree)
		e.items[i] = shareItem{id: in.id, typ: in.typ, pre: in.tree}
		renders[i] = in.renders
	}
	p, err = s.patch()
	if err != nil {
		return p, err
	}
	now := s.order()
	if len(now) != len(ord) {
		return p, nil
	}
	for i, in := range now {
		it := &e.items[i]
		if in != ord[i] || in.tree == nil {
			return p, nil // mounted or unmounted something
		}
		it.rendered = in.renders != renders[i]
		if !it.rendered {
			continue
		}
		if in.private || in.temps || len(in.shared) > 0 || in.comp != nil && ui.HasStreams(in.comp) {
			return p, nil
		}
		if in == s.root && in.tree != it.pre {
			return p, nil // the page's own render function: no key speaks for it
		}
		retainTree(in.tree)
		it.post = in.tree
	}
	e.ok = true
	return p, nil
}

// mayTake reports whether the session may take the trees e's render
// changed (the comment atop broadcast.go): its instances are the render's,
// and each it changed showed here what it showed there.
func (s *Session) mayTake(e *shareEntry) bool {
	if e.store != s.nodes {
		return false
	}
	ord := s.order()
	if len(ord) != len(e.items) {
		return false
	}
	for i, it := range e.items {
		in := ord[i]
		if in.id != it.id || in.typ != it.typ {
			return false
		}
		if it.rendered && it.post != it.pre && in.tree != it.pre {
			return false // this session showed something else there
		}
	}
	return true
}

// takeShared makes the trees e's render changed the session's, to be
// diffed against its shadows; mayTake said it may.
func (s *Session) takeShared(e *shareEntry) {
	ord := s.order()
	s.untrim()
	for i, it := range e.items {
		if !it.rendered {
			continue
		}
		in := ord[i]
		if it.post != it.pre {
			in.setTree(it.post)
			in.rendered = true
		}
		if in != s.root {
			in.set = true // its handlers, props and kids are its last render's
		}
	}
	s.behind = true
}

// checkShared compares the session's render, made on its own, with the
// group's, which mayTake said it would have taken (Verify).
func (s *Session) checkShared(e *shareEntry, key string) error {
	ord := s.order()
	if len(ord) != len(e.items) {
		return nil // the session's render mounted or unmounted what the group's didn't: it renders on its own from now
	}
	for i, it := range e.items {
		in := ord[i]
		if in.id != it.id || in.typ != it.typ {
			return nil
		}
		if !it.rendered || it.post == it.pre || in.tree == it.post || sameTree(in.tree, it.post) {
			continue
		}
		name := "the page"
		if in.typ != nil {
			name = typeName(in.typ)
		}
		return &BroadcastKeyError{Type: name, ID: in.id, Key: key}
	}
	return nil
}

// sharedTail is what patch does after its render, for trees another
// session's render made: the commands the batch pushed, the change to send,
// and the reply's bookkeeping.
func (s *Session) sharedTail() (Patch, error) {
	for _, f := range s.afterRender {
		f()
	}
	s.afterRender = nil
	js, err := s.pushed()
	if err != nil {
		return Patch{}, err
	}
	p := Patch{JS: js}
	if p.Trees, err = s.treeUpdates(); err != nil {
		return Patch{}, err
	}
	s.flushTemps()
	s.settle()
	p.Streams = s.flushStreams()
	return p, nil
}

// catchUp renders the page a shared broadcast render left behind (behind),
// before what reads its last render's handlers, forms or props: the
// instances that render was another session's render again, and any tree
// that isn't what the client was sent is sent with the next reply.
func (s *Session) catchUp() error {
	if !s.behind {
		return nil
	}
	s.behind = false
	if err := s.renderAll(); err != nil {
		return err
	}
	for _, in := range s.order() {
		if in.tree != in.shadow {
			in.unsent = true
		}
	}
	return nil
}

// callEntry is a GroupCall's result, for the group's sessions making it.
type callEntry struct {
	ready chan struct{} // closed once the call returned
	res   any
	err   error
	gone  bool // the running session's ctx ended first: its result is no one else's
}

// errGroupCallPanicked is what the takers of a call that panicked get; the
// session running it panics on.
var errGroupCallPanicked = errors.New("live: a shared call panicked")

// claimCall is the entry of claim, and whether the caller is to run it.
// nil when the group is closed.
func (g *BroadcastGroup) claimCall(claim string) (e *callEntry, mine bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, false
	}
	if e = g.calls[claim]; e != nil {
		return e, false
	}
	if g.calls == nil {
		g.calls = map[string]*callEntry{}
	}
	e = &callEntry{ready: make(chan struct{})}
	g.calls[claim] = e
	return e, true
}

// run runs the call of claim for every taker of e. A call whose ctx ended
// first leaves the group: its takers claim it again.
func (g *BroadcastGroup) run(ctx context.Context, e *callEntry, claim string, call func(context.Context) (any, error)) (any, error) {
	done := false
	defer func() {
		if !done {
			e.err = errGroupCallPanicked
		}
		if e.gone {
			g.mu.Lock()
			if g.calls[claim] == e {
				delete(g.calls, claim)
			}
			g.mu.Unlock()
		}
		close(e.ready)
	}()
	e.res, e.err = call(ctx)
	e.gone = ctx.Err() != nil
	done = true
	return e.res, e.err
}

// batchCalls is a shared batch's GroupCall state in one session: the
// session's key, taken at the first call.
type batchCalls struct {
	s     *Session
	g     *BroadcastGroup
	ord   []*instance
	group string
	keyed int8 // 0 not taken yet, 1 keyed, -1 shares nothing
}

func (b *batchCalls) key() (string, bool) {
	if b.keyed == 0 {
		b.keyed = -1
		if group, _, ok := b.s.groupKey(b.ord); ok {
			b.group, b.keyed = group, 1
		}
	}
	return b.group, b.keyed > 0
}

// groupStep is the place of a TopicReceiver's call in a shared batch: its
// instance and delivery, in ReceiveTopic's ctx.
type groupStep struct {
	b    *batchCalls
	step string
}

type groupStepKey struct{}

func groupCall(ctx context.Context, scope any, call func(context.Context) (any, error)) (any, error) {
	st, _ := ctx.Value(groupStepKey{}).(*groupStep)
	if st == nil {
		return call(ctx)
	}
	group, ok := st.b.key()
	if !ok {
		return call(ctx)
	}
	h, budget := newKeyHash(), keyBudget
	if !h.value(reflect.ValueOf(scope), 0, &budget) {
		return call(ctx)
	}
	g, claim := st.b.g, fmt.Sprintf("%s\x00%s\x00%x", group, st.step, uint64(h))
	for {
		e, mine := g.claimCall(claim)
		switch {
		case e == nil:
			return call(ctx)
		case mine:
			return g.run(ctx, e, claim, call)
		}
		<-e.ready
		if !e.gone {
			return e.res, e.err
		}
	}
}

// infoBatch is InfoBatch, with g: InfoBatchShared's.
func (s *Session) infoBatch(ds []Delivery, g *BroadcastGroup) (Patch, error) {
	var herr error
	called := false
	ctx, edit := s.beginURL(s.ctx)
	order := s.order()
	var calls *batchCalls // at the first TopicReceiver of a shared batch
	for di, d := range ds {
		for _, in := range order {
			if in.comp == nil || d.Topic != "" && !slices.Contains(in.subscribed(), d.Topic) {
				continue
			}
			var ok bool
			var err error
			if tr, isTopic := in.comp.(TopicReceiver); isTopic {
				cctx := ctx
				if g != nil {
					if calls == nil {
						calls = &batchCalls{s: s, g: g, ord: order}
					}
					cctx = context.WithValue(ctx, groupStepKey{}, &groupStep{b: calls, step: in.id + "\x00" + strconv.Itoa(di)})
				}
				ok, err = tr.ReceiveTopic(cctx, d.Topic, d.Msg)
			} else {
				ok, err = callUpdate(ctx, in.comp, d.Msg)
			}
			called = called || ok
			herr = errors.Join(herr, err)
		}
	}
	if !called {
		return Patch{}, herr
	}
	s.endURL(edit)
	p, err := s.batchPatch(g, herr == nil && len(edit.had) == 0 && !edit.changed)
	if herr != nil {
		p.Error = s.errorText(herr)
	}
	return p, err
}

// batchPatch is the batch's patch: shared through g when the batch let the
// session share (clean: no error, no URL edit) and the group has, or makes,
// a render for its key; else patch's.
func (s *Session) batchPatch(g *BroadcastGroup, clean bool) (Patch, error) {
	if g == nil || !clean {
		return s.patch()
	}
	group, key, ok := s.broadcastKey()
	if !ok {
		return s.patch()
	}
	e, mine := g.claim(group)
	switch {
	case e == nil:
		return s.patch()
	case mine:
		return s.renderShared(e)
	}
	<-e.ready
	if !e.ok {
		return s.patch()
	}
	if !s.mayTake(e) {
		return s.patch()
	}
	if s.verify {
		p, err := s.patch()
		if err == nil {
			err = s.checkShared(e, key)
		}
		return p, err
	}
	s.takeShared(e)
	return s.sharedTail()
}
