package host

import (
	"encoding/json"
	"strings"
	"testing"
)

// rawManifest is a manifest with raw prefixes, one inside another.
const rawManifest = `{
  "v": 0, "name": "files",
  "routes": [{"path": "/", "component": "Home"}],
  "components": [{"name": "Home", "ir": {"s": ["<p>hi</p>"], "d": []}, "state": {}, "events": []}],
  "raw": [{"prefix": "/hooks/"}, {"prefix": "/hooks/git"}, {"prefix": "/files"}]
}`

func TestRawManifest(t *testing.T) {
	m, err := DecodeManifest([]byte(rawManifest))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Raw) != 3 {
		t.Fatalf("raw: %+v", m.Raw)
	}
	for p, want := range map[string]string{
		"/hooks": "/hooks/", "/hooks/": "/hooks/", "/hooks/x/y": "/hooks/", "/hooks/git": "/hooks/git",
		"/hooks/git/push": "/hooks/git", "/hooks/gitx": "/hooks/", "/files/a.bin": "/files", "/filesx": "", "/": "",
	} {
		got := ""
		if r := m.RawFor(p); r != nil {
			got = r.Prefix
		}
		if got != want {
			t.Errorf("RawFor(%q) = %q, want %q", p, got, want)
		}
	}
	all, err := DecodeManifest([]byte(strings.Replace(rawManifest, `{"prefix": "/files"}`, `{"prefix": "/"}`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if r := all.RawFor("/anything/at/all"); r == nil || r.Prefix != "/" {
		t.Fatalf(`"/" covers every path: %+v`, r)
	}
}

func TestRawManifestRefuses(t *testing.T) {
	for _, tc := range []struct{ name, from, to, want string }{
		{"not a path", `{"prefix": "/files"}`, `{"prefix": "files"}`, `prefix "files" isn't a path prefix`},
		{"a parameter", `{"prefix": "/files"}`, `{"prefix": "/files/{id}"}`, `isn't a path prefix`},
		{"twice", `{"prefix": "/files"}`, `{"prefix": "/hooks"}`, "a second raw entry for the prefix"},
		{"null", `{"prefix": "/files"}`, `null`, "raw[2]: null"},
		{"unknown key", `{"prefix": "/files"}`, `{"prefix": "/files", "auth": true}`, `unknown field "auth"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(rawManifest, tc.from, tc.to, 1)
			if src == rawManifest {
				t.Fatal("the replacement didn't apply")
			}
			_, err := DecodeManifest([]byte(src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestRawResponseHeaders(t *testing.T) {
	var res RawResponse
	if err := json.Unmarshal([]byte(`{"status": 201, "headers": {"X-One": "a", "Set-Cookie": ["a=1", "b=2"]}, "stream": true, "heartbeat": 15}`), &res); err != nil {
		t.Fatal(err)
	}
	if res.Status != 201 || !res.Stream || res.Heartbeat != 15 || len(res.Headers["X-One"]) != 1 || len(res.Headers["Set-Cookie"]) != 2 {
		t.Fatalf("decoded: %+v", res)
	}
	b, _ := json.Marshal(res.Headers)
	if string(b) != `{"Set-Cookie":["a=1","b=2"],"X-One":"a"}` {
		t.Fatalf("encoded: %s", b)
	}
	if err := json.Unmarshal([]byte(`{"headers": {"X": 3}}`), &res); err == nil {
		t.Fatal("a number as a header's value decoded")
	}
}

func TestHeaderRules(t *testing.T) {
	for _, h := range []string{"connection", "Transfer-Encoding", "te", "UPGRADE", "Keep-Alive", "Trailer", "Proxy-Connection"} {
		if !IsHopByHop(h) {
			t.Errorf("%s is hop-by-hop", h)
		}
	}
	for _, h := range []string{"Content-Type", "Set-Cookie", "X-Hub-Signature"} {
		if IsHopByHop(h) {
			t.Errorf("%s isn't hop-by-hop", h)
		}
	}
	for name, ok := range map[string]bool{"X-Ok": true, "x_ok.1": true, "": false, "bad name": false, "a:b": false, "é": false} {
		if (CheckHeaderName(name) == nil) != ok {
			t.Errorf("CheckHeaderName(%q): want ok=%v", name, ok)
		}
	}
}

func TestStreamResponseDecodes(t *testing.T) {
	var res Response
	if err := json.Unmarshal([]byte(`{"status": 200, "headers": {"Content-Type": "text/event-stream"}, "stream": true, "heartbeat": 2.5}`), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Stream || res.Heartbeat != 2.5 || res.Body != nil {
		t.Fatalf("%+v", res)
	}
	b, _ := json.Marshal(Request{Endpoint: "/x", Method: "GET", Req: "r1"})
	if !strings.Contains(string(b), `"req":"r1"`) {
		t.Fatalf("req missing: %s", b)
	}
	b, _ = json.Marshal(Request{Endpoint: "/x", Method: "GET"})
	if strings.Contains(string(b), `"req"`) {
		t.Fatalf("an empty req is left out: %s", b)
	}
}
