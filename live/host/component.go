package host

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
)

// HostComponent is a stateful component whose state is a JSON object and
// whose behaviour is a host's (HostBridge): its Render executes its IR
// against the state, and its mount, events, topic deliveries and unmount
// are the bridge's calls. A live session treats it as any component — it
// renders into the session's trees, binds the manifest's url fields from
// the page's URL (live.URLBinder), takes events by name
// (live.NewEvents), messages by topic (live.TopicReceiver), and shares
// broadcast renders and info calls by the manifest's key
// (live.BroadcastKeyer), its state in the group's key (live.KeyScoper).
//
// Its tag is New's value; a session mounts a copy of it. Its fields are
// all its own (none is a prop). Its state is tracked by field (track.go):
// a part of its tree that reads only fields whose value is the one it
// rendered from is kept, as a Go component's guarded part is.
type HostComponent struct {
	ui.Live
	def      *Component
	*hostApp                // the app's bridge, presence and uploads, shared by the instances of its tags
	stm      map[string]any // its state as a map, while it is read or changed (st); nil when idle
	cells    []cell         // its fields while idle, and the version of each, by position in def.fieldPos
	session  string         // what the host knows the instance by
	mounted  bool
	compact_ bool // its state is in cells (st)
	used     bool // an event, a message or a write came: what its renders kept is worth keeping

	// change tracking (track.go): the host's revision of the state
	rev  uint64
	kept any // what the host handed back to be sent with the next call (Revision.Kept)

	// r holds what few instances have: allocated when one is first written, so
	// a page that has none (a counter) costs a pointer.
	r *hostRare

	holds *stateHolds // the large values it holds in the process's table (statestore.go)
}

// hostRare is what an instance holds when it has it: its URL fields' fills,
// an embedded instance's props and content, its topics, streams, memberships,
// layouts, forms, signals and kept loops. h.rr() reads it, h.rw() is where
// it is written.
type hostRare struct {
	owner *HostComponent // the instance it belongs to: a copy of the tag writes its own

	seen    map[string]string // per URL field: the URL's text it was last filled from
	snap    map[string]string // per URL query field: its text before an event
	path    map[string]bool   // the URL fields a path parameter binds
	urlErr  error             // what the first fill found wrong, for mount
	fillErr *URLError         // what the last fill after mount found wrong, for an update

	props map[string]any // an embedded instance's: what its tag gave (embedded.go)
	// content: the tag's content, rendered in the parent's scope at its latest render
	content *ui.Tree
	// slots: the slots its tag filled, by name, as of its parent's latest render
	slots map[string]any
	// partVals are the values the parts' methods returned, by group (part.go)
	partVals map[string]any
	// stale: TakeProps changed only the content, which the host needn't hear of
	onlyContent bool

	topics    []string // what the host's last result listed
	live      []string // what the session subscribes it to: topics, and presence topics (presence.go)
	newTopics bool     // live changed since the session last read it (TopicSetter)

	streams map[string]*ui.Stream[any] // its stream fields' streams (streams.go)
	tracks  map[string]Track           // its memberships, by topic (presence.go)

	layouts []*Layout // the route's layouts it renders in, outermost first (InLayouts)

	page any // its title and crumbs as ["$page", …] reads them, from the URL (page.go)

	pushed *pushed                 // what the last event's result pushes (push.go)
	forms  map[string]*formErrs    // by submit event: the errors its form shows (formerrors.go)
	fb     *feedback               // the errors and old input its mount brought, until a form is submitted
	hforms map[string]*ui.HostForm // its form fields' forms (form.go)
	sig    map[string]*sigCell     // its synced signals' replicas (signalsync.go)
	links  map[string]*sigLink     // the parent's signals its signal props are (signalprop.go)

	loops  map[uint64]*loopCache
	wrote  map[string]bool
	shared *sharedMaker // what SharedFragment gives, built once
}

// hostApp is what the instances of an app's tags share: its bridge, its
// presence, and its uploads for the upload fields (upload.go; nil: none kept).
type hostApp struct {
	bridge HostBridge
	pres   *Presence
	ups    *Uploads
}

var zeroRare hostRare

// stateAbsent stands in vals for a field the state doesn't have.
var stateAbsent any = new(struct{ absent byte })

