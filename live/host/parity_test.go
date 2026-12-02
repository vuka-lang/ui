package host_test

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/internal/parity"
)

// TestGoParity: for each construct of expressions and attributes, a Go
// page and a host page render the same HTML, byte for byte. The host page
// is testdata/parity/parity_<case>: its markup and the IR the vuka
// compiler emits for it (vuka transpile/testdata/hostir, copied); the Go
// page is internal/parity/<case>.vuka.html, the same markup with the
// fields capitalized, compiled by the Go backend (go generate). Each runs
// against the same states.
func TestGoParity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		state  string // the manifest's state declaration
		states []string
	}{
		{"attrs", `{"busy":{"kind":"bool"},"n":{"kind":"int"},"name":{"kind":"string"},"open":{"kind":"bool"},"note":{"kind":"string"},"items":{"kind":"any"},"link":{"kind":"string"}}`, []string{
			`{"busy":true,"n":1,"name":"Ada","open":false,"note":"","items":["a"],"link":"/u?id=1&x=2"}`,
			`{"busy":false,"n":0,"name":"","open":true,"note":"say \"hi\" <b>","items":[],"link":"javascript:alert(1)"}`,
			`{"busy":false,"n":7,"name":"x","open":true,"note":"n","items":["a","b"],"link":"https://example.com/a b"}`,
		}},
		{"expr", `{"n":{"kind":"int"},"items":{"kind":"any"},"name":{"kind":"string"},"busy":{"kind":"bool"},"f":{"kind":"float"}}`, []string{
			`{"n":3,"items":["a","b"],"name":"héllo","busy":false,"f":2.5}`,
			`{"n":0,"items":["a"],"name":"zed","busy":true,"f":-1.25}`,
			`{"n":-4,"items":[],"name":"","busy":false,"f":0}`,
			`{"n":2,"items":["x","y","z"],"name":"m","busy":false,"f":0.1}`,
		}},
		{"cond", `{"items":{"kind":"any"},"n":{"kind":"int"},"busy":{"kind":"bool"},"name":{"kind":"string"}}`, []string{
			`{"items":[],"n":3,"busy":false,"name":""}`,
			`{"items":["a","bc"],"n":3,"busy":false,"name":""}`,
			`{"items":["a"],"n":0,"busy":true,"name":""}`,
			`{"items":["a"],"n":0,"busy":false,"name":"x"}`,
			`{"items":["a"],"n":-1,"busy":false,"name":"y"}`,
		}},
		{"class", `{"on":{"kind":"bool"},"n":{"kind":"int"},"tone":{"kind":"string"},"busy":{"kind":"bool"}}`, []string{
			`{"on":true,"n":3,"tone":"q p","busy":false}`,
			`{"on":false,"n":3,"tone":"","busy":true}`,
			`{"on":false,"n":1,"tone":"row x x","busy":false}`,
			`{"on":true,"n":9,"tone":"a\"b <c>","busy":true}`,
		}},
		{"style", `{"w":{"kind":"string"},"n":{"kind":"int"},"c":{"kind":"string"}}`, []string{
			`{"w":"3px","n":2,"c":"red"}`,
			`{"w":"","n":0,"c":"a\"b<c"}`,
			`{"w":"url(javascript:x)","n":-1,"c":"x"}`,
		}},
		{"html", `{"title":{"kind":"string"},"body":{"kind":"html"}}`, []string{
			`{"title":"<i>T</i>","body":"<b>bold</b> &amp; <em>em</em>"}`,
			`{"title":"","body":""}`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ir, err := os.ReadFile("testdata/parity/parity_" + tc.name + ".ir.json")
			if err != nil {
				t.Fatal(err)
			}
			checkSameMarkup(t, tc.name)
			m, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + string(ir) + `,"state":` + tc.state + `,"events":[]}]}`))
			if err != nil {
				t.Fatal(err)
			}
			for _, st := range tc.states {
				got, err := host.Render(m.Components[0].IR, state(t, st), "")
				if err != nil {
					t.Fatalf("%s: host: %v", st, err)
				}
				page, err := parity.Page(tc.name, []byte(st))
				if err != nil {
					t.Fatal(err)
				}
				want, err := ui.String(context.Background(), page)
				if err != nil {
					t.Fatalf("%s: go: %v", st, err)
				}
				if html(got) != want {
					t.Errorf("%s:\nhost %s\ngo   %s", st, html(got), want)
				}
			}
		})
	}
}

var goIdent = regexp.MustCompile(`\b[A-Z]\w*\b`)

// checkSameMarkup fails unless the Go page's markup is the host page's with
// its fields capitalized.
func checkSameMarkup(t *testing.T, name string) {
	t.Helper()
	hostSrc, err := os.ReadFile("testdata/parity/parity_" + name + ".vuka.html")
	if err != nil {
		t.Fatal(err)
	}
	goSrc, err := os.ReadFile("internal/parity/" + name + ".vuka.html")
	if err != nil {
		t.Fatal(err)
	}
	_, markup, ok := strings.Cut(string(goSrc), "</script>\n\n")
	if !ok {
		t.Fatalf("%s.vuka.html: no Go header", name)
	}
	lowered := goIdent.ReplaceAllStringFunc(markup, func(s string) string {
		if strings.Contains(string(hostSrc), strings.ToLower(s[:1])+s[1:]) {
			return strings.ToLower(s[:1]) + s[1:]
		}
		return s
	})
	if lowered != string(hostSrc) {
		t.Fatalf("the Go page's markup isn't the host page's:\ngo   %s\nhost %s", lowered, hostSrc)
	}
}
