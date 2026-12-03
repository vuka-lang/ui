package host

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Error pages (vuka-lang/vuka docs/design/host-engine.md,
// "Clarifications"): what a Go app's web.ErrorPages is, for a host app.
// The manifest's "errors" declares templates the engine renders as the
// HTML page of an error — a path no route serves, a guard's refusal, a
// bad URL parameter, a failed mount:
//
//	"errors": [{"status": 404, "ir": <tree>}, {"ir": <tree>}]
//
// One for a status (400–599) answers that status; one without a status
// answers every other. Without one for the status the engine writes its
// built-in page. An error page's tree reads the error's state alone —
// status (the number), statusText (http.StatusText's) and message (what
// the visitor may read: in development a failure's own text, else the
// status text) — calls the manifest's templates, and binds no events: it
// renders once, over HTTP, in the engine's document, outside any layout.

// ErrorPage is an error page: Status, the status it answers (0: every
// status without a page of its own), and its IR.
type ErrorPage struct {
	Status int   `json:"status,omitempty"`
	IR     *Tree `json:"ir"`
}

// errorState is the fields an error page's tree reads.
var errorState = map[string]StateField{
	"status":     {Kind: KindInt},
	"statusText": {Kind: KindString},
	"message":    {Kind: KindString},
}

func decodeErrorPages(raws []json.RawMessage) ([]*ErrorPage, error) {
	var out []*ErrorPage
	for i, re := range raws {
		at := fmt.Sprintf("errors[%d]", i)
		var e struct {
			Status *int            `json:"status"`
			IR     json.RawMessage `json:"ir"`
		}
		if err := strict(re, &e); err != nil {
			return nil, fmt.Errorf("host: manifest: %s: %v", at, err)
		}
		p := &ErrorPage{}
		if e.Status != nil {
			if *e.Status < 400 || *e.Status > 599 {
				return nil, fmt.Errorf("host: manifest: %s: status %d: an error page answers 400–599 (leave status out for every other)", at, *e.Status)
			}
			p.Status = *e.Status
			at += fmt.Sprintf(" (%d)", p.Status)
		}
		if len(e.IR) == 0 || isNull(e.IR) {
			return nil, fmt.Errorf("host: manifest: %s: missing \"ir\"", at)
		}
		t, err := decodeTree(e.IR, at+".ir")
		if err != nil {
			return nil, fmt.Errorf("host: manifest: %v", err)
		}
		p.IR = t
		out = append(out, p)
	}
	return out, nil
}

// checkErrorPages checks the error pages: a status once, one page
// without, each tree reading only the error's state and binding no
// events.
func (m *Manifest) checkErrorPages(tpls map[string]*Template) error {
	m.errorUses = nil
	seen := map[int]bool{}
	for i, p := range m.Errors {
		at := fmt.Sprintf("errors[%d]", i)
		if p == nil {
			return fmt.Errorf("host: manifest: %s: null", at)
		}
		if p.Status != 0 && (p.Status < 400 || p.Status > 599) {
			return fmt.Errorf("host: manifest: %s: status %d: an error page answers 400–599 (0 for every other)", at, p.Status)
		}
		if p.Status != 0 {
			at += fmt.Sprintf(" (%d)", p.Status)
		}
		if seen[p.Status] {
			if p.Status == 0 {
				return fmt.Errorf("host: manifest: %s: a second error page without a status", at)
			}
			return fmt.Errorf("host: manifest: %s: a second error page for %d", at, p.Status)
		}
		seen[p.Status] = true
		if p.IR == nil {
			return fmt.Errorf("host: manifest: %s: missing \"ir\"", at)
		}
		u := newUses()
		m.errorUses = append(m.errorUses, u)
		if err := p.IR.compile(at+".ir", &scope{fields: errorState, events: map[string]bool{}, tpls: tpls, noVars: true, uses: u}); err != nil {
			return fmt.Errorf("host: manifest: %v", err)
		}
	}
	return nil
}

// ErrorPage is the HTML of the app's error page for status, rendered with
// message: the page declared for status, else the one without a status;
// ok is false when the manifest declares neither, or the page fails to
// render (the caller writes its own then).
func (a *App) ErrorPage(status int, message string) (html string, ok bool) {
	var page *ErrorPage
	for _, p := range a.Manifest.Errors {
		switch {
		case p.Status == status:
			page = p
		case p.Status == 0 && page == nil:
			page = p
		}
	}
	if page == nil {
		return "", false
	}
	st := map[string]any{"status": float64(status), "statusText": http.StatusText(status), "message": message}
	t, err := Render(page.IR, st, "")
	if err != nil {
		return "", false
	}
	var b strings.Builder
	t.HTML(&b, nil)
	return b.String(), true
}