// cell is a state field: its value while the instance is idle, and the version
// of that value (track.go).
type cell struct {
	v   any
	ver uint64
}

// st is the instance's state as a map: built from the cells it keeps while
// idle, and kept until the call or render under way compacts it again. nil for
// an instance with no state yet.
func (h *HostComponent) st() map[string]any {
	if h.stm == nil && h.compact_ {
		m := make(map[string]any, len(h.cells))
		for name, i := range h.def.fieldPos {
			if i < len(h.cells) && h.cells[i].v != stateAbsent {
				m[name] = h.cells[i].v
			}
		}
		h.stm = m
	}
	return h.stm
}

// compact keeps the state as the cells its manifest's field order gives, and
// lets the map go: an idle page holds its fields, not a map of them. A state
// with a name the manifest doesn't declare stays a map.
func (h *HostComponent) compact() {
	if h.stm == nil || h.def == nil || h.def.fieldPos == nil {
		return
	}
	h.cellsOf()
	for i := range h.cells {
		h.cells[i].v = stateAbsent
	}
	for k, v := range h.stm {
		i, ok := h.def.fieldPos[k]
		if !ok {
			h.compact_ = false
			return
		}
		h.cells[i].v = v
	}
	h.compact_ = true
	h.stm = nil
}

// cellsOf makes the cells, each absent and at version 0.
func (h *HostComponent) cellsOf() {
	if len(h.cells) != len(h.def.fieldPos) {
		h.cells = make([]cell, len(h.def.fieldPos))
		for i := range h.cells {
			h.cells[i].v = stateAbsent
		}
	}
}

// rr is the instance's rare fields to read: the zero ones when it has none.
func (h *HostComponent) rr() *hostRare {
	if h.r == nil {
		return &zeroRare
	}
	return h.r
}

// rw is the instance's rare fields to write, its own: made at the first write,
// and again for a copy of a tag whose fields the tag wrote.
func (h *HostComponent) rw() *hostRare {
	if h.r == nil || h.r.owner != h {
		n := &hostRare{}
		if h.r != nil {
			*n = *h.r
		}
		n.owner = h
		h.r = n
	}
	return h.r
}

var (
	_ live.NamedEvents    = (*HostComponent)(nil)
	_ live.TopicReceiver  = (*HostComponent)(nil)
	_ live.URLBinder      = (*HostComponent)(nil)
	_ live.BroadcastKeyer = (*HostComponent)(nil)
	_ live.URLUpdater     = (*HostComponent)(nil)
	_ live.TopicSetter    = (*HostComponent)(nil)
	_ live.KeyScoper      = (*HostComponent)(nil)
	_ ui.RootTagNode      = (*node)(nil)
)

// New is a tag of the component def, bridged by b: what a page's render
// returns (in a ui.ComponentNode, Routed for a routed page). def must be
// checked (a decoded Manifest's, or Manifest.Check).
func New(def *Component, b HostBridge) *HostComponent {
	return &HostComponent{def: def, hostApp: &hostApp{bridge: b}}
}

// Def is the component's definition.
func (h *HostComponent) Def() *Component { return h.def }

// Session is what the host knows the instance by: the protocol's
// "session", set when it mounts.
func (h *HostComponent) Session() string { return h.session }

// State is the instance's state; the caller must not modify it.
func (h *HostComponent) State() map[string]any { return h.st() }

func (h *HostComponent) LiveSchema(l *ui.LiveSchema) { l.Mount(h.mount) }

func (h *HostComponent) mount(ctx context.Context) error {
	err := h.mount0(ctx)
	if err != nil {
		h.releaseState() // an instance whose mount failed is never unmounted
	}
	return err
}

