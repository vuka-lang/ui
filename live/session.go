// Package live runs stateful components for a connected browser: a Session
// keeps the component instances of one page, calls their event handlers and
// Update methods, and answers each with the HTML of the components whose
// output changed. It knows no transport; a WebSocket server drives it with the
// messages of protocol.go.
package live

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/vuka/v2"
)

// Session is one connected page: its render function and the instances of the
// stateful components it renders. Its methods are safe to call from several
// goroutines; each runs alone.
type Session struct {
	mu     sync.Mutex
	ctx    context.Context
	render func(ctx context.Context) ui.Node
	// adopting is set by Adopt until the next render of the page: its tags
	// set no routed page's fields.
	adopting bool
	root     *instance
	byID     map[string]*instance
	next     int
	pass     int
	again    bool // the pass must be rendered again (keyDups)
	redo     bool // rendering it again: nothing is kept, and no third time
	ids      ids  // the pass's names for library components' random ids (ids.go)
	closed   bool
	trimmed  bool        // Trim released the shadows; renderAll rebuilds them
	undiffed bool        // a render's trees aren't all diffed yet: the shadows aren't their trees'
	compact  bool        // the v2 client joined with ExtStream: stream attributes go compact
	inPass   atomic.Bool // in renderAll
	trees    bool        // a v2 connection: instances render to trees
	c        conn
	verify   bool
	whole    bool       // each instance one dynamic of its HTML: wholeTrees's
	nodes    *treeStore // where its trees are stored once for every session: nil when it doesn't share (ShareTrees at its start)
	js       []JSPush   // pushed by Render or RenderTrees since JS last drained them, for the join
	router   Router

	urlDropped  bool                           // finishURL took parameters out of the address: what the render built from it is stale
	afterRender []func()                       // what the patch under way does once it rendered, before it collects the commands pushed
	prior       map[string]*instance           // during a patch, the instances it replaces, by place: they hand a new one what they loaded
	loading     map[*ui.DeferredLoad]*instance // the deferred loads Deferred started, by the instance they load
	held        []*ui.DeferredLoad             // loads a render held for that were still running: Deferred hands them over
	stops       []context.CancelFunc           // what ends the loads a render held for (Close)

	updates map[ui.Stateful]any // a navigation's messages for kept instances, by their tags' props
	uerr    error               // what their Update methods returned
	from    *aheadTake          // the session NavigateFrom takes instances from, while it renders

	placeBuf []byte      // place's key buffer, reused per child (vuka-lang/ui#136)
	ord      []*instance // order()'s walk, reused until a render changes the kids
	ordPass  int         // the pass ord was walked at; -1: stale

	url *url.URL   // the page's URL as an event's edit left it; nil: its context's (ui.PageURL)
	q   url.Values // its query, parsed (query)

	errText func(error) string // SetErrorText's

	callNonce string      // what its Calls' tokens are bound to (call.go)
	calls     []*openCall // the components the page opened, in order
	callSeq   int         // the server's opens so far (ui.Call), naming them

	reloads []regionReload // the regions handlers asked to render again (ui.Live.Reload)

	idp      string      // the prefix of its instances' ids: "" for a page's, "s1." for a shared fragment's
	frag     *Shared     // the fragment this session renders, nil for a page's
	fragErr  error       // what a fragment's render did that a fragment may not
	shared   *SharedSet  // the fragments pages may show
	links    SharedLinks // where the page attaches to the fragments it shows
	attached []*Shared   // the fragments the browser holds for this page

	behind bool // a shared broadcast render left its instances' last render another session's (broadcast.go)

	waking *woken // a session being woken (Wake): the components it has still to place, by their places
}

// regionReload is a region a handler asked to render again in its reply:
// the selector, and the instance that asked, whose JS a region the render
// hasn't falls back to.
type regionReload struct {
	in  *instance
	sel string
}

// Patch is what an event or message changed: the HTML of each component whose
// output changed, outermost first (a changed component's update includes the
// components inside it), and the error a handler returned.
type Patch struct {
	Updates []Update     `json:"updates,omitempty"`
	Trees   []TreeUpdate `json:"trees,omitempty"`
	JS      []JSPush     `json:"js,omitempty"`
	Error   string       `json:"error,omitempty"`
	// Result is what the handler returned besides an error, as a Push
	// step's reply carries it for the browser to put Into its target
	// ({"html": …}, {"value": …}, …); none when it returned nothing.
	Result json.RawMessage `json:"result,omitempty"`
	// Err is the handler's error as it returned it, for a transport to
	// read (a plain form post answering 422, or a redirect); never sent.
	Err error `json:"-"`
	// Streams is the stream batches the patch carries, for a development
	// toolbar; never sent.
	Streams []StreamBatch `json:"-"`
}

// JSPush is JS commands a component pushed (ui.Live.PushJS), for the
// browser to run once the message carrying it is applied: Ops, the
// commands' JSON, run with the element whose data-vk-id is ID as This.
type JSPush struct {
	ID  string          `json:"id"`
	Ops json.RawMessage `json:"ops"`
}

// TreeUpdate is an instance's change on a v2 connection (see RenderTrees):
// its whole tree (Full), the change to the tree the client holds, or its
// whole HTML when that is smaller. Tree is JSON, encoded as components.md
// ("Protocol v2") describes.
type TreeUpdate struct {
	ID   string          `json:"id"`
	Full bool            `json:"full,omitempty"`
	Tree json.RawMessage `json:"tree,omitempty"`
	HTML string          `json:"html,omitempty"`
}

// Update is a component's new HTML. ID is the data-vk-id of the element it
// replaces; RootID is the page itself, whose HTML replaces the container's
// content.
type Update struct {
	ID   string `json:"id"`
	HTML string `json:"html"`
}

// RootID is the id of the page's own render, which owns the handlers of
// elements outside any stateful component.
const RootID = "c0"

// NewSession is a session rendering the page render returns. ctx is the
// context of Mount, handlers and Update methods, and of every render.
func NewSession(ctx context.Context, render func(ctx context.Context) ui.Node) *Session {
	return newSession(ctx, render, "")
}

func newSession(ctx context.Context, render func(ctx context.Context) ui.Node, idp string) *Session {
	s := &Session{ctx: ctx, render: render, byID: map[string]*instance{}, verify: Verify, whole: wholeTrees, callNonce: newNonce(), idp: idp}
	if ShareTrees {
		s.nodes = &treeNodes
	}
	s.root = &instance{s: s, id: idp + RootID, children: map[string]*instance{}}
	s.byID[s.root.id] = s.root
	return s
}

// Render renders the whole page, mounting the components it meets for the
// first time, and returns its HTML: what the page's container holds.
func (s *Session) Render() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trees = false
	s.refresh()
	if err := s.renderAll(); err != nil {
		return "", err
	}
	if s.holdRender() {
		s.refresh()
		if err := s.renderAll(); err != nil {
			return "", err
		}
	}
	s.reloads = nil // a mount's Reload: the whole page rendered
	js, err := s.pushed()
	if err != nil {
		return "", err
	}
	s.js = append(s.js, js...)
	s.settle()
	html := s.root.html()
	s.flushStreams()
	return html, nil
}

// RenderTrees makes the session a v2 one and renders the whole page as every
// instance's render tree, the page's first: what a v2 client joins with.
// From then on patches carry Trees instead of Updates. It starts the
// connection afresh: every statics id and kept string is forgotten.
func (s *Session) RenderTrees() ([]TreeUpdate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trees = true
	s.c.reset()
	s.detachAll()
	s.refresh()
	if err := s.renderAll(); err != nil {
		return nil, err
	}
	if s.holdRender() {
		s.refresh()
		if err := s.renderAll(); err != nil {
			return nil, err
		}
	}
	s.reloads = nil // a mount's Reload: the whole page rendered
	js, err := s.pushed()
	if err != nil {
		return nil, err
	}
	s.js = append(s.js, js...)
	ups, err := s.treeUpdates()
	if err != nil {
		return nil, err
	}
	s.flushTemps()
	s.settle()
	s.flushStreams()
	return ups, nil
}

