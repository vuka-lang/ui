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

// A plain form, one posting to a route of the app with no submit binding,
// is a form the feedback names a control of: it gets the errors beside its
// controls and the old input, and is left to the browser to submit.
const plainManifest = `{"v":0,"name":"app",
  "routes":[{"path":"/","component":"Edit"}],
  "components":[{"name":"Edit","ir":{"s":["<form method=\"get\" action=\"/search\"><input name=\"q\"></form>` +
	`<form method=\"post\" action=\"/profile\"><input name=\"title\"><input type=\"checkbox\" name=\"live\" value=\"yes\"><textarea name=\"body\"></textarea><button>save</button></form>` +
	`<form","><input name=\"other\"></form>"],"d":[{"t":"submit","event":"Save","on":"submit"}]},
  "state":{},"events":["Save"]}]}`

func plainClient(t *testing.T, errs map[string][]string, old map[string]any) *livetest.Client {
	t.Helper()
	m, err := host.DecodeManifest([]byte(plainManifest))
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
	return hostClient(t, app, "/")
}

func TestHostMountFeedbackShowsOnAPlainForm(t *testing.T) {
	c := plainClient(t,
		map[string][]string{"title": {"The title field is required."}, "": {"Please fix the form"}},
		map[string]any{"title": "", "live": []any{"yes"}, "body": "a <b>"})
	got := c.HTML()
	for _, w := range []string{
		`<li>Please fix the form</li><li><a href="#edit-form-2-title">The title field is required.</a></li>`,
		`id="edit-form-2-title-error"`,
		`<input name="title" value="" id="edit-form-2-title" aria-invalid="true"`,
		`<input type="checkbox" name="live" value="yes" checked>`,
		`<textarea name="body">a &lt;b&gt;</textarea>`,
	} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %s\nin %s", w, got)
		}
	}
	// the form is the plain one, left as the browser submits it; the others are untouched
	if strings.Contains(got, "data-vk-form") || strings.Count(got, `class="vk-summary"`) != 1 {
		t.Errorf("a runtime form, or a summary elsewhere\n%s", got)
	}
	if !strings.Contains(got, `<form method="get" action="/search"><input name="q"></form>`) || !strings.Contains(got, `<input name="other">`) {
		t.Errorf("the other forms changed\n%s", got)
	}
	i, j := strings.Index(got, "vk-summary"), strings.Index(got, `action="/profile"`)
	if i < j {
		t.Errorf("the summary isn't in the plain form\n%s", got)
	}
}

// The feedback goes to the plain form a control of which it names, and
// the summary of unnamed errors to the first form when none is named.
func TestHostMountFeedbackPlainFormChoice(t *testing.T) {
	c := plainClient(t, nil, map[string]any{"q": "go"})
	if got := c.HTML(); !strings.Contains(got, `<input name="q" value="go">`) || strings.Contains(got, "vk-summary") {
		t.Errorf("old input of the GET form\n%s", got)
	}
	c = plainClient(t, map[string][]string{"elsewhere": {"No such field here."}}, nil)
	if got := c.HTML(); strings.Count(got, "No such field here.") != 1 {
		t.Errorf("errors of a field with no control\n%s", got)
	}
}