func (h *HostComponent) mount0(ctx context.Context) error {
	if h.def == nil || h.bridge == nil {
		return fmt.Errorf("host: a HostComponent is made by New, with its component and bridge")
	}
	if h.rr().urlErr != nil {
		return h.rr().urlErr
	}
	if h.session == "" {
		h.session = newSessionID()
	}
	st := h.st()
	if st == nil {
		st = map[string]any{}
	}
	u := ""
	if pu := ui.PageURL(ctx); pu != nil {
		u = pu.String()
	}
	res, err := h.bridge.Mount(ctx, MountRequest{Component: h.def.Name, Session: h.session, URL: u, State: h.withForms(ctx, st), Base: base(ctx), Signals: h.signalValues()})
	if err != nil {
		return err
	}
	state, fops, err := h.accept(res.State, nil, res.Owned)
	if err != nil {
		return err
	}
	ops, err := h.def.parseStreams(res.Streams)
	if err != nil {
		return err
	}
	tracks, err := h.def.parseTracks(res.Track, res.Untrack)
	if err != nil {
		return err
	}
	setSignals, err := h.takeSignals(res.Signals)
	if err != nil {
		return err
	}
	h.setState(state, false)
	setSignals()
	h.tookRev(res.Rev, res.Kept)
	h.applyForms(fops)
	h.mounted = true
	if err := h.refreshPage(ctx); err != nil {
		return err
	}
	h.newStreams()
	h.applyStreams(ops)
	h.applyTracks(ctx, tracks, res.Untrack)
	if t := slices.Clone(res.Subscribe); t != nil || h.rr().topics != nil {
		h.rw().topics = t
	}
	if l := h.liveTopics(); l != nil || h.rr().live != nil {
		h.rw().live = l
	}
	if len(h.rr().live) > 0 {
		h.Subscribe(h.rr().live...)
	}
	if h.keepsUploads() {
		h.ups.open(h.session, h.def)
		h.Subscribe(UploadTopic(h.session))
	}
	if err := h.mountFeedback(ctx, res.Errors, res.Old); err != nil {
		return err
	}
	return AddFlash(ctx, res.Flash)
}

// keepsUploads reports whether the instance's upload fields are kept: its
// component has some, and its app keeps them.
func (h *HostComponent) keepsUploads() bool { return h.ups != nil && h.def.hasUploads() }

// took takes a result of event, info or update: its state, and its
// topics when it lists them.
// Its pushes (push.go) are checked first, and run once the state is
// taken; an event's result is kept for its handler to return.
func (h *HostComponent) took(ctx context.Context, res StateResult, what string) error {
	h.used = true
	if res.Done != nil {
		defer res.Done()
	}
	h.rev, h.kept = 0, nil // until the result is the state
	if what == "info" && h.def.Key != nil && len(res.Signals) > 0 {
		return fmt.Errorf("host: %s's info writes signals, and the component has a broadcast key: its viewers share one render, so signals, each viewer's own, are never written by it", h.def.Name)
	}
	if len(res.Errors) > 0 {
		return fmt.Errorf("host: %s: field errors answer a form's submit, never info or update", h.def.Name)
	}
	if len(res.Reread) > 0 {
		// an engine running reads takes reread before the result gets here
		return fmt.Errorf("host: %s's result rereads %s: no engine runs the component's reads", h.def.Name, strings.Join(res.Reread, ", "))
	}
	p, err := h.checkPushes(res.Pushes, what == "event", what)
	if err != nil {
		return err
	}
	st, fops, err := h.accept(res.State, res.Changed, res.Owned)
	if err != nil {
		return err
	}
	delta := res.Changed != nil
	ops, err := h.def.parseStreams(res.Streams)
	if err != nil {
		return err
	}
	tracks, err := h.def.parseTracks(res.Track, res.Untrack)
	if err != nil {
		return err
	}
	setSignals, err := h.takeSignals(res.Signals)
	if err != nil {
		return err
	}
	if delta {
		h.patchState(res.Changed, st)
	} else {
		h.setState(st, false)
	}
	setSignals()
	h.tookRev(res.Rev, res.Kept)
	h.applyForms(fops)
	if err := h.refreshPage(ctx); err != nil {
		return err
	}
	h.applyStreams(ops)
	h.applyTracks(ctx, tracks, res.Untrack)
	if res.Subscribe != nil {
		h.rw().topics = slices.Clone(res.Subscribe)
	}
	if live := h.liveTopics(); !sameTopics(h.rr().live, live) {
		rw := h.rw()
		rw.live, rw.newTopics = live, true
	}
	h.apply(p)
	if what == "event" && (p.ops != nil || p.result != nil) {
		h.rw().pushed = p // an event that pushed nothing leaves none
	}
	return nil
}

func sameTopics(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}

