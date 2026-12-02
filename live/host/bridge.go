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
	// subscribes to, the host returning the new state.
	Info(ctx context.Context, req InfoRequest) (StateResult, error)
	// Unmount tells the host the instance is gone (its page closed or
	// navigated away). It is called with the session locked: a bridge
	// should not wait on the host's reply long.
	Unmount(ctx context.Context, req UnmountRequest) error
}

// MountRequest is mount's params.
type MountRequest struct {
	Component string         `json:"component"`
	Session   string         `json:"session"`
	URL       string         `json:"url"`
	State     map[string]any `json:"state"`
}

// MountResult is mount's result.
type MountResult struct {
	State     map[string]any `json:"state"`
	Subscribe []string       `json:"subscribe,omitempty"`
}

// EventRequest is event's params. Args are the event's arguments as JSON
// values: a send's resolved args, or a submit's form as one object.
type EventRequest struct {
	Component string         `json:"component"`
	Session   string         `json:"session"`
	State     map[string]any `json:"state"`
	Event     string         `json:"event"`
	Args      []any          `json:"args"`
}

// InfoRequest is info's params.
type InfoRequest struct {
	Component string         `json:"component"`
	Session   string         `json:"session"`
	State     map[string]any `json:"state"`
	Topic     string         `json:"topic"`
	Data      any            `json:"data"`
}

// StateResult is the result of event and info.
type StateResult struct {
	State map[string]any `json:"state"`
}

// UnmountRequest is unmount's params.
type UnmountRequest struct {
	Component string `json:"component"`
	Session   string `json:"session"`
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
