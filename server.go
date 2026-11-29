package ui

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"strings"
)

// Server marks a package-level function a server function (vuka's
// docs/rfc/client-components.md §4.1): its body stays on the server, and
// the page's markup calls it from an event as a typed stub — the call is
// written as the function's own, checked by Go, and sent when the event
// fires, never while the page renders.
//
//	@ui.Server
//	func Rename(ctx context.Context, id int, name string, s *Store) error { … }
//
//	<input value={o.Name} onChange={Rename(ctx, o.ID, this.value)} />
//	<form method="post" action={Rename}>
//		<input name="id" type="hidden" value={o.ID} /><input name="name" /><button>Rename</button>
//	</form>
//
// Its parameters are a context.Context (first, optional), its inputs —
// numbers, strings, bools, time.Time or text a TextUnmarshaler reads, and
// one struct at most — and dependencies the app injects (pointers and
// interfaces). It returns what a Push's handler returns. The inputs travel
// as form data, each by its parameter's name and a struct's by its fields'
// form names, so a plain <form method="post" action={Rename}> calls it
// before any script runs; the runtime then posts the same fields itself.
//
// The call goes to the URL of the page that rendered it, signed for its
// route, so the page's guards and the app's middleware run first: a server
// function is guarded as the page calling it is.
type Server struct{}

// ServerField is the query parameter naming a plain form's server
// function: ServerAction's.
const ServerField = "_vk_server"

// RegisterServer makes fn, a package-level function marked @ui.Server, a
// server function; names are its inputs' parameter names, in order, as the
// form data carrying them names them (a struct's own name included: its
// fields come by theirs). Vuka's compiler calls it for each server
// function; an app doesn't.
func RegisterServer(fn any, names ...string) {
	v := reflect.ValueOf(fn)
	if v.Kind() != reflect.Func || v.IsNil() {
		panic(fmt.Sprintf("ui: RegisterServer takes a function, not %T", fn))
	}
	full := funcName(v)
	if last := full[strings.LastIndexByte(full, '/')+1:]; strings.Contains(last, ".func") || strings.Count(last, ".") != 1 {
		panic("ui: RegisterServer takes a package-level function, not " + full)
	}
	pm := &pushMethod{fn: v, server: true}
	pm.name = full[strings.LastIndexByte(full, '/')+1:]
	sum := sha256.Sum256([]byte("server\x00" + full))
	pm.id = base64.RawURLEncoding.EncodeToString(sum[:9])
	if err := pm.shape(v.Type(), 0); err != nil {
		panic(fmt.Errorf("ui: server function %s %w", pm.name, err))
	}
	if len(names) != len(pm.args) {
		panic(fmt.Sprintf("ui: RegisterServer(%s): %d names for its %d inputs", pm.name, len(names), len(pm.args)))
	}
	for i, t := range pm.args {
		if i != pm.form && t.Kind() != reflect.String && !scalarType(t) && t != timeType && !reflect.PointerTo(t).Implements(textUnmarshaler) {
			panic(fmt.Sprintf("ui: server function %s's %s input is a %s: a server function takes numbers, strings, bools, time.Time and one struct", pm.name, names[i], t))
		}
	}
	pm.names = names
	pushMethods.Lock()
	defer pushMethods.Unlock()
	pushMethods.byName[full] = pm
	pushMethods.byID[pm.id] = pm
}

// ServerAction is the action of a form posting to fn, a server function:
// the page's own URL, naming fn signed for the page's route. Vuka's
// compiler writes it for <form action={fn}>.
func ServerAction(fn any) Node { return serverAction{fn} }

type serverAction struct{ fn any }

func (a serverAction) Render(ctx context.Context, w io.Writer) error {
	pm := pushOf(a.fn)
	if pm == nil || !pm.server {
		return fmt.Errorf("ui: a form's action names %s, which isn't a server function (@ui.Server)", funcName(reflect.ValueOf(a.fn)))
	}
	_, err := io.WriteString(w, "?"+ServerField+"="+url.QueryEscape(pushRef(ctx, pm, false, 0)))
	return err
}

// IsServerRef reports whether ref, a Push step's reference, names a server
// function: its call's inputs are form data (ParseServerCall), not a JSON
// array.
func IsServerRef(ref string) bool {
	id, _, ok := strings.Cut(ref, ".")
	if !ok {
		return false
	}
	pushMethods.RLock()
	defer pushMethods.RUnlock()
	pm := pushMethods.byID[id]
	return pm != nil && pm.server
}

// ParseServerCall reads the call of a server function sent to a page: ref
// as ParsePushCall takes it, form the form data carrying its inputs — each
// by its parameter's name, a struct's by its fields' form names. A missing
// input is its type's zero.
func ParseServerCall(ctx context.Context, ref string, form url.Values) (*PushCall, error) {
	c, err := parsePushRef(ctx, ref)
	if err != nil {
		return nil, err
	}
	if !c.m.server || c.read {
		return nil, ErrPushRef
	}
	c.args = nil
	for i, name := range c.m.names {
		if i == c.m.form {
			continue
		}
		b, _ := json.Marshal(form.Get(name))
		c.args = append(c.args, b)
	}
	c.form = url.Values{}
	for k, vs := range form {
		if !strings.HasPrefix(k, "_vk_") {
			c.form[k] = vs
		}
	}
	return c, nil
}

// Server reports whether the call is a server function's, which has no
// receiver: Call takes the zero Value.
func (c *PushCall) Server() bool { return c.m.server }
