package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Endpoints (vuka-lang/vuka docs/design/host-engine.md, "Endpoints"): plain
// request/response routes a host serves beside its live pages — a JSON
// API, a CSV export, a webhook. The manifest declares them; the engine
// routes them, binds their path parameters, and makes one request call
// per hit; nothing renders, nothing is kept between calls.

// Endpoint is a route the host answers itself: Method (GET, POST, PUT,
// PATCH or DELETE) and Path, segments as a page route's, with Params
// giving path parameters a kind as a page's URL-bound fields have one
// (string when not listed). A path parameter that doesn't convert to its
// kind is a 404, as on a page.
type Endpoint struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Params map[string]Kind `json:"params,omitempty"`
	// Cache, when set on a GET endpoint, lets the engine keep its
	// response and answer hits without calling the host (cache.go).
	Cache *Cache `json:"cache,omitempty"`
	// Auth is what the endpoint needs of the visitor (identity.go); nil:
	// open to everyone.
	Auth *Gate `json:"auth,omitempty"`
	// Limit is the endpoint's rate limit (limit.go), checked before its
	// gate; nil: its API prefix's, else the app's.
	Limit *Limit `json:"limit,omitempty"`
	// Name is the endpoint's route name (routes.go): "" for the page's at
	// its path, else its path's, which the check sets it to.
	Name string `json:"name,omitempty"`

	pat pattern
}

// EndpointMethods are the methods an endpoint may declare. A GET endpoint
// answers HEAD too, its body dropped.
var EndpointMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

// MaxEndpointBody is the cap on an endpoint's request and response body,
// in bytes (the decoded bytes, whatever the body's kind): the engine
// answers a request over it 413 without calling the host, and refuses a
// host's response over it (500) — a response streamed (Response.Stream,
// the "stream" capability: stream.go) has no cap.
const MaxEndpointBody = 1 << 20

func (m *Manifest) checkEndpoints() error {
	routes := map[string]string{}
	for _, r := range m.Routes {
		if p, err := parsePattern(r.Path); err == nil {
			routes[p.shape()] = r.Path
		}
	}
	seen := map[string]string{}
	for i, e := range m.Endpoints {
		at := fmt.Sprintf("endpoints[%d]", i)
		if e == nil {
			return fmt.Errorf("%s: null", at)
		}
		if err := e.check(at); err != nil {
			return err
		}
		k := e.Method + " " + e.pat.shape()
		if other, ok := seen[k]; ok {
			return fmt.Errorf("%s: %s %s takes the requests of %s %s, declared before it", at, e.Method, e.Path, e.Method, other)
		}
		seen[k] = e.Path
		if r, ok := routes[e.pat.shape()]; ok && e.Method == "GET" {
			return fmt.Errorf("%s: GET %s takes the requests of the page route %s", at, e.Path, r)
		}
	}
	return nil
}

