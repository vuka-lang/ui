package host

import (
	"context"
	"fmt"
)

// HostBridge is the engine's half of host protocol v0 (vuka-lang/vuka
// docs/design/host-engine.md, "Host protocol v0"): the calls the engine
// makes of a host, one method per engine → host method. A host component
// makes them; the protocol client (a unix socket speaking framed JSON, in
// vuka-lang/web) implements it, and tests implement it in memory.
//
// State is a JSON object. The engine holds it per instance, passes the
// current copy with every call and takes the full new state back; a host
// holds nothing between calls. A bridge must not modify the state it is
// given (it is the engine's until the call returns a new one) and may be
// called from several goroutines at once, for different instances.
//
// The request and result types marshal as the protocol's params and
// results. An error a method returns is the protocol's err frame: an
// *Error (its code and message), or any error, whose text stands for the
// message.
type HostBridge interface {
	// Mount mounts an instance: its state is what the page's URL bound
	// (the manifest's url fields), and the host returns the state the
	// instance starts with and the topics it subscribes to. An error is
	// the page's error response.
	Mount(ctx context.Context, req MountRequest) (MountResult, error)
	// Event runs a handler: the event's name and arguments with the
	// current state, the host returning the new state. An error is the
	// engine's error reply to the event, and the instance keeps its state.
	Event(ctx context.Context, req EventRequest) (StateResult, error)
	// Info delivers a message published on a topic the instance
	// subscribes to, the host returning the new state. The instances of
	// a keyed component (the manifest's key) holding one state in one
	// shared broadcast group take one call's result
	// (live.Session.InfoBatchShared): the host is asked once, with the
	// session of the first of them, and its answer is a function of the
	// state and the message alone, as a host holds nothing between calls.
	Info(ctx context.Context, req InfoRequest) (StateResult, error)
	// Unmount tells the host the instance is gone (its page closed or
	// navigated away). It is called with the session locked: a bridge
	// should not wait on the host's reply long.
	Unmount(ctx context.Context, req UnmountRequest) error
}

// Revision is what the engine says of the state it sends a call, so a host
// that kept the instance since its last answer needn't read the state again.
// Rev is the revision the host gave the state it last returned (its result's
// Rev), sent while the engine still holds exactly that state but for Wrote,
// the fields the engine wrote itself since (a bound field, a URL's). 0: the
// host has none to trust, and reads the state sent. A request with a
// revision is one whose result may be a delta (StateResult.Changed).
type Revision struct {
	Rev   uint64   `json:"rev,omitempty"`
	Wrote []string `json:"wrote,omitempty"`
	// Kept is what the host handed back as its result's Kept: the engine
	// keeps it on the instance's own record and sends it with the next call, so
	// an in-process host needs no table of its own. Never on the wire.
	Kept any `json:"-"`
}

// MountRequest is mount's params.
type MountRequest struct {
	Component string         `json:"component"`
	Session   string         `json:"session"`
	URL       string         `json:"url"`
	State     map[string]any `json:"state"`
	Visitor   *Visitor       `json:"visitor,omitempty"` // the "session" capability
	// Base is the mount prefix of the request the call is made for
	// (routes.go): what a link the host writes carries, as web.Route's
	// does in a Go handler. "" at the root or without a request.
	Base string `json:"base,omitempty"`
	// Signals are the values of the signals its parent handed the
	// instance (signalprop.go) that have been written, by prop; the
	// others start at their initial values. The "signals" cap.
	Signals map[string]any `json:"signals,omitempty"`
}

