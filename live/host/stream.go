package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/textproto"
	"strings"
)

// Streamed bodies and raw prefixes (vuka-lang/web#192, vuka-lang/vuka
// docs/design/host-engine.md, "Streamed bodies and raw requests"): under
// the "stream" capability an endpoint's (or a raw handler's) result may
// begin a stream in place of a body — Response.Stream — whose chunks the
// host then sends with body_chunk requests, at most StreamWindow of them
// unanswered; under the "raw" capability the manifest's "raw" prefixes
// reach the host whole, each request a request_raw call whose body the
// host reads with read_body. The engine holds at most a window of a
// stream's body and nothing of a raw request's beyond the read in flight,
// whatever their sizes.

// StreamWindow is how many body_chunk requests of one stream a host may
// have unanswered: each reply is a credit, sent once the chunk is written
// to the client.
const StreamWindow = 4

// MaxChunk is the most a body_chunk carries, and a read_body returns, in
// decoded bytes.
const MaxChunk = 1 << 20

// MaxHeartbeat bounds a stream's heartbeat, in seconds.
const MaxHeartbeat = 3600

// Raw is one of the manifest's "raw": a path prefix whose requests the
// host answers whole, any method, its body streamed in — those no route
// of the engine (a page, an endpoint, its own) takes.
type Raw struct {
	// Prefix covers its path and every path under it ("/hooks/": /hooks
	// and /hooks/…; "/": every path).
	Prefix string `json:"prefix"`
	// Limit is the prefix's rate limit (limit.go); nil: a covering API
	// prefix's, else the app's.
	Limit *Limit `json:"limit,omitempty"`
}

// Covers reports whether the request path p lies under the prefix.
func (r *Raw) Covers(p string) bool {
	a := API{Prefix: r.Prefix}
	return a.Covers(p)
}

// RawFor is the raw prefix taking the request path p: the longest of m's
// covering it; nil for none.
func (m *Manifest) RawFor(p string) *Raw {
	var best *Raw
	bestLen := -1
	for _, r := range m.Raw {
		if r == nil || !r.Covers(p) {
			continue
		}
		base, _ := apiBase(r.Prefix)
		if len(base) > bestLen {
			best, bestLen = r, len(base)
		}
	}
	return best
}

// checkRaw checks the manifest's "raw": each a path prefix, declared
// once.
func (m *Manifest) checkRaw() error {
	seen := map[string]bool{}
	for i, r := range m.Raw {
		at := fmt.Sprintf("raw[%d]", i)
		if r == nil {
			return fmt.Errorf("%s: null", at)
		}
		base, ok := apiBase(r.Prefix)
		if !ok {
			return fmt.Errorf("%s: prefix %q isn't a path prefix (\"/hooks/\")", at, r.Prefix)
		}
		if seen[base] {
			return fmt.Errorf("%s (%s): a second raw entry for the prefix", at, r.Prefix)
		}
		seen[base] = true
	}
	return nil
}

// RawBridge is a bridge whose host answers raw prefixes: the request_raw
// call (engine → host). The engine reads the request's body for the host
// with read_body, and writes a streamed response's chunks as body_chunk
// requests bring them.
type RawBridge interface {
	RequestRaw(ctx context.Context, req RawRequest) (RawResponse, error)
}

// RawRequest is the request_raw call's params.
type RawRequest struct {
	// Req names the request among the engine's in flight: what read_body
	// and body_chunk name it by.
	Req string `json:"req"`
	// Prefix is the raw prefix taking the request, as the manifest has it.
	Prefix string `json:"prefix"`
	// Method is the request's method, any token.
	Method string `json:"method"`
	// URL is the request's path and query, as sent; Path its decoded path.
	URL  string `json:"url"`
	Path string `json:"path"`
	// Query is the query string's parameters, as text.
	Query map[string][]string `json:"query"`
	// Headers are the request's headers by lower-case name, several values
	// joined by ", ": every one but Cookie and the hop-by-hop ones.
	Headers map[string]string `json:"headers"`
	// Remote is the client's address, as the engine reads it (the app's
	// trusted proxies honored).
	Remote string `json:"remote"`
	// Body, when the request has one, is its length (-1: sent chunked);
	// the host reads it with read_body.
	Body *RawBody `json:"body,omitempty"`
	// Visitor is who sends it (the "session" capability): read only.
	Visitor *Visitor `json:"visitor,omitempty"`
	// Base is the mount prefix of the request (routes.go).
	Base string `json:"base,omitempty"`
}