// NewTopics is the topics the host's last result listed, when they
// changed since the session last read them (live.TopicSetter).
func (h *HostComponent) NewTopics() ([]string, bool) {
	if !h.rr().newTopics {
		return nil, false
	}
	h.rw().newTopics = false
	if h.keepsUploads() {
		return append(slices.Clone(h.rr().live), UploadTopic(h.session)), true
	}
	return slices.Clone(h.rr().live), true
}

// URLPatch is the message a navigation to another URL of an instance's
// route gives its tag (live.Route.Updates): the URL the page moves to and
// the path parameters its route takes from it. App's router gives it, as
// a serving engine does for a route's run, when the app's bridge takes
// update (UpdateBridge).
type URLPatch struct {
	URL    string
	Params map[string]string
}

// TakesURL reports whether a patch keeps the instance: msg a URLPatch,
// the instance mounted, and its host taking update (live.URLUpdater).
func (h *HostComponent) TakesURL(msg any) bool {
	_, ok := msg.(URLPatch)
	_, upd := h.bridge.(UpdateBridge)
	return ok && upd && h.mounted
}

// UpdateURL gives the host the instance's new URL: its state, the URL
// fields bound from it already (FillURL), the host returning the new
// state. A parameter that doesn't convert fails the navigation with the
// URLError a mount would have, before the host is called.
func (h *HostComponent) UpdateURL(ctx context.Context, msg any) error {
	p, ok := msg.(URLPatch)
	ub, upd := h.bridge.(UpdateBridge)
	if !ok || !upd {
		return fmt.Errorf("host: %s takes no update of %T", h.def.Name, msg)
	}
	if e := h.rr().fillErr; e != nil {
		h.rw().fillErr = nil
		return e
	}
	u := p.URL
	if pu := ui.PageURL(ctx); u == "" && pu != nil {
		u = pu.String()
	}
	st := h.st()
	if st == nil {
		st = map[string]any{}
	}
	params := p.Params
	if params == nil {
		params = map[string]string{}
	}
	res, err := ub.Update(ctx, UpdateRequest{Revision: h.revision(), Component: h.def.Name, Session: h.session, State: h.withForms(ctx, st), URL: u, Params: params, Base: base(ctx), Signals: h.signalValues()})
	if err != nil {
		return err
	}
	if err := h.took(ctx, res, "update"); err != nil {
		return err
	}
	if err := AddFlash(ctx, res.Flash); err != nil {
		return err
	}
	return refreshVars(ctx, h.def.vars, res.Refresh)
}

// accept is a state the host returned, canonical (encoding/json's types)
// and checked against the manifest: the whole state the instance holds
// next. A delta (changed, non-nil) is laid over the state held; owned
// values (an in-process host's, see MountResult.Owned) are taken as they
// are.
func (h *HostComponent) accept(st map[string]any, changed []string, owned bool) (map[string]any, []formOp, error) {
	if st == nil {
		return nil, nil, fmt.Errorf("host: %s: the host returned no state", h.def.Name)
	}
	delta := changed != nil
	var m map[string]any
	switch {
	case delta && owned:
		// the host's own map holds the changed fields alone
		if len(st) > len(changed) {
			for k := range st {
				if !slices.Contains(changed, k) {
					return nil, nil, fmt.Errorf("host: %s's result changes %q and its state has %q too: a delta's state holds the changed fields alone", h.def.Name, changed, k)
				}
			}
		}
		m = st
	case delta:
		m = make(map[string]any, len(changed))
		for _, k := range changed {
			if v, ok := st[k]; ok {
				m[k] = v
			}
		}
		if len(st) > len(m) {
			for k := range st {
				if !slices.Contains(changed, k) {
					return nil, nil, fmt.Errorf("host: %s's result changes %q and its state has %q too: a delta's state holds the changed fields alone", h.def.Name, changed, k)
				}
			}
		}
	case owned:
		m = maps.Clone(st)
	default:
		m = st
	}
	if !owned {
		c, err := Canon(m)
		if err != nil {
			return nil, nil, fmt.Errorf("host: %s's state: %w", h.def.Name, err)
		}
		m = c.(map[string]any)
	}
	fops, err := h.takeForms(m) // form.go
	if err != nil {
		return nil, nil, err
	}
	if err := h.checkForms(fops); err != nil {
		return nil, nil, err
	}
	for k, v := range m {
		if f, ok := h.def.State[k]; ok && engineField(f) {
			if v != nil {
				what, by := "rows", "streams operations"
				if f.Kind == KindPresence {
					what, by = "members", "track and untrack"
				}
				return nil, nil, fmt.Errorf("host: %s's state has %s, a %s: its %s are the engine's, which a result changes by %s", h.def.Name, k, f.Kind, what, by)
			}
			delete(m, k)
		}
	}
	if err := h.def.checkState(m); err != nil {
		return nil, nil, err
	}
	return m, fops, nil // for a delta, the changed fields alone
}