// JS is the commands components pushed while the last Render or
// RenderTrees mounted them (from a connected Mount), for the join's reply;
// it returns them once.
func (s *Session) JS() []JSPush {
	s.mu.Lock()
	defer s.mu.Unlock()
	js := s.js
	s.js = nil
	return js
}

// Adopt hands the session to a new connection: ctx is the context of its
// handlers, Update methods and renders from now on, and render (when not
// nil) the page's render function. The instances stay mounted with their
// state, so a session kept from a page's HTTP render can serve its live
// connection without mounting again: the next Render or RenderTrees renders
// the kept instances, and commands they pushed while mounting are still in
// JS. The old context must not be needed again — it is usually a finished
// request's.
func (s *Session) Adopt(ctx context.Context, render func(ctx context.Context) ui.Node) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("live: the session is closed")
	}
	s.ctx = ctx
	s.setURL(nil)
	if render != nil {
		s.render, s.adopting = render, true
	}
	return nil
}

// refresh makes every instance render again, its output sent whole.
func (s *Session) refresh() {
	s.trimmed = false
	for _, in := range s.byID {
		in.fresh, in.trimmed = true, false
		in.setShadow(nil)
	}
}

// HTML is the page's HTML as last rendered, without rendering it again.
func (s *Session) HTML() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.trees {
		var b strings.Builder
		s.root.treeHTML(&b)
		return b.String()
	}
	return s.root.html()
}

// Event calls the handler ev.Target names with the event's payload, renders
// the page again, and returns the components whose output changed. A
// handler's error is the patch's Error; the returned error is the session's:
// an unknown handler, or a render that failed.
func (s *Session) Event(ev ui.Event) (Patch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.catchUp(); err != nil {
		return Patch{}, err
	}
	fn := s.handler(ev.Target)
	if fn == nil {
		return Patch{}, s.noHandler(ev.Target)
	}
	if err := s.applyStates(ev.States); err != nil {
		return Patch{}, err
	}
	return s.run(fn, ev)
}

// applyStates applies the browser's dirty synced states carried by an event
// (one state, §12) to the instances that hold them, before the event's
// handler runs. A write naming no state of the page is dropped (the
// instance may be gone); one naming a state that isn't synced, or carrying
// a value that isn't its type, is an error — the value is the visitor's.
func (s *Session) applyStates(writes map[string]ui.StateWrite) error {
	for key, w := range writes {
		id, _, ok := strings.Cut(key, ":")
		if !ok {
			continue
		}
		in := s.byID[id]
		if in == nil || in.comp == nil {
			continue
		}
		if _, err := ui.ApplyStateWrite(in.comp, key, w); err != nil {
			return err
		}
	}
	return nil
}

// run calls a handler for ev, renders the page again and returns what
// changed. A handler's error redirecting (ui.RedirectOf: web.Redirect) moves
// the page there instead of being shown, and one that shows only in the page
// (ui.QuietError: a form that didn't pass its checks) isn't the patch's
// Error; both are its Err.
func (s *Session) run(fn any, ev ui.Event) (Patch, error) {
	ctx, edit := s.beginURL(s.ctx)
	ctx = ui.WithCaller(ctx, caller{s, ev.Target})
	res, herr := callPush(ctx, fn, ev)
	for _, t := range ev.Shown {
		// the hidden forms and lazy regions the event's chain showed: theirs
		// run after it, so a Load in it is what an Init sees
		if init, ok := s.handler(t).(ui.InitHandler); ok {
			if _, err := callPush(ctx, init, ui.Event{Target: t, Type: "vkinit"}); err != nil && herr == nil {
				herr = err
			}
		}
	}
	s.endURL(edit)
	if to, ok := ui.RedirectOf(herr); ok && ui.LoadableURL(to) {
		s.afterRender = append(s.afterRender, func() { s.root.js = append(s.root.js, ui.JS.Navigate(to)) })
	}
	p, err := s.patch()
	p.Err = herr
	if res != nil && herr == nil {
		j, jerr := json.Marshal(res)
		if jerr != nil {
			return p, jerr
		}
		p.Result = j
	}
	if _, redirect := ui.RedirectOf(herr); herr != nil && !redirect && !ui.QuietError(herr) {
		p.Error = s.errorText(herr)
	}
	return p, err
}

// Submit submits the form of the page whose identity is id (its _vk_form
// field) with values, as a plain HTML POST of it does: the submit handler
// its last render registered runs as the form's submit event would, and
// the page renders again. The patch's Err is the handler's: ui.ErrFormInvalid
// when the form didn't pass its checks, a redirect, or the handler's own.
func (s *Session) Submit(id string, values url.Values) (Patch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.catchUp(); err != nil {
		return Patch{}, err
	}
	var fn any
	for _, in := range s.order() {
		if f, ok := in.forms[id]; ok {
			fn = f
			break
		}
	}
	if fn == nil {
		return Patch{}, &NoFormError{ID: id}
	}
	return s.run(fn, ui.Event{Target: "form:" + id, Type: "submit", Form: values})
}

// NoFormError is the error of a submit naming a form the page doesn't
// render (Session.Submit).
type NoFormError struct{ ID string }

func (e *NoFormError) Error() string { return fmt.Sprintf("live: the page has no form %q", e.ID) }

// Handler is the function an event's target names ("c1:0", "c1:row-42:0"): a method
// value such as c.Inc, for a transport to say which handler an event ran
// (a development toolbar's "Counter.Inc"); nil when it names none.
func (s *Session) Handler(target string) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.catchUp() != nil {
		return nil
	}
	return s.boundMethod(s.handler(target))
}

// Component is the component an event's target belongs to ("c1:0",
// "c1:Inc"): the instance's, for a transport to read what its type
// declares (a gate on the type, refusing every event of it) before the
// handler runs; nil when the target names no instance, or one that is no
// component (the page's root).
func (s *Session) Component(target string) ui.Stateful {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, _, _ := strings.Cut(target, ":")
	if in := s.byID[id]; in != nil {
		return in.comp
	}
	return nil
}

// handler is the function target names: an instance's handler by number
// ("c1:0") or under a key ("c1:row-42:0", see scope.Handler), one a command
// it pushed names ("c1:0p", see pushHandler), or a method of its component
// by name ("c1:Inc", what the component's scripts push) when AllowPush
// allows it. A name is no number or method when it has a colon, so a
// target with one only ever looks in the keyed handlers, and then in a
// component answering events by name (NamedEvents).
func (s *Session) handler(target string) any {
	if target == RootID+":"+callOpen {
		return s.openEvent
	}
	id, n, ok := strings.Cut(target, ":")
	in := s.byID[id]
	if !ok || in == nil {
		return nil
	}
	if n == ReloadEvent {
		return func() { renderAgain(in) }
	}
	var fn any
	if strings.IndexByte(n, ':') >= 0 {
		fn = in.keyed[n]
		if fn == nil {
			// a component answering by name takes the name's arguments
			// after a colon ("c1:Bump:5"): what its markup writes in place
			// of a keyed handler
			if ne, ok := in.comp.(NamedEvents); ok {
				if f := ne.EventByName(n); f != nil {
					return f
				}
			}
		}
	} else if p, ok := strings.CutSuffix(n, "p"); ok && isNumber(p) {
		fn = in.pushes[n]
	} else if h, err := strconv.Atoi(n); err != nil {
		if re, ok := in.comp.(ResultEvents); ok {
			if f := re.EventResultByName(n); f != nil {
				return f
			}
		}
		if ne, ok := in.comp.(NamedEvents); ok {
			if f := ne.EventByName(n); f != nil {
				return f
			}
			return nil
		}
		fn = pushable(in.comp, n)
	} else if h >= 0 && h < len(in.handlers) {
		fn = in.handlers[h]
	}
	if set, ok := fn.(ui.Setter); ok && in.src != nil {
		// what it sets are props: the tag's too, or its next render would
		// set them back — unless the tag is a routed page's, which sets
		// none.
		return func(ctx context.Context, ev ui.Event) error {
			if err := set(ctx, ev); err != nil {
				return err
			}
			in.set = true
			if !in.routed {
				copyProps(in.src, in.comp)
			}
			return nil
		}
	}
	return fn
}