func (e *Endpoint) check(at string) error {
	known := false
	for _, m := range EndpointMethods {
		known = known || e.Method == m
	}
	if !known {
		return fmt.Errorf("%s: method %q, not one of %s", at, e.Method, strings.Join(EndpointMethods, ", "))
	}
	pat, err := parsePattern(e.Path)
	if err != nil {
		return fmt.Errorf("%s: %v", at, err)
	}
	e.pat = pat
	names := map[string]bool{}
	for _, s := range pat {
		if s.param != "" {
			names[s.param] = true
		}
	}
	for _, name := range sortedKeys(e.Params) {
		switch k := e.Params[name]; k {
		case KindString, KindInt, KindFloat, KindBool:
		default:
			return fmt.Errorf("%s.params.%s: kind %q, not string, int, float or bool", at, name, k)
		}
		if !names[name] {
			return fmt.Errorf("%s.params.%s: %s has no path parameter {%s}", at, name, e.Path, name)
		}
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// shape is the pattern with its parameters' names left out: two patterns
// of one shape match the same paths.
func (p pattern) shape() string {
	var b strings.Builder
	for _, s := range p {
		b.WriteByte('/')
		if s.param != "" {
			b.WriteString("{}")
		} else {
			b.WriteString(s.lit)
		}
	}
	return b.String()
}

// BindPath is the endpoint's path parameters, value gives each one's
// text (a router's path value), converted to its kind. A parameter that
// doesn't convert is a *URLError for a path (404).
func (e *Endpoint) BindPath(value func(name string) string) (map[string]any, error) {
	out := map[string]any{}
	var bad *URLError
	for _, s := range e.pat {
		if s.param == "" {
			continue
		}
		txt := value(s.param)
		k := e.Params[s.param]
		if k == "" {
			k = KindString
		}
		v, err := parseKind(k, txt)
		if err != nil {
			if bad == nil {
				bad = &URLError{Path: true, Fields: map[string]string{}}
			}
			bad.Fields[s.param] = err.Error()
			continue
		}
		out[s.param] = v
	}
	if bad != nil {
		return nil, bad
	}
	return out, nil
}

// RequestBridge is a bridge whose host serves endpoints: the request call
// (engine → host). A host that didn't declare the "endpoints" capability
// answers none, and the engine answers its endpoints 501.
type RequestBridge interface {
	// Request is one hit of an endpoint; the host answers the response.
	// An *Error maps to a status by its code (see the spec's endpoint
	// error table); any other error is a 500.
	Request(ctx context.Context, req Request) (Response, error)
}

// Request is the request call's params.
type Request struct {
	// Endpoint and Method name the endpoint hit: its declared path and
	// method (a HEAD on a GET endpoint is "GET").
	Endpoint string `json:"endpoint"`
	Method   string `json:"method"`
	// URL is the request's path and query, as sent.
	URL string `json:"url"`
	// Params are the path parameters, converted to their kinds.
	Params map[string]any `json:"params"`
	// Query is the query string's parameters, as text.
	Query map[string][]string `json:"query"`
	// Headers are the request's headers of the engine's allowlist, by
	// lower-case name, several values joined by ", ".
	Headers map[string]string `json:"headers"`
	// Body is the request's body; nil when it has none.
	Body *Body `json:"body,omitempty"`
	// Visitor is who sends it (the "session" capability).
	Visitor *Visitor `json:"visitor,omitempty"`
	// Base is the mount prefix of the request the call is made for
	// (routes.go): what a link the host writes carries, as web.Route's
	// does in a Go handler. "" at the root or without a request.
	Base string `json:"base,omitempty"`
	// Req names the request among the engine's in flight, for a stream's
	// body_chunk requests (the "stream" capability: stream.go); "" when
	// the host didn't declare it.
	Req string `json:"req,omitempty"`
}

// Response is the request call's result.
type Response struct {
	// Status is the response's status; 0 is 200.
	Status int `json:"status,omitempty"`
	// Headers are the response's headers, by name: only those of the
	// engine's response allowlist.
	Headers map[string]string `json:"headers,omitempty"`
	// Body is the response's body; nil for none.
	Body *Body `json:"body,omitempty"`
	// Session is the visitor's session's changes (SessionWrite),
	// cycling it among them: the cookie rides this response.
	Session *SessionWrite `json:"session,omitempty"`

	// Flash are messages for the visitor, set before the response is
	// written: a redirect's land on the page it goes to (messages.go).
	Flash []Flash `json:"flash,omitempty"`
	// Stream begins a stream in place of Body (the "stream" capability:
	// stream.go): the status and headers go out at once, the body as the
	// host's body_chunk requests bring it. Never kept by the page cache.
	Stream bool `json:"stream,omitempty"`
	// Heartbeat, for an event stream, is the seconds of quiet after which
	// the engine writes a comment line (1 to MaxHeartbeat; 0: none).
	Heartbeat float64 `json:"heartbeat,omitempty"`
}

// BodyKind is how a body travels in a frame.
type BodyKind string

const (
	// BodyJSON: Data is the JSON value itself.
	BodyJSON BodyKind = "json"
	// BodyText: Data is a string, the body's UTF-8 text.
	BodyText BodyKind = "text"
	// BodyBase64: Data is a string, the body's bytes in standard base64.
	BodyBase64 BodyKind = "base64"
)

// Body is a request's or a response's body: {"kind", "data"}.
type Body struct {
	Kind BodyKind        `json:"kind"`
	Data json.RawMessage `json:"data"`
}

// Bytes is the body's bytes: a json body's value as JSON text, a text
// body's string, a base64 body's decoded bytes.
func (b *Body) Bytes() ([]byte, error) {
	switch b.Kind {
	case BodyJSON:
		if len(b.Data) == 0 || !json.Valid(b.Data) {
			return nil, fmt.Errorf("host: a json body's data isn't a JSON value")
		}
		return b.Data, nil
	case BodyText, BodyBase64:
		var s string
		if err := json.Unmarshal(b.Data, &s); err != nil {
			return nil, fmt.Errorf("host: a %s body's data isn't a string", b.Kind)
		}
		if b.Kind == BodyText {
			return []byte(s), nil
		}
		out, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("host: a base64 body's data: %v", err)
		}
		return out, nil
	}
	return nil, fmt.Errorf("host: body kind %q, not json, text or base64", b.Kind)
}