func newSessionID() string {
	var b [8]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Render is the component's IR executed against its state.
func (h *HostComponent) Render() ui.Node {
	n := &node{t: h.def.IR, def: h.def, state: h.withAutoIDs(h.withPresence(h.st())), content: h.rr().content, slots: h.rr().slots, id: h.ID(), layouts: h.rr().layouts, streams: h.rr().streams, cvars: h.def.vars, events: h.callEvent, comp: h.def.Name, forms: h.rr().forms, fb: h.rr().fb, page: h.pageIfRead(), of: h}
	if h.keepsUploads() {
		// the upload fields' values are the engine's, shown beside the
		// host's state
		vals, ctls := h.ups.view(h.session)
		if len(vals) > 0 {
			st := make(map[string]any, len(n.state)+len(vals))
			for k, v := range n.state {
				st[k] = v
			}
			for k, v := range vals {
				st[k] = v
			}
			n.state, n.uploads = st, ctls
		}
	}
	return n
}

// EventByName is the handler of the event name, which the host runs: nil
// for a name the manifest's events don't list.
func (h *HostComponent) EventByName(name string) live.EventFunc {
	if f := h.bindHandler(name); f != nil { // a bound field's write (bind.go)
		return f
	}
	if base, rest, ok := strings.Cut(name, ":"); ok {
		// an event with its arguments in its name (compactTarget)
		if h.def == nil || !h.def.events[base] {
			return nil
		}
		var args []json.RawMessage
		if json.Unmarshal([]byte("["+rest+"]"), &args) != nil {
			return nil
		}
		return func(ctx context.Context, ev ui.Event) error {
			ev.Args = append(args[:len(args):len(args)], ev.Args...)
			return h.event(ctx, base, ev)
		}
	}
	if h.def == nil || !h.def.events[name] {
		return nil
	}
	return func(ctx context.Context, ev ui.Event) error { return h.event(ctx, name, ev) }
}

func (h *HostComponent) event(ctx context.Context, name string, ev ui.Event) error {
	if h.rr().pushed != nil {
		h.rw().pushed = nil
	}
	args := make([]any, 0, len(ev.Args)+1)
	for i, raw := range ev.Args {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return fmt.Errorf("host: %s.%s: argument %d isn't JSON: %v", h.def.Name, name, i, err)
		}
		args = append(args, v)
	}
	if h.resetForm(name, ev) {
		return nil
	}
	switch {
	case len(ev.Args) == 0 && len(ev.Data) > 0:
		// an island's function prop: the call's first argument (island.go)
		var v any
		if err := json.Unmarshal(ev.Data, &v); err != nil {
			return fmt.Errorf("host: %s.%s: the island's argument isn't JSON: %v", h.def.Name, name, err)
		}
		args = append(args, v)
	case len(ev.Args) == 0 && (ev.Type == "submit" || ev.Form != nil):
		form := formObject(ev.Form)
		for k, f := range h.def.State {
			if f.Kind == KindUpload {
				delete(form, k) // the control's own input: the files are Uploads
			}
		}
		args = append(args, form)
	}
	return h.runEvent(ctx, name, args, &ev)
}

// callEvent runs the host's event name with args: what a kit component's
// callback (kit.go) does.
func (h *HostComponent) callEvent(ctx context.Context, name string, args []any) error {
	return h.runEvent(ctx, name, args, nil)
}