// MountResult is mount's result.
type MountResult struct {
	State     map[string]any `json:"state"`
	Subscribe []string       `json:"subscribe,omitempty"`
	Session   *SessionWrite  `json:"session,omitempty"` // the "session" capability

	// Flash are messages for the visitor, added as web.Flash adds them
	// (messages.go).
	Flash []Flash `json:"flash,omitempty"`
	// Errors and Old are what a form the visitor submitted left behind, for
	// the page a redirect brought them to (formerrors.go): the field errors
	// as an event's result gives them, and the input the visitor typed, by
	// control name. The engine shows them on the page's forms.
	Errors map[string][]string `json:"errors,omitempty"`
	Old    map[string]any      `json:"old,omitempty"`
	// Streams, Track and Untrack are as a StateResult's.
	Streams map[string][]StreamOp `json:"streams,omitempty"`
	Track   []Track               `json:"track,omitempty"`
	Untrack []string              `json:"untrack,omitempty"`

	// Rev is the revision the host gives the state: the engine sends it
	// back with its next call while it holds that state (Revision). Owned:
	// an in-process host's, which gives the engine values it holds no
	// other copy of, in the canonical JSON types, for the engine to keep
	// without copying them.
	Rev uint64 `json:"rev,omitempty"`
	// Kept is what the host keeps for the instance between calls (see
	// Revision.Kept); the engine drops it when the page is idle or asleep.
	Kept  any  `json:"-"`
	Owned bool `json:"-"`
	// Signals are as a StateResult's: signals the mount sets.
	Signals map[string]any `json:"signals,omitempty"`
}

// EventRequest is event's params. Args are the event's arguments as JSON
// values: a send's resolved args, or a submit's form as one object.
type EventRequest struct {
	Revision
	Component string         `json:"component"`
	Session   string         `json:"session"`
	State     map[string]any `json:"state"`
	Event     string         `json:"event"`
	Args      []any          `json:"args"`
	Visitor   *Visitor       `json:"visitor,omitempty"` // the "session" capability
	// Uploads are the completed files of the component's upload fields,
	// by field, which the host reads with read_upload while the event
	// runs (upload.go); absent when it holds none.
	Uploads map[string][]UploadEntry `json:"uploads,omitempty"`
	// Base is the mount prefix of the request the call is made for
	// (routes.go): what a link the host writes carries, as web.Route's
	// does in a Go handler. "" at the root or without a request.
	Base string `json:"base,omitempty"`
	// Signals are the values of the component's synced signals the
	// browser or the host has written (signalsync.go), by field; one
	// absent holds its initial value. The "signals" cap.
	Signals map[string]any `json:"signals,omitempty"`
}

// UpdateBridge is a bridge whose host takes the update call: a
// navigation to another URL of the route an instance's page is on (a
// patch: other path parameters, another query) keeps the instance, its
// URL-bound fields bound again from the new URL into its state as at
// mount, and the host adjusts that state, as a Go page's Update takes
// the new URL. A host component whose bridge isn't one mounts again
// instead, as protocol v0 has it: what registers the app decides, by the
// bridge it passes, whether the host takes update (ready's caps, in a
// serving engine).
type UpdateBridge interface {
	HostBridge
	// Update gives an instance its new URL: its state, URL fields bound
	// from it already, the host returning the new state (and, when it
	// changed, its topics). An error fails the navigation, and the page
	// loads the URL afresh.
	Update(ctx context.Context, req UpdateRequest) (StateResult, error)
}

// UpdateRequest is update's params: the URL the instance's page moved
// to and the path parameters its route takes from it.
type UpdateRequest struct {
	Revision
	Component string            `json:"component"`
	Session   string            `json:"session"`
	State     map[string]any    `json:"state"`
	URL       string            `json:"url"`
	Params    map[string]string `json:"params"`
	Visitor   *Visitor          `json:"visitor,omitempty"` // the "session" capability
	// Base is the mount prefix of the request the call is made for
	// (routes.go): what a link the host writes carries, as web.Route's
	// does in a Go handler. "" at the root or without a request.
	Base string `json:"base,omitempty"`
	// Signals are as an EventRequest's.
	Signals map[string]any `json:"signals,omitempty"`
}

