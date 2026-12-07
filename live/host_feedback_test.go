package live_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// What a redirect from a form's handler leaves for the page: a mount's
// result carries the field errors and the old input, and the page shows
// them on its form as after a failed submit, until the form is submitted.

const feedbackManifest = `{"v":0,"name":"app",
  "routes":[{"path":"/","component":"Edit"}],
  "components":[{"name":"Edit","ir":{"s":["<form","><input name=\"title\"><input name=\"slug\" value=\"keep\"><input type=\"password\" name=\"password\">` +
	`<input type=\"checkbox\" name=\"live\" value=\"yes\"><input type=\"checkbox\" name=\"live\" value=\"no\"><textarea name=\"body\"></textarea>` +
	`<textarea name=\"notes\">kept</textarea><input name=\"tags[]\"><button>save</button></form>"],"d":[{"t":"submit","event":"Save","on":"submit"}]},
  "state":{},"events":["Save"]}]}`

func feedbackClient(t *testing.T, errs map[string][]string, old map[string]any) (*livetest.Client, *hosttest.Fake) {
	t.Helper()
	m, err := host.DecodeManifest([]byte(feedbackManifest))
	if err != nil {
		t.Fatal(err)
	}
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Edit": {
		Feedback: func(string) (map[string][]string, map[string]any) { return errs, old },
		Events: map[string]func(map[string]any, []any) (map[string]any, error){
			"Save": func(st map[string]any, _ []any) (map[string]any, error) { return st, nil },
		},
	}})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	return hostClient(t, app, "/"), f
}

func TestHostMountFeedback(t *testing.T) {
	c, _ := feedbackClient(t,
		map[string][]string{"title": {"The title field is required."}, "": {"Please fix the form"}},
		map[string]any{"title": "", "slug": "other", "password": "secret", "live": []any{"yes"}, "body": "a <b> & c", "notes": "x", "tags": []any{"go"}})
	got := c.HTML()
	for _, w := range []string{
		`data-vk-form="edit-save"`,
		`<li>Please fix the form</li><li><a href="#edit-save-title">The title field is required.</a></li>`,
		`id="edit-save-title-error"`,
		`<input name="title" value="" id="edit-save-title" aria-invalid="true"`,
		`<input name="slug" value="keep">`,
		`<input type="password" name="password">`,
		`<input type="checkbox" name="live" value="yes" checked>`,
		`<input type="checkbox" name="live" value="no">`,
		`<textarea name="body">a &lt;b&gt; &amp; c</textarea>`,
		`<textarea name="notes">kept</textarea>`,
		`<input name="tags[]" value="go">`,
	} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %s\nin %s", w, got)
		}
	}
	if strings.Contains(got, "secret") || strings.Contains(got, "other") {
		t.Errorf("a password or a control with a value of its own took old input\n%s", got)
	}

	// a submit replaces it: the page's errors and old input go
	if err := c.Fire("form", ui.Event{Type: "submit", Form: url.Values{"title": {"x"}, "_vk_seq": {"1"}}}); err != nil {
		t.Fatal(err)
	}
	if got := c.HTML(); strings.Contains(got, "vk-summary") || strings.Contains(got, `value="go"`) || strings.Contains(got, "data-vk-form") {
		t.Errorf("after a submit\n%s", got)
	}
}

// Old input alone shows without a summary; errors for fields no form has
// show in the first form's summary.
func TestHostMountFeedbackParts(t *testing.T) {
	c, _ := feedbackClient(t, nil, map[string]any{"title": "Draft"})
	got := c.HTML()
	if !strings.Contains(got, `<input name="title" value="Draft">`) || strings.Contains(got, "vk-summary") {
		t.Errorf("old input alone\n%s", got)
	}
	c, _ = feedbackClient(t, map[string][]string{"elsewhere": {"No such field here."}}, nil)
	if got := c.HTML(); !strings.Contains(got, `<li>No such field here.</li>`) {
		t.Errorf("errors of a field with no control\n%s", got)
	}
}

func TestHostMountFeedbackRefusesBadErrors(t *testing.T) {
	m, _ := host.DecodeManifest([]byte(feedbackManifest))
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Edit": {
		Feedback: func(string) (map[string][]string, map[string]any) { return map[string][]string{"title": {}}, nil },
	}})
	app, err := host.NewApp(m, f)
	if err != nil {
		t.Fatal(err)
	}
	s, err := app.NewSession(t.Context(), "/")
	if err == nil {
		defer s.Close()
		_, err = livetest.Join(s, 2)
	}
	if err == nil {
		t.Fatal("an error with no message mounted")
	}
}