// runEvent runs the host's event name with args: what an event binding
// (ev, the browser's event) and a kit component's callback (ev nil) both
// do.
func (h *HostComponent) runEvent(ctx context.Context, name string, args []any, ev *ui.Event) error {
	if args == nil {
		args = []any{}
	}
	req := EventRequest{Revision: h.revision(), Component: h.def.Name, Session: h.session, State: h.withForms(ctx, h.st()), Event: name, Args: args, Base: base(ctx), Signals: h.signalValues()}
	if h.keepsUploads() {
		req.Uploads = h.ups.lend(h.session)
	}
	res, err := h.bridge.Event(ctx, req)
	if err != nil {
		h.rev, h.kept = 0, nil
	}
	var fe *formErrs
	if err == nil && ev != nil {
		// a submit's field errors (formerrors.go): the form shows them,
		// and the state stays as it was
		fe, err = h.formErrors(name, *ev, res.Errors)
		res.Errors = nil
	}
	if err == nil {
		err = h.took(ctx, res, "event")
	}
	if err == nil {
		err = AddFlash(ctx, res.Flash)
	}
	if err == nil {
		err = refreshVars(ctx, h.def.vars, res.Refresh)
	}
	if err == nil && ev != nil {
		h.setFormErrors(name, *ev, fe)
	}
	if h.keepsUploads() {
		h.ups.settle(h.session, err == nil && fe == nil)
	}
	return err
}

// formObject is a form's fields as one object: a field sent once its
// value, a string, one sent several times the list of its values. The
// runtime's own fields (_vk…) are left out.
func formObject(f url.Values) map[string]any {
	out := make(map[string]any, len(f))
	for k, vs := range f {
		if strings.HasPrefix(k, "_vk") {
			continue
		}
		if len(vs) == 1 {
			out[k] = vs[0]
			continue
		}
		l := make([]any, len(vs))
		for i, v := range vs {
			l[i] = v
		}
		out[k] = l
	}
	return out
}

// ReceiveTopic delivers a message published on topic to the host, which
// returns the new state. msg is the published data (any JSON value, or a
// json.RawMessage of one).
func (h *HostComponent) ReceiveTopic(ctx context.Context, topic string, msg any) (called bool, err error) {
	if h.keepsUploads() && topic == UploadTopic(h.session) {
		return true, nil // the engine's: its uploads changed, which a render shows
	}
	defer func() {
		if r := recover(); r != nil {
			called, err = true, fmt.Errorf("host: %s's info panicked: %v", h.def.Name, r)
		}
	}()
	var req InfoRequest
	if of, ok := isPresenceTopic(topic); ok {
		// a presence diff: the list it changed renders again, and a host
		// subscribing to the topic is told
		if !slices.Contains(h.rr().topics, of) {
			return true, nil
		}
		diff, err := presenceDiff(msg)
		if err != nil {
			return true, fmt.Errorf("host: a presence diff on %s: %w", of, err)
		}
		req = InfoRequest{Revision: h.revision(), Component: h.def.Name, Session: h.session, State: h.withForms(ctx, h.st()), Topic: of, Presence: diff, Base: base(ctx), Signals: h.infoSignals()}
	} else {
		data, err := Canon(msg)
		if err != nil {
			return true, fmt.Errorf("host: a message on %s has no JSON: %w", topic, err)
		}
		if topic == live.SharedTopic {
			topic = h.def.Name
		}
		req = InfoRequest{Revision: h.revision(), Component: h.def.Name, Session: h.session, State: h.withForms(ctx, h.st()), Topic: topic, Data: data, Base: base(ctx), Signals: h.infoSignals()}
	}
	info := func(ctx context.Context) (res StateResult, err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("host: %s's info panicked: %v", h.def.Name, r)
			}
		}()
		return h.bridge.Info(ctx, req)
	}
	var sr StateResult
	if h.def.Key != nil {
		// a keyed component's sessions of one group hold one state: the
		// host is asked once for all of them (live.GroupCall), the call
		// carrying the first one's session
		var res any
		res, err = live.GroupCall(ctx, h.KeyScope(), func(ctx context.Context) (any, error) { return info(ctx) })
		if err == nil {
			sr = res.(StateResult)
		}
	} else {
		sr, err = info(ctx)
	}
	if err != nil {
		return true, err
	}
	if err := h.took(ctx, sr, "info"); err != nil {
		return true, err
	}
	if err := AddFlash(ctx, sr.Flash); err != nil {
		return true, err
	}
	return true, refreshVars(ctx, h.def.vars, sr.Refresh)
}

