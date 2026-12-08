// Package hosttest is an in-memory host for tests of host components: a
// host.HostBridge whose components' behaviours are Go funcs over JSON
// state, recording every call the engine makes, with two ready-made
// apps — a counter and a broadcast feed — and their manifests.
package hosttest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/vuka-lang/ui/v2/live/host"
)

// Behavior is a component's handlers, as a host SDK runs them: each takes
// a copy of the state it may change and returns the new state.
type Behavior struct {
	// Mount returns the starting state and the topics to subscribe to;
	// nil keeps the state the URL bound and subscribes to nothing.
	Mount func(state map[string]any, url string) (map[string]any, []string, error)
	// Events by name; an event without one fails.
	Events map[string]func(state map[string]any, args []any) (map[string]any, error)
	// Info takes a topic's message; nil fails it.
	Info func(state map[string]any, topic string, data any) (map[string]any, error)
	// Update takes a new URL of the instance's route, its URL fields
	// bound already; nil passes the state through as the engine bound it.
	Update func(state map[string]any, url string, params map[string]string) (map[string]any, error)
	// Topics, when set, is the topics a state subscribes to, as an SDK
	// expands its subscribe templates: every result of event, info and
	// update lists them (the engine resubscribes when they changed).
	Topics func(state map[string]any) []string
	// Results by event name, asked before Events: a handler returning
	// its whole result — its pushes (host.Pushes) and value besides the
	// state.
	Results map[string]func(state map[string]any, args []any) (host.StateResult, error)
	// InfoResult, when set, is asked in place of Info: a whole result.
	InfoResult func(state map[string]any, topic string, data any) (host.StateResult, error)
	// Uploads are events that read the event's files (uploads.go), by
	// name, beside Events.
	Uploads map[string]func(state map[string]any, args []any, files Files) (map[string]any, error)
	// Choices answers the choices call: a form's field's choices, given
	// the form's values (hostforms.go).
	Choices func(state map[string]any, form, field string, values map[string]any) ([]host.FormChoice, error)
	// Clean answers the clean call: a form's check of a field (field ""
	// the form's own), given the form's values and whether the visitor is
	// still typing, as errors by field.
	Clean func(state map[string]any, form, field string, values map[string]any, live bool) (map[string][]string, error)
	// Feedback gives a mount the errors and old input a redirect left for
	// the page's forms (host.MountResult's Errors and Old).
	Feedback func(url string) (errors map[string][]string, old map[string]any)
	// MountSignals are the signals a mount writes.
	MountSignals map[string]any
}

// Call is one call the engine made.
type Call struct {
	Method    string // mount, event, info, update, unmount
	Component string
	Session   string
	URL       string
	State     map[string]any // as the engine passed it
	Event     string
	Args      []any
	Topic     string
	Data      any
	Params    map[string]string
	Uploads   map[string][]host.UploadEntry // an event's
	Signals   map[string]any                // the synced signals' values the call carried
}

// Fake is the in-memory host: a HostBridge running Behaviors by component
// name. It never keeps or changes the state it is given, as a host must
// not.
type Fake struct {
	Behaviors map[string]Behavior
	// ReadUpload is the engine's read_upload, which the Uploads events
	// read their files with: the app's Uploads().Read in memory, the call
	// over a socket.
	ReadUpload func(host.ReadUploadRequest) (host.ReadUploadResult, error)
	// CanFunc answers the can call: whether the visitor may do an ability to
	// a record (ctx.can(ability, record)); without it the host takes none.
	CanFunc func(ability string, record any) (bool, error)

	mu    sync.Mutex
	calls []Call
}

var _ host.UpdateBridge = (*Fake)(nil)

// NewFake is a host running the behaviors, by component name.
func NewFake(bs map[string]Behavior) *Fake { return &Fake{Behaviors: bs} }

// Calls is what the engine called so far, in order.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// CallsOf is the calls of one method.
func (f *Fake) CallsOf(method string) []Call {
	var out []Call
	for _, c := range f.Calls() {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// Reset forgets the calls so far.
func (f *Fake) Reset() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}

func (f *Fake) record(c Call) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
}

// copyState is a deep copy, the state a handler may change.
func copyState(st map[string]any) map[string]any {
	c, err := host.Canon(st)
	if err != nil || c == nil {
		return map[string]any{}
	}
	return c.(map[string]any)
}

func (f *Fake) behavior(name string) (Behavior, error) {
	b, ok := f.Behaviors[name]
	if !ok {
		return b, &host.Error{Code: "unknown_component", Message: fmt.Sprintf("no component %s", name)}
	}
	return b, nil
}