// ReloadEvent is the handler of an instance a region reload names
// ("c3:vkreload", ui.JS.Reload("#id")): the instance, and those it
// renders, render again as they are, none mounting afresh.
const ReloadEvent = "vkreload"

// renderAgain marks in and the instances it rendered to render again.
func renderAgain(in *instance) {
	in.set = true
	for _, k := range in.kids {
		renderAgain(k)
	}
}

// isNumber reports whether s is a decimal number, no sign.
func isNumber(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// noHandler is the error of an event whose target names no handler, saying
// whose it would have been and why it's gone.
func (s *Session) noHandler(target string) error {
	id, n, _ := strings.Cut(target, ":")
	in := s.byID[id]
	e := &NoHandlerError{Target: target}
	keyed := strings.IndexByte(n, ':') >= 0
	const gone = "its last render has none under that key (the item is gone, or its handlers changed)"
	switch {
	case in == nil && isSharedID(id):
		return &SharedEventError{Target: target}
	case in == nil:
		e.reason = fmt.Sprintf("no component %s is mounted (it was unmounted, or the page navigated)", id)
		return e
	case in.comp == nil && keyed:
		e.Component = "page"
		e.reason = "the page: " + gone
		return e
	case in.comp == nil && n != "":
		e.Component = "page"
		e.reason = fmt.Sprintf("the page's last render has %d", len(in.handlers))
		return e
	}
	e.Component = typeName(in.typ)
	if keyed {
		e.reason = fmt.Sprintf("%s (%s): %s", e.Component, id, gone)
	} else if p, ok := strings.CutSuffix(n, "p"); ok && isNumber(p) {
		e.reason = fmt.Sprintf("%s (%s) keeps the handlers of its last %d pushed commands, and this one is older", e.Component, id, maxPushes)
	} else if isNumber(n) {
		e.reason = fmt.Sprintf("%s (%s): its last render has %d", e.Component, id, len(in.handlers))
	} else {
		e.reason = fmt.Sprintf("%s (%s) takes no push named %s", e.Component, id, n)
	}
	return e
}

// typeName is a component's type as an error names it, its package's name
// and the type's ("views.Table"), a generic one's type arguments elided
// ("views.Table[…]").
func typeName(t reflect.Type) string {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	name, _, generic := strings.Cut(t.String(), "[")
	if generic {
		name += "[…]"
	}
	return name
}

// AllowPush lets a component's scripts push its methods by name: typ is
// the component's struct type as reflect spells it ("main.Counter",
// "example.com/app/views.Chart"), methods the names its scripts push,
// replacing any allowed before (none: no pushes by name). The vuka command
// lists them (each ctx.push("Name") of the scripts) and web registers them
// from its manifest. A component nothing allows accepts no pushes by name;
// the handlers its page renders work regardless. Render, its hooks, an
// Update and methods promoted from what it embeds are never pushed. "_set" allows
// setting its bind: fields (ui.SetBound), as a page script's
// live.<field>.set(v) does.
func AllowPush(typ string, methods ...string) {
	pushMu.Lock()
	defer pushMu.Unlock()
	if len(methods) == 0 {
		delete(pushAllowed, typ)
		return
	}
	pushAllowed[typ] = slices.Clone(methods)
}

var (
	pushMu      sync.RWMutex
	pushAllowed = map[string][]string{}
)

func pushable(c ui.Stateful, name string) any {
	if c == nil || name == "Render" || ui.IsHook(c, name) {
		return nil
	}
	m, found := vuka.MethodByName(reflect.TypeOf(c), name)
	if found && ui.IsUpdate(m.Method) {
		return nil
	}
	v := reflect.ValueOf(c)
	if v.Kind() != reflect.Pointer || v.Type().Elem().Kind() != reflect.Struct {
		return nil
	}
	t := v.Type().Elem()
	pushMu.RLock()
	ok := slices.Contains(pushAllowed[t.PkgPath()+"."+t.Name()], name) || streamPushAllowed(v.Type(), name)
	pushMu.RUnlock()
	if !ok {
		return nil
	}
	if name == "_set" {
		// a page script's live.<field>.set(v): its bind: fields, as an
		// island page sets them.
		return ui.Setter(func(ctx context.Context, ev ui.Event) error { return ui.SetBound(ctx, v, ev.Data) })
	}
	if !found {
		return nil
	}
	for i := 0; i < t.NumField(); i++ {
		if f := t.Field(i); f.Anonymous {
			if _, ok := vuka.MethodByName(reflect.PointerTo(f.Type), name); ok {
				return nil
			}
			if _, ok := vuka.MethodByName(f.Type, name); ok {
				return nil
			}
		}
	}
	return m.Bind(v).Interface()
}

// Delivery is a message for the instances subscribed to Topic ("" for all).
type Delivery struct {
	Topic string
	Msg   any
}

// Info delivers msg to the Update method fitting its type of every instance
// subscribed to topic (of every instance, for ""), renders the page again if
// any took it, and returns what changed. An Update's error is the patch's Error.
func (s *Session) Info(topic string, msg any) (Patch, error) {
	return s.InfoBatch([]Delivery{{topic, msg}})
}

// InfoBatch delivers each of ds, in order, as Info does, and renders the page
// once for all of them: the Update methods see every message and see them in
// the order given, and one patch says what the batch changed. The instances
// that take a message are those mounted when the batch begins, so a component
// the batch's render mounts hears of none of its messages, and one it
// unmounts hears them all.
func (s *Session) InfoBatch(ds []Delivery) (Patch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.infoBatch(ds, nil)
}

// Deferred starts the deferred loads of the pages and components the
// session holds (ui.StartDeferred) not started yet, each once: the
// transport runs each (Run, with a context ending when the page does) once
// the page has joined, and after each event for the components it mounted,
// and hands it to Loaded.
func (s *Session) Deferred() []*ui.DeferredLoad { return s.deferred(ui.StartDeferred) }

// DeferredSeen starts, as Deferred does, the deferred groups loading when
// seen (ui.Defer.WhenSeen) that groups names, of every page and component
// the session holds that defers one by that name: the browser names them
// once their fallbacks scroll into view. A group started already, loading
// at once, or deferred by none starts nothing.
func (s *Session) DeferredSeen(groups []string) []*ui.DeferredLoad {
	return s.deferred(func(c ui.Stateful) []*ui.DeferredLoad { return ui.StartSeen(c, groups) })
}

// deferred starts what start starts of each page and component, keeping
// each load's instance for Loaded.
func (s *Session) deferred(start func(ui.Stateful) []*ui.DeferredLoad) []*ui.DeferredLoad {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deferredLocked(start, true)
}

// deferredLocked is deferred with the session locked; handOver adds the
// loads a render held for that are still running.
func (s *Session) deferredLocked(start func(ui.Stateful) []*ui.DeferredLoad, handOver bool) []*ui.DeferredLoad {
	if s.closed {
		return nil // what it held is unmounted, or another session's now
	}
	for d, in := range s.loading {
		if s.byID[in.id] != in {
			delete(s.loading, d) // its instance is gone: Loaded drops it
		}
	}
	var out []*ui.DeferredLoad
	if handOver {
		for _, d := range s.held {
			if _, ok := s.loading[d]; ok {
				out = append(out, d)
			}
		}
		s.held = nil
	}
	for _, in := range s.order() {
		if in.comp == nil {
			continue
		}
		for _, d := range start(in.comp) {
			if s.loading == nil {
				s.loading = map[*ui.DeferredLoad]*instance{}
			}
			s.loading[d] = in
			out = append(out, d)
		}
	}
	return out
}

// Loaded gives its instance what the deferred load d loaded (or its error,
// as the session's error text says, for the component to read), renders
// the page again, and returns what changed: nothing when the instance is
// gone, its page navigated away from or its tag no longer rendered.
func (s *Session) Loaded(d *ui.DeferredLoad) (Patch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Patch{}, errors.New("live: the session is closed")
	}
	if !s.apply(d) {
		return Patch{}, nil
	}
	return s.patch()
}