// KeyScope is the instance's state (live.KeyScoper): sessions holding
// different states, even in fields its IR never shows, share no broadcast
// render and no info call.
func (h *HostComponent) KeyScope() any {
	if h.def == nil {
		return nil
	}
	sc := hostScope{Component: h.def.Name, State: h.st(), Forms: h.rr().forms}
	if h.keepsUploads() {
		sc.Session = h.session // its uploads are its own, and their controls
	}
	return sc
}

type hostScope struct {
	Component string
	State     map[string]any
	Forms     map[string]*formErrs // an instance's forms' errors are its own: none shares their render
	Session   string
}

// Unmount tells the host the instance is gone.
func (h *HostComponent) Unmount() {
	if !h.mounted {
		return
	}
	h.mounted = false
	h.releaseState()
	h.untrackAll(context.Background())
	if h.keepsUploads() {
		h.ups.close(h.session)
	}
	h.bridge.Unmount(context.Background(), UnmountRequest{Component: h.def.Name, Session: h.session, Kept: h.kept})
}

// BroadcastKey is the manifest's key: its const, or the text of the state
// at its path, after the component's name. A component without a key
// gives its own session's, which no other shares.
func (h *HostComponent) BroadcastKey() string {
	k := h.def.Key
	switch {
	case k == nil, h.keepsUploads(), h.def.HasForms():
		// an instance with a form shows what its visitor typed: it shares
		// no render
		// an instance with upload fields renders its own controls and
		// files: it shares no render
		return "\x00" + h.session
	case k.Const != nil:
		return h.def.Name + "\x00" + *k.Const
	}
	t, _ := keyText(lookup(h.st(), k.Path))
	return h.def.Name + "\x00" + t
}

// URL state (live.URLBinder): a field with url binds from the route's path
// parameter of that name, else from the query parameter, converted to its
// kind. Before mount a parameter that doesn't convert fails the page
// (URLError); afterwards the URL changing (back, forward, a patch) sets
// the field again, and an event changing a query-bound field writes the
// address, as a Go component's @ui.URL field does.

// URLError is a page whose URL binds a state field to a parameter that
// doesn't convert to the field's kind: 404 for a path parameter, as a Go
// page's is, else 422 naming the parameters.
type URLError struct {
	Path   bool              // a path parameter's
	Fields map[string]string // by parameter, what is wrong with it
}

func (e *URLError) Error() string {
	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("host: the URL's parameters don't fit the page")
	for i, k := range keys {
		if i == 0 {
			b.WriteString(": ")
		} else {
			b.WriteString("; ")
		}
		b.WriteString(k + ": " + e.Fields[k])
	}
	return b.String()
}

// StatusCode is the page's status.
func (e *URLError) StatusCode() int {
	if e.Path {
		return http.StatusNotFound
	}
	return http.StatusUnprocessableEntity
}

// PublicMessage is what the visitor reads.
func (e *URLError) PublicMessage() string {
	if e.Path {
		return "not found"
	}
	return e.Error()
}

// FieldErrors is what is wrong with each query parameter.
func (e *URLError) FieldErrors() map[string]string {
	if e.Path {
		return nil
	}
	return e.Fields
}

const absent = "\x01" // a parameter the URL doesn't have

// FillURL sets the URL-bound fields from the URL where it changed since the
// last fill (every one the first time), and reports whether that changed
// the state.
func (h *HostComponent) FillURL(ctx context.Context, q url.Values) bool {
	if h.def != nil && (h.def.Title != nil || len(h.def.Crumbs) > 0) {
		st := h.def.URLState(ctx, q)
		h.rw().page = pageValue(h.def.PageTitle(st), h.def.PageCrumbs(st))
	}
	if h.def == nil || len(h.def.urls) == 0 {
		return false
	}
	first := h.rr().seen == nil
	if first {
		rw := h.rw()
		rw.seen, rw.path = map[string]string{}, map[string]bool{}
	}
	h.rw().fillErr = nil
	changed := false
	for _, f := range h.def.urls {
		txt, has := ui.PageParam(ctx, f.param), false
		if txt != "" {
			has = true
			if first {
				h.rr().path[f.field] = true
			}
		} else if vs, ok := q[f.param]; ok && len(vs) > 0 {
			txt, has = vs[0], true
		}
		key := absent
		if has {
			key = txt
		}
		if last, ok := h.rr().seen[f.field]; ok && last == key {
			continue
		}
		h.rr().seen[f.field] = key
		var v any
		if has {
			var err error
			if v, err = parseKind(f.kind, txt); err != nil {
				e := h.rr().fillErr
				if first {
					e, _ = h.rr().urlErr.(*URLError)
				}
				if e == nil {
					e = &URLError{Fields: map[string]string{}}
				}
				if first {
					h.rw().urlErr = e
				} else {
					h.rw().fillErr = e
				}
				e.Path = e.Path || h.rr().path[f.field]
				e.Fields[f.param] = err.Error()
				continue
			}
		} else if first {
			continue // the host's own default
		}
		if cur, ok := h.st()[f.field]; ok && equalJSON(cur, v) || !ok && v == nil {
			continue
		}
		h.put(f.field, v)
		changed = true
	}
	return changed
}

