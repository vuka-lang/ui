package live

import (
	"errors"
	"fmt"
	"hash/fnv"
	"reflect"
	"slices"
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
//     instances apart, and is another group), and the same page URL;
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
}

// NewBroadcastGroup is an empty group, for one batch.
func NewBroadcastGroup() *BroadcastGroup {
	return &BroadcastGroup{m: map[string]*shareEntry{}}
}

// Close lets go of the trees the group holds. A delivery handed the group
// after it closed renders on its own.
func (g *BroadcastGroup) Close() {
	g.mu.Lock()
	es := g.m
	g.m, g.closed = nil, true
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
// methods ran, and whether it may share at all: its key, the instances it
// renders in order, and its URL.
func (s *Session) broadcastKey() (group, key string, ok bool) {
	if !s.trees || s.whole || s.nodes == nil || s.undiffed || s.closed || s.frag != nil || len(s.calls) > 0 || len(s.reloads) > 0 {
		return "", "", false
	}
	ord := s.order()
	var typ reflect.Type
	for _, in := range ord {
		if in.private || in.temps || len(in.shared) > 0 {
			return "", "", false
		}
		if k, ok := in.comp.(BroadcastKeyer); ok && typ == nil {
			key, typ = k.BroadcastKey(), in.typ
		}
	}
	if typ == nil {
		return "", "", false
	}
	h := fnv.New64a()
	for _, in := range ord {
		h.Write([]byte(in.id))
		h.Write([]byte{0})
	}
	u := ""
	if pu := s.pageURL(); pu != nil {
		u = pu.String()
	}
	return fmt.Sprintf("%s\x00%q\x00%x\x00%d\x00%s", typeName(typ), key, h.Sum64(), len(ord), u), key, true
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

// infoBatch is InfoBatch, with g: InfoBatchShared's.
func (s *Session) infoBatch(ds []Delivery, g *BroadcastGroup) (Patch, error) {
	var herr error
	called := false
	ctx, edit := s.beginURL(s.ctx)
	order := s.order()
	for _, d := range ds {
		for _, in := range order {
			if in.comp == nil || d.Topic != "" && !slices.Contains(in.topics, d.Topic) {
				continue
			}
			var ok bool
			var err error
			if tr, isTopic := in.comp.(TopicReceiver); isTopic {
				ok, err = tr.ReceiveTopic(ctx, d.Topic, d.Msg)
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