// apply gives d's instance what d loaded, marking it to render again; false
// when the session no longer holds it.
func (s *Session) apply(d *ui.DeferredLoad) bool {
	in, ok := s.loading[d]
	delete(s.loading, d)
	if !ok || s.byID[in.id] != in {
		return false
	}
	d.Apply(s.errorTextFn())
	in.set = true
	return true
}

// LoadDeferred runs the deferred loads not started yet, those loading when
// seen too, concurrently, with
// ctx, applies them and renders the page again: a page rendered for a
// client that has no connection to receive them over later (a form posted
// without script) shows them loaded, or failed.
func (s *Session) LoadDeferred(ctx context.Context) error {
	ds := s.deferred(ui.StartAllDeferred)
	if len(ds) == 0 {
		return nil
	}
	var wg sync.WaitGroup
	for _, d := range ds {
		wg.Go(func() { d.Run(ctx) })
	}
	wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("live: the session is closed")
	}
	for _, d := range ds {
		s.apply(d)
	}
	_, err := s.patch()
	return err
}

func (s *Session) errorTextFn() func(error) string {
	text := s.errText
	return func(err error) string {
		if m, ok := PublicMessage(err); ok {
			return m
		}
		if text == nil {
			return "error"
		}
		return text(err)
	}
}

// Topics is every topic an instance subscribes to, sorted: what the transport
// routes to Info. It changes as instances come and go.
func (s *Session) Topics() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ts []string
	for _, in := range s.byID {
		for _, t := range in.subscribed() {
			if !slices.Contains(ts, t) {
				ts = append(ts, t)
			}
		}
	}
	slices.Sort(ts)
	return ts
}

// Route is the page a URL renders, what a Router gives Navigate: Render,
// the page's render function, with Ctx (when set) the context of what runs
// from then on, or, with Render nil, Redirect, a URL for the browser to load
// (the URL itself when empty). Updates holds messages for a patch: an
// instance kept for a tag whose props are a key takes the value in its
// Update method before it renders.
type Route struct {
	Ctx      context.Context
	Render   func(ctx context.Context) ui.Node
	Redirect string
	Updates  map[ui.Stateful]any
	// Keep keeps, on a navigation, the instances the new page renders
	// where the old one rendered them, as a patch does, instead of
	// unmounting every one first; those it doesn't render are unmounted
	// after it renders. A router keeps a layout's components this way,
	// giving the page below the layout a ui.Keyed key of its own per
	// page, so that the page's components mount afresh.
	Keep bool
	// URLOnly says the navigation changes only parameters the page's
	// components keep in the address (URLParams): a patch with it keeps
	// every instance, without an Update, as the components' @ui.URL fields
	// and DataTables read the new address as they render.
	URLOnly bool
	// URL is the page's URL, what its components' @ui.URL fields read,
	// when Ctx doesn't carry it (ui.WithPageURL); the navigate message
	// sets it.
	URL string
}

// Router resolves the URLs a connected page navigates to.
type Router func(url string) Route

// SetRouter sets what the navigate message renders. Without a router every
// navigation is a full page load: the reply is a redirect.
func (s *Session) SetRouter(r Router) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.router = r
}

// Navigate makes rt's page the session's, renders it, and returns what
// changed, as an event's patch. As a patch (patch true), the instances the
// new page renders where the old one rendered them stay mounted, their props
// set from its tags, and those rt.Updates names take their message first.
// Otherwise every instance is unmounted
// and the new page's mount afresh. The page itself (c0) is the same
// instance either way, so a client gets only what changed of its markup — on
// a v2 connection, against the statics it already holds.
//
// The router decides what may be kept, not the client asking for a patch:
// a patch with no rt.Updates is a navigation, every instance mounting
// afresh, and an instance whose tag rt.Updates names is kept only when an
// Update method of its takes the message — else it mounts afresh, so its
// Mount sees the new URL. A component that checks in Mount whether the
// visitor may see what its props name must check again in that Update.
//
// An error — a Mount's or an Update's, or the render's — fails the
// navigation: Navigate returns it, every instance is unmounted, and the
// page has no handlers until it navigates or joins again (a browser
// loads the URL itself, getting the route's own answer).
func (s *Session) Navigate(rt Route, patch bool) (Patch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.navigateTo(rt, patch)
}

// navigateTo is Navigate, with the session locked.
func (s *Session) navigateTo(rt Route, patch bool) (Patch, error) {
	if s.closed {
		return Patch{}, errors.New("live: the session is closed")
	}
	if rt.Render == nil {
		return Patch{}, errors.New("live: Navigate to a route without a page")
	}
	s.render = rt.Render
	if rt.Ctx != nil {
		s.ctx = rt.Ctx
	}
	s.setURL(nil)
	if ui.PageURL(s.ctx) == nil && rt.URL != "" {
		if u, err := url.Parse(rt.URL); err == nil {
			s.setURL(u)
		}
	}
	if patch {
		s.prior = map[string]*instance{}
		defer func() { s.prior = nil }()
		var walk func(*instance)
		walk = func(in *instance) {
			for _, c := range in.children {
				if c.at != "" {
					s.prior[c.at] = c
				}
				walk(c)
			}
		}
		walk(s.root)
	}
	whole := !patch || len(rt.Updates) == 0 && !rt.URLOnly
	if !rt.Keep && whole {
		for _, in := range s.order()[1:] {
			unmount(in)
		}
		s.calls = nil
		s.byID = map[string]*instance{s.root.id: s.root}
		s.root.children, s.root.kids = map[string]*instance{}, nil
	}
	if whole {
		// another page: its keys are its own, whatever the last one's were
		for _, in := range s.byID {
			if len(in.keyed) > 0 {
				in.pageKeys++
				in.set = true // it renders: its render's ids are the new page's
			}
		}
	}
	s.updates, s.uerr = maps.Clone(rt.Updates), nil
	defer func() { s.updates, s.uerr = nil, nil }()
	p, err := s.patch()
	if err = cmp.Or(err, s.uerr); err != nil {
		// nothing of a page that failed to render, or whose Update refused
		// its URL, stays mounted to take events
		for _, in := range s.order()[1:] {
			unmount(in)
		}
		s.calls = nil
		s.byID = map[string]*instance{s.root.id: s.root}
		s.root.children, s.root.kids, s.root.handlers, s.root.keyed = map[string]*instance{}, nil, nil, nil
		return Patch{}, err
	}
	return p, nil
}

// Close unmounts every instance the session holds. The session renders
// nothing after it, and closing it again does nothing. Instances a
// navigation took from it (NavigateFrom) are no longer its own, so Close
// leaves them to the session that took them.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.close()
}

// close is Close, with the session locked: the instances in render order,
// then those no render reached, each once.
func (s *Session) close() {
	if s.closed {
		return
	}
	for _, in := range s.order() {
		if s.byID[in.id] == in {
			unmount(in)
			delete(s.byID, in.id)
		}
	}
	for _, in := range s.byID {
		unmount(in)
	}
	s.byID, s.loading, s.held, s.closed = map[string]*instance{}, nil, nil, true
	for _, stop := range s.stops {
		stop()
	}
	s.stops = nil
	s.detachAll()
}