func equalJSON(a, b any) bool {
	eq, err := jsonEqual(a, b)
	return err == nil && eq
}

// parseKind is a parameter's text as a field of kind holds it.
func parseKind(k Kind, s string) (any, error) {
	switch k {
	case KindInt:
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || math.Abs(float64(n)) >= 1<<53 {
			return nil, fmt.Errorf("%q isn't an int", s)
		}
		return float64(n), nil
	case KindFloat:
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return nil, fmt.Errorf("%q isn't a number", s)
		}
		return f, nil
	case KindBool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return nil, fmt.Errorf("%q isn't true or false", s)
		}
		return b, nil
	}
	return s, nil
}

// urlText is a field's value as its query parameter: none (false) for
// one JSON calls false — null, "", 0, false — as a Go field holding its
// zero value leaves its parameter out.
func urlText(v any) (string, bool) {
	if !truthy(v) {
		return "", false
	}
	s, err := text(v)
	return s, err == nil
}

func (h *HostComponent) queryFields(each func(f urlField)) {
	if h.def == nil {
		return
	}
	for _, f := range h.def.urls {
		if !h.rr().path[f.field] {
			each(f)
		}
	}
}

// SnapshotURL records the query-bound fields' texts, before an event.
func (h *HostComponent) SnapshotURL() {
	if h.def == nil || len(h.def.urls) == 0 {
		return // no field binds the URL: nothing to compare after the event
	}
	h.rw().snap = map[string]string{}
	h.queryFields(func(f urlField) {
		s, ok := urlText(h.st()[f.field])
		if !ok {
			s = absent
		}
		h.rr().snap[f.field] = s
	})
}

// URLChanges writes into q the query-bound fields the event changed.
func (h *HostComponent) URLChanges(q url.Values) bool {
	if h.rr().snap == nil {
		return false
	}
	defer func() { h.rw().snap = nil }()
	if h.rr().seen == nil {
		h.rw().seen = map[string]string{}
	}
	changed := false
	h.queryFields(func(f urlField) {
		before, ok := h.rr().snap[f.field]
		if !ok {
			return
		}
		s, has := urlText(h.st()[f.field])
		key := absent
		if has {
			key = s
		}
		if key == before {
			return
		}
		if has {
			q.Set(f.param, s)
		} else {
			q.Del(f.param)
		}
		h.rr().seen[f.field] = key // the URL it writes is the state's already
		changed = true
	})
	return changed
}

// URLParams are the query parameters the component keeps in the address.
func (h *HostComponent) URLParams() []string {
	var out []string
	h.queryFields(func(f urlField) { out = append(out, f.param) })
	return out
}

// pageIfRead is the page value a render reads, nil for one that reads none:
// its tree, its layouts and the templates it calls don't name the title or
// the crumbs.
func (h *HostComponent) pageIfRead() any {
	if h.def != nil && h.def.uses != nil && !h.def.uses.page && len(h.def.uses.calls) == 0 && len(h.rr().layouts) == 0 {
		return nil
	}
	return h.pageValue()
}

// BindsURL reports whether the component reads any part of the page's URL: a
// field bound from it, or a title or crumbs made from it (live.URLBinder).
func (h *HostComponent) BindsURL() bool {
	return h.def != nil && (len(h.def.urls) > 0 || h.def.Title != nil || len(h.def.Crumbs) > 0)
}
