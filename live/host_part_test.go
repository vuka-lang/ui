package live_test

import (
	"context"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

type partHost struct {
	*hosttest.Fake
	calls []string
	fail  bool
}

func (p *partHost) Call(ctx context.Context, req host.CallRequest) (host.CallResult, error) {
	p.calls = append(p.calls, req.Name)
	if p.fail {
		return host.CallResult{}, context.DeadlineExceeded
	}
	return host.CallResult{Value: map[string]any{"Open": 7}}, nil
}

const partApp = `{
  "v": 0, "name": "app",
  "routes": [{"path": "/", "component": "Report"}],
  "components": [{
    "name": "Report", "live": false,
    "ir": {"s": ["<h1>Report</h1>", ""], "d": [{"t": "part", "method": "Stats", "as": "stats",
      "then": {"s": ["<p>", " open</p>"], "d": [{"t": "v", "p": ["stats", "Open"], "esc": "text"}]},
      "fallback": {"s": ["<i>loading</i>"], "d": []},
      "error": {"s": ["<b>unavailable</b>"], "d": []}}]},
    "state": {}, "events": []
  }]
}`

// A part outside a streaming render runs its host method in place and shows
// the value; when the method fails, its error tree.
func TestHostPartRunsInPlaceWithoutParts(t *testing.T) {
	m, err := host.DecodeManifest([]byte(partApp))
	if err != nil {
		t.Fatal(err)
	}
	for name, fail := range map[string]bool{"value": false, "error": true} {
		t.Run(name, func(t *testing.T) {
			f := &partHost{Fake: hosttest.NewFake(map[string]hosttest.Behavior{"Report": {}}), fail: fail}
			app, err := host.NewApp(m, f)
			if err != nil {
				t.Fatal(err)
			}
			var b strings.Builder
			if err := app.Tag("/").Static().Render(context.Background(), &b); err != nil {
				t.Fatal(err)
			}
			want := "<p>7 open</p>"
			if fail {
				want = "<b>unavailable</b>"
			}
			if got := b.String(); !strings.Contains(got, "<h1>Report</h1>") || !strings.Contains(got, want) {
				t.Fatalf("%q, want %q", got, want)
			}
			if len(f.calls) != 1 || f.calls[0] != "Stats" {
				t.Fatalf("calls %v", f.calls)
			}
		})
	}
}

func TestHostPartIsCheckedWhereItStands(t *testing.T) {
	for name, tc := range map[string]struct{ from, to, want string }{
		"bad name": {`"as": "stats"`, `"as": "9"`, "isn't a name"},
		"no then":  {`"then": {"s": ["<p>", " open</p>"], "d": [{"t": "v", "p": ["stats", "Open"], "esc": "text"}]},`, ``, "then"},
	} {
		t.Run(name, func(t *testing.T) {
			bad := strings.Replace(partApp, tc.from, tc.to, 1)
			if _, err := host.DecodeManifest([]byte(bad)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
		})
	}
}