// InfoRequest is info's params. A presence diff on a topic the instance
// subscribes to (presence.go) is an info call too: Presence set, Data
// null.
type InfoRequest struct {
	Revision
	Component string         `json:"component"`
	Session   string         `json:"session"`
	State     map[string]any `json:"state"`
	Topic     string         `json:"topic"`
	Data      any            `json:"data"`
	Visitor   *Visitor       `json:"visitor,omitempty"` // the "session" capability
	Presence  *PresenceDiff  `json:"presence,omitempty"`
	// Base is the mount prefix of the request the call is made for
	// (routes.go): what a link the host writes carries, as web.Route's
	// does in a Go handler. "" at the root or without a request.
	Base string `json:"base,omitempty"`
	// Signals are as an EventRequest's.
	Signals map[string]any `json:"signals,omitempty"`
}

// StateResult is the result of event, info and update. Subscribe, when
// present (non-nil), replaces the topics the instance subscribes to:
// the engine subscribes it to those it didn't have and unsubscribes it
// from those it no longer lists, an empty list from every one. Absent
// (nil), the topics stay as they are, which is all a host that didn't
// declare the resubscribe capability may send.
//
// Streams are operations on the instance's streams (streams.go), by
// field, in the order they apply; Track and Untrack change the instance's
// presence on topics (presence.go). All three are optional, and none of
// them is state: the engine applies them once the state is accepted.
type StateResult struct {
	State map[string]any `json:"state"`
	// Changed, when present (non-nil), says State holds only the fields
	// whose value changed (a field it names but State lacks is absent now):
	// the rest keep the value they had. A host answers so only a call that
	// carried a revision.
	Changed []string `json:"changed,omitzero"`
	// Rev and Owned are as a MountResult's.
	Rev uint64 `json:"rev,omitempty"`
	// Kept is what the host keeps for the instance between calls (see
	// Revision.Kept); the engine drops it when the page is idle or asleep.
	Kept  any  `json:"-"`
	Owned bool `json:"-"`
	// Done, when set, is called once the engine has read State and no longer
	// holds it (an in-process host's, which pools the map): only for a result
	// that goes to one instance.
	Done func() `json:"-"`

	Subscribe []string              `json:"subscribe,omitzero"`
	Streams   map[string][]StreamOp `json:"streams,omitempty"`
	Track     []Track               `json:"track,omitempty"`
	Untrack   []string              `json:"untrack,omitempty"`
	// Session is the visitor's session's changes (SessionWrite): an
	// event's and an update's; an info's is refused.
	Session *SessionWrite `json:"session,omitempty"`
	// Refresh names template variables of the manifest whose processors
	// run again on their next read (context.go): the render after the
	// call shows their new values.
	Refresh []string `json:"refresh,omitempty"`
	// Reread names reads of the component (reads.go) the engine runs
	// again over the result's state before the render after the call: an
	// event that wrote what they read.
	Reread []string `json:"reread,omitempty"`
	// Errors are field errors an event's handler found (formerrors.go):
	// by the submitted field's name, "" for the form's own; only an
	// event submitting a form carries them. Absent (or empty), the
	// submit succeeded and its form's errors go.
	Errors map[string][]string `json:"errors,omitempty"`

	// Flash are messages for the visitor, added as web.Flash adds them
	// (messages.go).
	Flash []Flash `json:"flash,omitempty"`
	// Signals are the signals the host wrote, by field: the browser
	// takes each value with the reply, as a Go method's write of a
	// ui.State is (signalsync.go). The "signals" cap.
	Signals map[string]any `json:"signals,omitempty"`
	Pushes                 // the "push" cap's navigate, patch, js, events and result (push.go)
}

// UnmountRequest is unmount's params.
type UnmountRequest struct {
	Component string `json:"component"`
	Session   string `json:"session"`
	Kept      any    `json:"-"` // as Revision.Kept: the instance the host kept, to run its unmount on
}

// Error is a host's err frame: {"code", "message"}. Its message is what a
// visitor reads of a failed event (PublicMessage), as a Go handler's
// web.Error's is.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	if e.Code == "" {
		return "host: " + e.Message
	}
	return fmt.Sprintf("host: %s: %s", e.Code, e.Message)
}

// PublicMessage is the message the browser shows.
func (e *Error) PublicMessage() string { return e.Message }