// occur counts one more of key in the render under way and returns how many
// there are: the map is made by the first, so an instance that names nothing
// holds none.
func (in *instance) occur(key string) int {
	if in.occ == nil {
		in.occ = map[string]int{}
	}
	in.occ[key]++
	return in.occ[key]
}

// child makes c the instance at place under in. A leaf component has no map.
func (in *instance) child(place string, c *instance) {
	if in.children == nil {
		in.children = map[string]*instance{}
	}
	in.children[place] = c
}

// instance is a stateful component in the session, or the page itself (comp nil).
type instance struct {
	s        *Session
	tables   *ui.TableUse // the DataTables its last render resolved
	id       string
	comp     ui.Stateful
	typ      reflect.Type
	scoper   bool                 // comp is a KeyScoper (broadcastKey)
	children map[string]*instance // by place: key path, site, key or occurrence
	kids     []*instance          // in render order, this pass
	occ      map[string]int
	lazy     map[string]bool // the lazy regions its renders showed, by LazyKey
	handlers []any
	keyed    map[string]any     // its render's handlers under a key, by what follows "c1:" in their ids (keyedHandler)
	pushes   map[string]any     // the handlers of the commands it pushed, by id (pushHandler)
	forms    map[string]any     // the submit handlers of the forms its last render has, by identity
	claimed  map[string]uintptr // the forms its render under way shows, by identity (ClaimForm)
	pushIDs  []string           // their ids, oldest first, at most maxPushes
	pushSeq  int                // the number of the next one
	topics   []string
	js       []ui.Commands // pushed since the last reply
	seen     int
	src      ui.Stateful // the props its tag last rendered it with
	routed   bool        // a routed page: its exported fields are its own
	shown    ui.Stateful // a routed page's fields as it last rendered
	set      bool        // a page script set its props: it renders again
	own      string      // its HTML, each child as a marker
	changed  bool
	fresh    bool
	key      any          // its tag's key, written on its root as data-vk-key
	url      ui.URLFields // its @ui.URL fields' bookkeeping
	urlKey   string       // its tag's urlKey
	at       string       // its place under the root, the places of its parents and its own

	shared     []*Shared         // the shared fragments its last render shows
	tree       *ui.Tree          // its last render, on a v2 connection (treestore.go)
	shadow     *ui.Tree          // what the client holds of it, a tree of the store; nil: nothing yet
	trimmed    bool              // its shadow was released: tree is what the client holds (Trim)
	rendered   bool              // rendered this pass (not skipped)
	temps      bool              // its renders had a Temporary region (temporary.go)
	contextual bool              // context-dependent output must not use state-only render reuse
	vars       map[string]uint64 // the template variables its last render read, at their versions
	idn        int               // the random ids its render named so far (ids.go)
	methods    []*methodProp     // its func props set to method values (methodprops.go)
	called     atomic.Bool       // its last render called one of them

	call *openCall      // a stateful component a Call opened: its render is in its presentation
	acts map[string]any // the Action props of the Calls its render shows, by their place (CallAction)

	dups keyDups // the keys its render met more than once (keyedHandler)

	renders  int              // its renders so far
	private  bool             // its last render showed what is the session's own: a form, a Call, a lazy region, a stream push (broadcast.go)
	unsent   bool             // its tree isn't what the client holds, though it wasn't rendered this pass (catchUp)
	effects  int              // what its renders did beyond naming handlers (guard.go)
	keyLog   []keyedRec       // the handlers its render under way named under a key
	guards   map[uint64]*kept // what its guarded parts built, by site (guard.go)
	guardN   map[uint64]int   // the guarded parts its render under way met, by site
	kept     []any            // the values of those it kept
	pageKeys int              // the pages it stayed mounted across (keyPath)
}

func (in *instance) ID() string { return in.id }

// subscribed is the topics the instance subscribes to, taking a list its
// component replaced them with (TopicSetter).
func (in *instance) subscribed() []string {
	if ts, ok := in.comp.(TopicSetter); ok {
		if l, set := ts.NewTopics(); set {
			in.topics = slices.Clone(l)
		}
	}
	return in.topics
}

func (in *instance) Subscribe(topics ...string) {
	if in.s.frag != nil {
		in.s.refuseShared("Subscribe")
		return
	}
	for _, t := range topics {
		if !slices.Contains(in.topics, t) {
			in.topics = append(in.topics, t)
		}
	}
}

func (in *instance) PushJS(c ui.Commands) {
	if in.s.frag != nil {
		in.s.refuseShared("PushJS")
		return
	}
	in.js = append(in.js, c)
}

func (in *instance) Reload(sel string) {
	if in.s.frag != nil {
		in.s.refuseShared("Reload")
		return
	}
	in.s.reloads = append(in.s.reloads, regionReload{in, sel})
}

// applyReloads marks the instances whose last renders have the elements
// handlers asked to reload (ui.Live.Reload) to render again, before the
// reply's render decides what to keep. A region the last render hasn't is
// handed to the browser as the pushed command would be, which reports it
// in development.
func (s *Session) applyReloads() {
	for _, r := range s.reloads {
		if in := s.ownerOf(strings.TrimPrefix(r.sel, "#")); in != nil {
			renderAgain(in)
		} else {
			r.in.js = append(r.in.js, ui.JS.Reload(r.sel))
		}
	}
	s.reloads = nil
}

// ownerOf is the instance whose own last render — the markup around the
// instances it renders — has the element with the id; nil when none has.
func (s *Session) ownerOf(id string) *instance {
	needle := ` id="` + html.EscapeString(id) + `"`
	for _, in := range s.order() {
		if s.trees {
			if in.tree == nil {
				continue
			}
			var b strings.Builder
			in.tree.HTML(&b, nil)
			if strings.Contains(b.String(), needle) {
				return in
			}
		} else if strings.Contains(in.own, needle) {
			return in
		}
	}
	return nil
}

// pushed encodes the commands instances pushed, in render order, each Push
// step's handler registered with its instance after its render's own.
func (s *Session) pushed() ([]JSPush, error) {
	var out []JSPush
	for _, in := range s.order() {
		for _, c := range in.js {
			ops, err := ui.EncodeJS(ui.WithLiveHost(s.ctx, &scope{in: in, push: true}), c)
			if err != nil {
				in.js = nil
				return nil, err
			}
			out = append(out, JSPush{in.id, ops})
		}
		in.js = nil
	}
	return out, nil
}

// scope is where a render is: the instance whose output it is, and the keys
// of the elements around it.
type scope struct {
	in   *instance
	keys string
	push bool   // encoding commands the instance pushed, not its render
	path string // the keys as they name a handler; "" outside any key (keyPath)
	n    *int   // the handlers named under path, by this key's element
}

func (sc *scope) ContextRead() { sc.in.contextual = true; sc.in.effects++ }

// LocalContextRead is a Ctx build reading what its own render set (a
// renderLocal key): the instance stays keepable, but a guarded part reading
// it renders every time, the value being set outside the part.
func (sc *scope) LocalContextRead() { sc.in.effects++ }

// VarRead records a template variable the instance's render read
// (ui.ReadVar), at its version.
func (sc *scope) VarRead(name string, ver uint64) {
	sc.in.effects++
	if sc.in.vars == nil {
		sc.in.vars = map[string]uint64{}
	}
	sc.in.vars[name] = ver
}

// Form keeps the submit handler of a form the instance renders, for a
// plain POST of it (Submit).
func (sc *scope) Form(id string, submit any) {
	sc.in.effects++
	if sc.push {
		return
	}
	sc.in.private = true
	if sc.in.s.frag != nil {
		sc.in.s.refuseShared("a form")
		return
	}
	if sc.in.forms == nil {
		sc.in.forms = map[string]any{}
	}
	sc.in.forms[id] = submit
}