// RawBody is a raw request's body as its call announces it.
type RawBody struct {
	Length int64 `json:"length"`
}

// RawResponse is the request_raw call's result: a status, any headers but
// the hop-by-hop ones, and a body inline (MaxEndpointBody at most) or a
// stream.
type RawResponse struct {
	Status  int                     `json:"status,omitempty"`
	Headers map[string]HeaderValues `json:"headers,omitempty"`
	Body    *Body                   `json:"body,omitempty"`
	// Stream begins a stream in place of Body (the "stream" capability):
	// its chunks follow as body_chunk requests.
	Stream bool `json:"stream,omitempty"`
	// Heartbeat, for an event stream, is the seconds of quiet after which
	// the engine writes a comment line.
	Heartbeat float64 `json:"heartbeat,omitempty"`
}

// HeaderValues are a response header's values: a string or a list of
// strings in a frame.
type HeaderValues []string

// UnmarshalJSON takes a string or a list of strings.
func (h *HeaderValues) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*h = HeaderValues{s}
		return nil
	}
	var l []string
	if err := json.Unmarshal(b, &l); err != nil {
		return fmt.Errorf("a header's value is a string or a list of strings")
	}
	*h = l
	return nil
}

// MarshalJSON writes one value as a string, several as a list.
func (h HeaderValues) MarshalJSON() ([]byte, error) {
	if len(h) == 1 {
		return json.Marshal(h[0])
	}
	return json.Marshal([]string(h))
}

// HopByHop are the headers that describe one connection, not the message:
// a raw request's host never sees them, and neither a raw response nor
// trailers may set them.
var HopByHop = []string{"Connection", "Keep-Alive", "Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

// IsHopByHop reports whether the header name is one of HopByHop.
func IsHopByHop(name string) bool {
	c := textproto.CanonicalMIMEHeaderKey(name)
	for _, h := range HopByHop {
		if c == h {
			return true
		}
	}
	return false
}

// CheckHeaderName reports whether name may be a header's: an HTTP token.
func CheckHeaderName(name string) error {
	if name == "" {
		return fmt.Errorf("an empty header name")
	}
	for _, r := range name {
		if r > 0x7e || r <= ' ' || strings.ContainsRune("\"(),/:;<=>?@[\\]{}", r) {
			return fmt.Errorf("header name %q isn't a token", name)
		}
	}
	return nil
}

// BodyChunk is the body_chunk request's params (host → engine): a
// streamed response's next chunk.
type BodyChunk struct {
	Req string `json:"req"`
	// Seq numbers the stream's chunks from 0, the last included: the
	// engine applies them in its order.
	Seq int64 `json:"seq"`
	// Data is the chunk, standard base64 (MaxChunk decoded at most).
	Data string `json:"data,omitempty"`
	// End ends the body; Error (with End) aborts it: the headers went
	// out, so the client sees the response cut short.
	End   bool   `json:"end,omitempty"`
	Error *Error `json:"error,omitempty"`
	// Trailers (with End) are HTTP trailers by name.
	Trailers map[string]string `json:"trailers,omitempty"`
}

// StreamCancel is the stream_cancel request's params (engine → host): the
// stream's client went away, and the host stops its producer.
type StreamCancel struct {
	Req string `json:"req"`
}

// ReadBodyRequest is the read_body request's params (host → engine): the
// next bytes of a raw request's body, Max at most (MaxChunk when 0).
type ReadBodyRequest struct {
	Req string `json:"req"`
	Max int    `json:"max,omitempty"`
}

// ReadBodyResult is read_body's result: Data standard base64, EOF once
// the body is done.
type ReadBodyResult struct {
	Data string `json:"data"`
	EOF  bool   `json:"eof"`
}
