package host

// Sessions (vuka-lang/web#167, vuka-lang/vuka docs/design/host-engine.md,
// "Sessions and the visitor"): the engine owns the visitor's cookie and
// the server-side session it names; a host reads them in the visitor its
// calls carry and writes them through a result's session, never with a
// cookie of its own.

// Visitor is the browser a call is made for, as the engine knows it:
// the params' "visitor" of mount, event, info, update, guard and
// request, for a host that declared the "session" capability; absent
// otherwise.
type Visitor struct {
	// ID names the visitor's session: stable across their pages, tabs
	// and requests until the session is cycled or ends — not an
	// instance's session (the calls' "session"), and never the cookie's
	// value. "" when the browser keeps no cookie.
	ID string `json:"id"`
	// Values are the session's values, as results' session writes left
	// them; an empty object for none.
	Values map[string]any `json:"values"`
	// User is the signed-in identity (identity.go), when the host
	// declared the "identity" capability and the visitor is signed in;
	// null otherwise.
	User *User `json:"user"`
	// Call names the call being served, for the host's login_wait while
	// it runs: a request's, an event's and a mount's, under the
	// "identity" capability (identity.go).
	Call string `json:"call,omitempty"`
}

// SessionWrite is a result's "session": the changes the engine makes to
// the visitor's session once the call returns. Set replaces the values
// it names; Delete removes values; Cycle gives the session a new id and
// cookie, its values kept — what a sign-in does, so an id planted before
// it is worthless after. Cycle needs an HTTP response to set the cookie
// on: a request call's (an endpoint), or a mount's in the page's first
// render; over a live page's socket it is an error.
type SessionWrite struct {
	Set    map[string]any `json:"set,omitempty"`
	Delete []string       `json:"delete,omitempty"`
	Cycle  bool           `json:"cycle,omitempty"`

	// SignIn, SignOut and Login are the "identity" capability's
	// (identity.go): a sign-in (a cycle that also signs the session in),
	// a sign-out (the session ended, a new one begun) and a password
	// check's outcome for the login throttle.
	SignIn  *SignIn       `json:"sign_in,omitempty"`
	SignOut bool          `json:"sign_out,omitempty"`
	Login   *LoginAttempt `json:"login,omitempty"`
}

// Empty reports whether w changes nothing.
func (w *SessionWrite) Empty() bool {
	return w == nil || len(w.Set) == 0 && len(w.Delete) == 0 && !w.Cycle && w.SignIn == nil && !w.SignOut && w.Login == nil
}