func (f *Fake) Mount(_ context.Context, req host.MountRequest) (host.MountResult, error) {
	f.record(Call{Method: "mount", Component: req.Component, Session: req.Session, URL: req.URL, State: copyState(req.State)})
	b, err := f.behavior(req.Component)
	if err != nil {
		return host.MountResult{}, err
	}
	st := copyState(req.State)
	if b.Mount == nil {
		res := host.MountResult{State: st, Signals: b.MountSignals}
		if b.Feedback != nil {
			res.Errors, res.Old = b.Feedback(req.URL)
		}
		return res, nil
	}
	st, topics, err := b.Mount(st, req.URL)
	if err != nil {
		return host.MountResult{}, &host.Error{Code: "mount_failed", Message: err.Error()}
	}
	res := host.MountResult{State: st, Subscribe: topics, Signals: b.MountSignals}
	if b.Feedback != nil {
		res.Errors, res.Old = b.Feedback(req.URL)
	}
	return res, nil
}

func (f *Fake) Event(_ context.Context, req host.EventRequest) (host.StateResult, error) {
	f.record(Call{Method: "event", Component: req.Component, Session: req.Session, State: copyState(req.State), Event: req.Event, Args: req.Args, Uploads: req.Uploads, Signals: req.Signals})
	b, err := f.behavior(req.Component)
	if err != nil {
		return host.StateResult{}, err
	}
	if r := b.Results[req.Event]; r != nil {
		res, err := r(copyState(req.State), req.Args)
		if err != nil {
			return host.StateResult{}, &host.Error{Code: "handler_failed", Message: err.Error()}
		}
		return res, nil
	}
	if uh := b.Uploads[req.Event]; uh != nil {
		st, err := uh(copyState(req.State), req.Args, Files{Entries: req.Uploads, read: f.ReadUpload})
		if err != nil {
			return host.StateResult{}, &host.Error{Code: "handler_failed", Message: err.Error()}
		}
		return f.result(b, st), nil
	}
	h := b.Events[req.Event]
	if h == nil {
		return host.StateResult{}, &host.Error{Code: "unknown_event", Message: "no handler " + req.Event}
	}
	st, err := h(copyState(req.State), req.Args)
	if inv, ok := err.(*Invalid); ok {
		return invalid(req.State, inv), nil
	}
	if err != nil {
		return host.StateResult{}, &host.Error{Code: "handler_failed", Message: err.Error()}
	}
	return f.result(b, st), nil
}

// result is a new state as the result of a call, with its topics when
// the behavior lists them.
func (f *Fake) result(b Behavior, st map[string]any) host.StateResult {
	r := host.StateResult{State: st}
	if b.Topics != nil {
		r.Subscribe = b.Topics(copyState(st))
		if r.Subscribe == nil {
			r.Subscribe = []string{}
		}
	}
	return r
}

func (f *Fake) Info(_ context.Context, req host.InfoRequest) (host.StateResult, error) {
	f.record(Call{Method: "info", Component: req.Component, Session: req.Session, State: copyState(req.State), Topic: req.Topic, Data: req.Data, Signals: req.Signals})
	b, err := f.behavior(req.Component)
	if err != nil {
		return host.StateResult{}, err
	}
	if b.InfoResult != nil {
		res, err := b.InfoResult(copyState(req.State), req.Topic, req.Data)
		if err != nil {
			return host.StateResult{}, &host.Error{Code: "handler_failed", Message: err.Error()}
		}
		return res, nil
	}
	if b.Info == nil {
		return host.StateResult{}, &host.Error{Code: "no_info", Message: req.Component + " takes no messages"}
	}
	st, err := b.Info(copyState(req.State), req.Topic, req.Data)
	if err != nil {
		return host.StateResult{}, &host.Error{Code: "handler_failed", Message: err.Error()}
	}
	return f.result(b, st), nil
}

func (f *Fake) Update(_ context.Context, req host.UpdateRequest) (host.StateResult, error) {
	f.record(Call{Method: "update", Component: req.Component, Session: req.Session, URL: req.URL, State: copyState(req.State), Params: maps.Clone(req.Params), Signals: req.Signals})
	b, err := f.behavior(req.Component)
	if err != nil {
		return host.StateResult{}, err
	}
	st := copyState(req.State)
	if b.Update != nil {
		if st, err = b.Update(st, req.URL, req.Params); err != nil {
			return host.StateResult{}, &host.Error{Code: "handler_failed", Message: err.Error()}
		}
	}
	return f.result(b, st), nil
}

// WithoutUpdate is b as a host of protocol v0 is: the calls of a
// HostBridge only, no update — the bridge of an app whose host doesn't
// take it, whose patches mount afresh.
func WithoutUpdate(b host.HostBridge) host.HostBridge { return v0{b} }

type v0 struct{ host.HostBridge }

func (f *Fake) Unmount(_ context.Context, req host.UnmountRequest) error {
	f.record(Call{Method: "unmount", Component: req.Component, Session: req.Session})
	return nil
}

// Num is a JSON number as an int (0 for anything else).
func Num(v any) int {
	f, _ := v.(float64)
	return int(f)
}