// ClaimForm notes the form the instance's render shows under identity,
// reporting false when another form of the render has it.
func (sc *scope) ClaimForm(identity string, form uintptr) bool {
	sc.in.effects++
	if sc.push {
		return true
	}
	sc.in.private = true
	if sc.in.claimed == nil {
		sc.in.claimed = map[string]uintptr{}
	}
	if at, ok := sc.in.claimed[identity]; ok && at != form {
		return false
	}
	sc.in.claimed[identity] = form
	return true
}

// Handler registers a handler of the instance's render and returns its id.
// Inside a key it is named by the key ("c1:row-42:0": the keys around it and
// its number under them, see keyedHandler), so that inserting an item leaves
// the ids of the others, and an id sent as a patch arrives names the same
// item or nothing. Elsewhere it is its number among the render's handlers
// outside any key ("c1:7").
func (sc *scope) Handler(_ context.Context, fn any) string {
	if sc.in.s.frag != nil {
		sc.in.s.refuseShared("an event handler")
		return ""
	}
	if sc.push {
		sc.in.effects++
		return sc.in.pushHandler(fn)
	}
	if sc.path != "" {
		return sc.in.keyedHandler(sc, fn)
	}
	sc.in.handlers = append(sc.in.handlers, fn)
	return sc.in.id + ":" + strconv.Itoa(len(sc.in.handlers)-1)
}

// maxPushes is how many pushed commands' handlers an instance keeps.
const maxPushes = 64

// pushHandler registers fn, the handler of a Push step in a command the
// instance pushed (ui.Live.PushJS), and returns its id: "c1:0p", its
// number among the instance's pushes. Unlike its render's handlers, which
// each render numbers afresh, it stays until maxPushes later pushes have
// replaced it, so that a render between the push and the event it sends —
// the join's after an HTTP render, another component's event, a message —
// leaves it working, and its id never names another handler.
func (in *instance) pushHandler(fn any) string {
	if in.pushes == nil {
		in.pushes = map[string]any{}
	}
	n := strconv.Itoa(in.pushSeq) + "p"
	in.pushSeq++
	in.pushes[n] = fn
	in.pushIDs = append(in.pushIDs, n)
	if len(in.pushIDs) > maxPushes {
		delete(in.pushes, in.pushIDs[0])
		in.pushIDs = slices.Delete(in.pushIDs, 0, 1)
	}
	return in.id + ":" + n
}

// StateKey names a state the instance renders: its id, the state's site,
// and how many of the site's states it rendered before in this render.
func (sc *scope) StateKey(_ context.Context, site string) string {
	sc.in.effects++
	occ := "\x00state " + site
	return sc.in.id + ":" + site + ":" + strconv.Itoa(sc.in.occur(occ))
}

// AutoID names a ui.AutoID the instance renders (ui.NewAutoID): its id,
// the keys around the tag, the tag's site and how many of the site's ids it
// rendered before under those keys in this render — the place of the tag, as
// an instance's is (place), never a count of the page's ids. Like a state's
// key it is an effect, so a ui.Guard never keeps the part rendering it: a
// later id of the same site would take its number.
func (sc *scope) AutoID(_ context.Context, site string) string {
	sc.in.effects++
	occ := "\x00id " + sc.keys + site
	n := sc.in.occur(occ)
	id := "vk-" + strings.ReplaceAll(sc.in.id, ".", "_") + "-" + site
	if sc.keys != "" {
		id += "-" + keysHash(sc.keys)
	}
	return id + "-" + strconv.Itoa(n)
}

// LazyKey names a lazy region the instance renders: the keys around it and
// how many it rendered before under them in this render.
func (sc *scope) LazyKey(context.Context) string {
	sc.in.effects++
	sc.in.private = true
	occ := "\x00lazy " + sc.keys
	return sc.keys + strconv.Itoa(sc.in.occur(occ))
}

// LazyShown reports whether the browser showed the region key names.
func (sc *scope) LazyShown(key string) bool {
	sc.in.effects++
	return sc.in.lazy[key]
}

// ShowLazy notes that the browser showed the region key names: its content
// renders from now on.
func (sc *scope) ShowLazy(key string) {
	sc.in.effects++
	if sc.in.lazy == nil {
		sc.in.lazy = map[string]bool{}
	}
	sc.in.lazy[key] = true
}

func (sc *scope) Keyed(ctx context.Context, key any) context.Context {
	in := &scope{in: sc.in, keys: sc.keys + keyText(key) + "/", push: sc.push, path: sc.path, n: sc.n}
	if key != nil { // no key the morph would see: its handlers stay where they are
		in.path, in.n = keyPath(sc.in, sc.path, key), new(int)
	}
	return ui.WithLiveHost(ctx, in)
}

func keyText(k any) string { return ui.KeyText(k) }

// Component renders a stateful component's tag: the instance at its place, or
// a new one, mounted, with the tag's props; its HTML is a marker the
// session replaces.
func (sc *scope) Component(ctx context.Context, n *ui.ComponentNode, w io.Writer) error {
	if sc.sharedTag(n) {
		sh, err := sc.sharedFragment(n)
		if err != nil {
			return err
		}
		if sc.in.s.trees {
			_, err = io.WriteString(w, marker(sh.RootID()))
		} else {
			_, err = io.WriteString(w, sh.HTML())
		}
		return err
	}
	in, err := sc.place(n)
	if in == nil || err != nil {
		return err
	}
	_, err = io.WriteString(w, marker(in.id))
	return err
}

// ComponentRef renders a stateful component's tag in a render tree: its
// instance's id.
func (sc *scope) ComponentRef(ctx context.Context, n *ui.ComponentNode) (string, error) {
	if sc.sharedTag(n) {
		sh, err := sc.sharedFragment(n)
		if err != nil {
			return "", err
		}
		return sh.RootID(), nil
	}
	in, err := sc.place(n)
	if in == nil || err != nil {
		return "", err
	}
	return in.id, nil
}

