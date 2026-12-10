package ui

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// Host reads (ui.JS.Options in a host build): a read of an event of a
// host's component over HTTP, as a Go page's Options reads a registered
// method. The step carries the component's and the event's names, signed
// for the page's scope with the app's form key as a Go method's reference
// is, so a page can only read the events its own markup names.

const hostRefPrefix = "h~"

// HostPushRef is the reference of a read of component's event as a page
// rendered under ctx carries it ("m" of a push step).
func HostPushRef(ctx context.Context, component, event string) string {
	id := hostRefPrefix + base64.RawURLEncoding.EncodeToString([]byte(component+"\x00"+event)) + ".r"
	return id + "." + pushMAC(formKeyOf(ctx), pushScope(ctx), id)
}

// IsHostPushRef reports whether ref is a host read's reference
// (HostPushRef), which ParseHostPushCall reads and ParsePushCall doesn't.
func IsHostPushRef(ref string) bool { return strings.HasPrefix(ref, hostRefPrefix) }

// HostPushCall is a host read a page sent: the component, its event and
// the arguments the step read.
type HostPushCall struct {
	Component, Event string
	Args             []json.RawMessage
}

// ParseHostPushCall reads a host read sent to a page: ref as HostPushRef
// wrote it, signed with ctx's form key for the page's scope (ErrPushRef
// otherwise), and args, the JSON array of its arguments.
func ParseHostPushCall(ctx context.Context, ref, args string) (*HostPushCall, error) {
	i := strings.LastIndexByte(ref, '.')
	if !IsHostPushRef(ref) || i < 0 {
		return nil, ErrPushRef
	}
	id, sig := ref[:i], ref[i+1:]
	if !hmac.Equal([]byte(sig), []byte(pushMAC(formKeyOf(ctx), pushScope(ctx), id))) {
		return nil, ErrPushRef
	}
	enc, ok := strings.CutSuffix(strings.TrimPrefix(id, hostRefPrefix), ".r")
	if !ok {
		return nil, ErrPushRef
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return nil, ErrPushRef
	}
	comp, ev, ok := strings.Cut(string(raw), "\x00")
	if !ok || comp == "" || ev == "" {
		return nil, ErrPushRef
	}
	c := &HostPushCall{Component: comp, Event: ev}
	if args != "" {
		if err := json.Unmarshal([]byte(args), &c.Args); err != nil {
			return nil, badPushCall("the call's arguments aren't a JSON array")
		}
	}
	return c, nil
}