// place finds (or mounts) the instance at a tag's place, sets its props and
// renders it, unless Assign tracking says its output can't have changed.
func (sc *scope) place(n *ui.ComponentNode) (*instance, error) {
	sc.in.effects++
	if n.Props == nil {
		return nil, nil
	}
	s, parent := sc.in.s, sc.in
	// The place key is looked up with a reused buffer: a wide page builds
	// one per child per render, and the string lives on only for a child
	// that is new (vuka-lang/ui#136). Renders are single-goroutine per
	// session, and the buffer is done with before the child's own render.
	buf := append(s.placeBuf[:0], sc.keys...)
	buf = append(buf, n.Site...)
	buf = append(buf, '#')
	if n.Key != nil {
		buf = append(buf, 'k')
		buf = append(buf, keyText(n.Key)...)
	} else {
		prefix := string(buf)
		buf = strconv.AppendInt(buf, int64(parent.occur(prefix)), 10)
	}
	s.placeBuf = buf
	place := "" // materialized when a path keeps it
	placed := func() string {
		if place == "" {
			place = string(buf)
		}
		return place
	}
	typ := reflect.TypeOf(n.Props)
	in := parent.children[string(buf)]
	var prev *instance
	msg, upd := s.updates[n.Props]
	if upd {
		delete(s.updates, n.Props)
		if in != nil && in.typ == typ && in.seen != s.pass && !takesURL(in.comp, msg) {
			// a navigation keeps an instance only for an Update to take
			// the new URL; this one mounts again, for Mount to see it
			unmount(in)
			delete(s.byID, in.id)
			prev, in = in, nil
		}
	}
	if s.from != nil && in != nil && in.typ == typ {
		// kept: the instances below it may come from its ahead copy
		s.from.mirror(parent, placed(), in)
	}
	same := false
	switch {
	case in != nil && in.seen == s.pass && in.typ == typ:
		return nil, fmt.Errorf("live: two <%s> in one place share the key %v", tagName(n.Props), n.Key)
	case in == nil || in.typ != typ:
		at := parent.at + "/" + placed()
		if a := s.from.take(parent, place, typ); a != nil {
			// mounted ahead (NavigateFrom): it takes its tag's props as a
			// kept instance does, and renders whole, as a new one does
			in = a
			in.at = at
			parent.child(place, in)
			s.byID[in.id] = in
			in.takeProps(n, s.adopting)
			break
		}
		if rec := s.woke(at, typ); rec != nil {
			// the page was put to sleep with this component here: it has
			// its state, and its id, and doesn't mount again
			var err error
			if in, err = s.restore(rec, n, at); err != nil {
				return nil, err
			}
			parent.child(place, in)
			s.byID[in.id] = in
			break
		}
		s.next++
		if err := ui.CheckStateful(n.Props); err != nil {
			return nil, err
		}
		in = &instance{s: s, id: s.idp + "c" + strconv.Itoa(s.next), typ: typ, comp: ui.CopyLive(n.Props), fresh: true, at: at}
		_, in.scoper = in.comp.(KeyScoper)
		ui.FillAutoIDs(in.comp, in.id)
		ui.AttachLive(in.comp, in)
		in.trackMethods(n.Props)
		s.fillURL(in, n)
		if err := mount(s.ctx, in.comp); err != nil {
			return nil, err
		}
		if prev == nil {
			prev = s.prior[at]
		}
		if prev != nil && prev.typ == typ {
			ui.CarryLoads(in.comp, prev.comp)
		}
		parent.child(place, in)
		s.byID[in.id] = in
	case n.Routed:
		// A routed page: its exported fields are its own, set from the URL
		// at mount. Only a new tag, a patch's, sets the fields its URL
		// binds; the patch's Update takes the new URL too. A page backed
		// by its island always renders: what it sends its component
		// includes more than its fields.
		same = n.Props == in.src && (in.shown == nil || sameProps(in.comp, in.shown)) && !ui.IsIsland(typ)
		if n.Props != in.src && !s.adopting {
			setFields(in.comp, n.Props, n.URL)
		}
		if upd {
			s.uerr = errors.Join(s.uerr, s.updateURL(in, n, msg))
			same = false
		}
	case ui.IsIsland(typ):
		// A page backed by its island: its exported fields are its own —
		// the props it sends its component — set from the URL at mount, not
		// by the page's render. A patch's Update takes the new URL.
		if upd {
			s.uerr = errors.Join(s.uerr, s.updateURL(in, n, msg))
		}
	default:
		if pt, ok := in.comp.(PropTaker); ok {
			changed := pt.TakeProps(n.Props)
			same = !changed && !in.called.Load()
			if pu, ok := in.comp.(PropsUpdater); ok && changed {
				s.uerr = errors.Join(s.uerr, pu.UpdateProps(s.ctx))
			}
		} else {
			same = sameProps(in.comp, n.Props) && !in.called.Load()
			copyProps(in.comp, n.Props)
			ui.FillAutoIDs(in.comp, in.id)
			in.trackMethods(n.Props)
		}
		if upd {
			s.uerr = errors.Join(s.uerr, s.updateURL(in, n, msg))
			same = false
		}
	}
	if !in.fresh && s.fillURL(in, n) {
		same = false
	}
	in.key, in.src, in.routed = n.Key, n.Props, n.Routed
	if in.routed && len(planOf(typ).props) > 0 {
		in.shown = ui.CopyLive(in.comp) // no copy of a component with no props to compare
	}
	parent.kids = append(parent.kids, in)
	return in, s.visit(in, same)
}

// takesURL reports whether c takes a patch's message: its URLUpdater's
// answer, else whether an Update method of its takes msg.
func takesURL(c ui.Stateful, msg any) bool {
	if u, ok := c.(URLUpdater); ok {
		return u.TakesURL(msg)
	}
	return takesUpdate(c, msg)
}

// updateURL gives the kept instance in a patch's message: a URLUpdater
// its URL state filled from the new URL first, then UpdateURL; any other
// component the Update method msg reaches.
func (s *Session) updateURL(in *instance, n *ui.ComponentNode, msg any) (err error) {
	u, ok := in.comp.(URLUpdater)
	if !ok {
		_, err := callUpdate(s.ctx, in.comp, msg)
		return err
	}
	defer func() {
		if r := recover(); r != nil {
			err = panicError(r, "live: %T's UpdateURL panicked: %v", in.comp)
		}
	}()
	s.fillURL(in, n)
	return u.UpdateURL(s.ctx, msg)
}

func marker(id string) string { return "\x00vk:" + id + "\x00" }

// RefMarker is the marker an instance's reference is in a tree's HTML (ui.RefMarker).
func (sc *scope) RefMarker(id string) string { return marker(id) }

// copyProps sets the exported fields of to from from: a parent's render sets
// every prop again, but a form (ui.IsFormField), which is the instance's
// own: what the visitor typed in it, its errors; and a deferred field
// (ui.IsDeferred), which its loader sets.
func copyProps(to, from ui.Stateful) {
	dst, src := reflect.ValueOf(to).Elem(), reflect.ValueOf(from).Elem()
	for _, pf := range planOf(reflect.TypeOf(to)).props {
		dst.Field(pf.i).Set(src.Field(pf.i))
	}
}

// setFields sets the fields of to named names from from.
func setFields(to, from ui.Stateful, names []string) {
	dst, src := reflect.ValueOf(to).Elem(), reflect.ValueOf(from).Elem()
	for _, n := range names {
		if f := dst.FieldByName(n); f.CanSet() {
			f.Set(src.FieldByName(n))
		}
	}
}

func (s *Session) renderAll() error {
	if s.closed {
		return errors.New("live: the session is closed")
	}
	adopting := s.adopting
	s.untrim()
	s.undiffed = s.trees
	s.pass++
	s.inPass.Store(true)
	defer s.inPass.Store(false)
	s.again = false
	if err := s.renderInst(s.root); err != nil {
		return err
	}
	if s.again {
		// A key's duplicates changed: what they rendered named handlers an
		// event under way may still name for another item (keyDups).
		s.again, s.redo, s.adopting = false, true, adopting
		s.pass++
		err := s.renderInst(s.root)
		s.redo = false
		if err != nil {
			return err
		}
	}
	s.sweep()
	if s.dropOrphans() {
		// a component opened Into a region whose instance this render
		// unmounted goes with it, in this render
		s.pass++
		if err := s.renderInst(s.root); err != nil {
			return err
		}
		s.sweep()
	}
	if s.frag != nil {
		return s.checkFragment()
	}
	return nil
}

// sweep unmounts the instances the pass didn't render.
func (s *Session) sweep() {
	for id, in := range s.byID {
		if in.seen != s.pass {
			unmount(in)
			delete(s.byID, id)
		}
	}
	for _, in := range s.byID {
		for place, c := range in.children {
			if c.seen != s.pass {
				delete(in.children, place)
			}
		}
	}
}

// visit renders an instance, or keeps its last render when its state is all
// Assigns, none changed, and its props are the same (same).
func (s *Session) visit(in *instance, same bool) error {
	set := in.set
	in.set = false
	if same && !in.fresh && !set && !in.contextual && !s.redo && !s.varsMoved(in) {
		if tracked, changed := ui.TrackedState(in.comp); tracked && !changed {
			if s.verify {
				return s.verifySkip(in)
			}
			return s.keep(in)
		}
	}
	return s.renderInst(in)
}

// varsMoved reports whether a template variable the instance's last render
// read has another version now: what the variable's processor read changed
// (the URL, the signed-in identity, its permissions), and so may what the
// render showed.
func (s *Session) varsMoved(in *instance) bool {
	if len(in.vars) == 0 {
		return false
	}
	src := ui.VarSourceOf(s.ctx)
	if src == nil {
		return true
	}
	for name, ver := range in.vars {
		if src.VarVersion(s.ctx, name) != ver {
			return true
		}
	}
	return false
}

// keep keeps an instance's last render and visits the instances it rendered,
// whose props it would have set the same.
func (s *Session) keep(in *instance) error {
	in.seen, in.rendered, in.changed = s.pass, false, false
	for _, k := range in.kids {
		if err := s.visit(k, true); err != nil {
			return err
		}
	}
	return nil
}

// verifySkip renders an instance keep would have kept, and fails if its
// output differs from the last.
func (s *Session) verifySkip(in *instance) error {
	own, tree := in.own, in.tree
	if s.nodes != nil {
		retainTree(tree)
		defer s.nodes.release(tree)
	}
	if err := s.renderInst(in); err != nil {
		return err
	}
	if s.trees && !sameTree(tree, in.tree) || !s.trees && own != in.own {
		return fmt.Errorf("live: %s (%s) renders differently though its Assigns and props didn't change: does Render read a field that isn't an Assign or a prop? (VUKA_LIVE_VERIFY)", in.typ.Elem().Name(), in.id)
	}
	return nil
}

func (s *Session) renderInst(in *instance) (err error) {
	defer ui.Catch(&err) // a (T, error) call in its markup failing
	in.seen, in.rendered, in.idn, in.private = s.pass, true, 0, false
	in.handlers, in.kids, in.occ = in.handlers[:0], in.kids[:0], nil
	in.shared = in.shared[:0]
	in.renders++
	in.keyLog = in.keyLog[:0]
	clear(in.guardN)
	clear(in.kept)
	in.kept = in.kept[:0]
	in.called.Store(false)
	clear(in.keyed)
	in.dups.begin()
	defer in.dups.end(s)
	clear(in.forms)
	clear(in.claimed)
	clear(in.acts)
	ctx := ui.WithLiveHost(s.pageCtx(), &scope{in: in})
	if in.tables == nil {
		ctx, in.tables = ui.WithTableUse(ctx)
	} else {
		ctx = in.tables.Reuse(ctx)
	}
	in.contextual = false
	clear(in.vars)
	var node ui.Node
	if in.comp == nil {
		// An adopted page's new tags are its URL's again: what its hooks set
		// from the URL stays.
		defer func() { s.adopting = false }()
		node = s.render(ctx)
		if len(s.calls) > 0 {
			node = ui.Fragment(append([]ui.Node{node}, s.overlays()...)...)
		}
	} else {
		n := ui.ResolveContext(ctx, in.comp.Render())
		if c := in.call; c != nil {
			n = ui.ResolveContext(ctx, ui.CallView(c.key, n, func() { s.dropCall(c.key) }, nil, c.opts...))
		}
		node = rooted(n, in.id, in.key)
	}
	if in.comp != nil {
		defer ui.SettleState(in.comp)
		if s.verify && ui.HasStreams(in.comp) {
			defer func() {
				if err == nil {
					err = ui.CheckStreams(in.comp)
				}
			}()
		}
	}
	if s.trees && !s.whole {
		t, err := ui.BuildTree(ctx, node, s.verify)
		if err != nil {
			return err
		}
		s.stableTreeIDs(in, t)
		in.setTree(in.splitMarkers(t))
		in.own = "" // an adopted session's HTML render is the tree's now
		return nil
	}
	var b strings.Builder
	if node != nil {
		if err := node.Render(ctx, &b); err != nil {
			return err
		}
	}
	own := s.stableIDs(in, b.String())
	if s.trees {
		in.setTree(in.splitMarkers(ui.OpaqueTree(own)))
		return nil
	}
	in.changed = in.changed || in.fresh || own != in.own // changed stays until settle: renderAll may render twice
	in.own = own
	return nil
}

// rooted is a component's output with its id, and its tag's key, on the root
// element, or on a <vk-c> around it when it isn't one element.
func rooted(n ui.Node, id string, key any) ui.Node {
	attrs := []ui.Attr{{Name: "data-vk-id", Value: id}}
	if key != nil {
		attrs = append(attrs, ui.Attr{Name: "data-vk-key", Value: fmt.Sprint(key)})
	}
	if r, ok := ui.RootAttrs(n, attrs...); ok {
		return r
	}
	fp, shape := vkcFP, "Eds(h)"
	if key != nil {
		fp, shape = vkcKeyedFP, "Edds(h)"
	}
	return ui.F(fp, shape, ui.El("vk-c", append(attrs, ui.Attr{Name: "style", Value: "display:contents"}), n))
}

// The fingerprints of the <vk-c> frames rooted puts around a component's
// output: a frame like JSX's, so what it holds (a templ component, a
// fragment) is a frame of the tree too.
const (
	vkcFP      uint64 = 0x766b2d6300000001
	vkcKeyedFP uint64 = 0x766b2d6300000002
)

// html is an instance's HTML with its children's in place of their markers.
func (in *instance) html() string {
	if !strings.Contains(in.own, "\x00vk:") {
		return in.own
	}
	var b strings.Builder
	rest := in.own
	for {
		i := strings.Index(rest, "\x00vk:")
		if i < 0 {
			b.WriteString(rest)
			return b.String()
		}
		b.WriteString(rest[:i])
		rest = rest[i+4:]
		j := strings.IndexByte(rest, 0)
		if j < 0 {
			b.WriteString(rest)
			return b.String()
		}
		if c := in.s.byID[rest[:j]]; c != nil && c != in {
			b.WriteString(c.html())
		} else if sh := in.sharedOf(rest[:j]); sh != nil {
			b.WriteString(sh.HTML())
		}
		rest = rest[j+1:]
	}
}

// patch renders the page again and collects the outermost changed instances.
func (s *Session) patch() (Patch, error) {
	s.applyReloads()
	if err := s.renderAll(); err != nil {
		s.afterRender = nil
		return Patch{}, err
	}
	for _, f := range s.afterRender {
		f()
	}
	s.afterRender = nil
	if s.urlDropped {
		// The links and fields the render built read the address with the
		// parameters of components it then stopped rendering; render again
		// with the address finishURL left.
		s.urlDropped = false
		if err := s.renderAll(); err != nil {
			return Patch{}, err
		}
	}
	js, err := s.pushed()
	if err != nil {
		return Patch{}, err
	}
	p := Patch{JS: js}
	s.streamChecks()
	if s.trees {
		if p.Trees, err = s.treeUpdates(); err != nil {
			return Patch{}, err
		}
		s.flushTemps()
		s.settle()
		p.Streams = s.flushStreams()
		return p, nil
	}
	var walk func(in *instance)
	walk = func(in *instance) {
		if in.changed {
			p.Updates = append(p.Updates, Update{in.id, in.html()})
			return
		}
		for _, c := range in.kids {
			walk(c)
		}
	}
	walk(s.root)
	s.settle()
	p.Streams = s.flushStreams()
	return p, nil
}

func (s *Session) settle() {
	for _, in := range s.byID {
		in.changed, in.fresh, in.rendered = false, false, false
	}
}

// order is the instances in render order, the page first. An event walks
// it several times (beginURL, the tree updates, a broadcast's batch), so
// the slice is reused until a render changes the kids (vuka-lang/ui#136).
func (s *Session) order() []*instance {
	if s.ord != nil && s.ordPass == s.pass && !s.inPass.Load() {
		return s.ord
	}
	out := s.ord[:0]
	var walk func(in *instance)
	walk = func(in *instance) {
		out = append(out, in)
		for _, c := range in.kids {
			walk(c)
		}
	}
	walk(s.root)
	if !s.inPass.Load() {
		s.ord, s.ordPass = out, s.pass
	}
	return out
}

func unmount(in *instance) {
	in.s.ord = nil // the walk is stale (order)
	in.dropTrees()
	if u, ok := in.comp.(interface{ Unmount() }); ok {
		u.Unmount()
	}
}

// tagName names a component's tag in a message: its TagName when it has
// one, else its type's.
func tagName(c ui.Stateful) string {
	if t, ok := c.(interface{ TagName() string }); ok {
		return t.TagName()
	}
	return reflect.TypeOf(c).Elem().Name()
}
