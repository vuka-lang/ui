package live_test

import (
	"net/url"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// A host form's Clean methods (the clean call): the field's, once its
// rules passed, and the form's own, a field's error or the summary's.

func checkClient(t *testing.T) (*livetest.Client, *hosttest.Fake) {
	t.Helper()
	f := hosttest.NewFake(hosttest.CheckBehaviors())
	app, err := host.NewApp(hosttest.CheckApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	return hostClient(t, app, "/check"), f
}

func TestHostFormCleanFieldAndForm(t *testing.T) {
	c, f := checkClient(t)

	// a field failing its rules is never asked: Clean<Field> follows them
	fireForm(t, c, "focusout", url.Values{"email": {"bad"}, "password": {"x"}, "_vk_used": {"email"}})
	mustHave(t, c.HTML(), "a rule first", `Enter an email address in the correct format`)
	for _, call := range f.CallsOf("clean") {
		if call.Event == "login.email" {
			t.Fatalf("a field that fails its rules was asked: %+v", call)
		}
	}

	// the visitor typing is a live check: the slow check passes
	f.Reset()
	fireForm(t, c, "input", url.Values{"email": {"taken@example.com"}, "password": {"x"}, "_vk_used": {"email"}})
	mustLack(t, c.HTML(), "live", `already registered`)
	live := false
	for _, call := range f.CallsOf("clean") {
		if call.Event == "login.email" {
			live = true
		}
	}
	if !live {
		t.Fatalf("no clean call while typing: %v", f.Calls())
	}

	// on submit it is asked again, not live, and its error shows at the field
	fireForm(t, c, "submit", url.Values{"email": {"taken@example.com"}, "password": {"x"}})
	mustHave(t, c.HTML(), "submit", `That email address is already registered`)
	if n := len(f.CallsOf("event")); n != 0 {
		t.Fatalf("a form the host refuses called its submit %d times", n)
	}

	// the form's own check: an error at another field, then the summary's
	fireForm(t, c, "submit", url.Values{"email": {"ann@example.com"}, "password": {"ann@example.com"}})
	mustHave(t, c.HTML(), "form clean at a field", `Choose a password that isn&#39;t your email`)
	fireForm(t, c, "submit", url.Values{"email": {"ann@example.com"}, "password": {"admin"}})
	mustHave(t, c.HTML(), "form clean in the summary", `The word admin is no password`, `There is a problem`)

	// a passing form reaches the host's submit
	fireForm(t, c, "submit", url.Values{"email": {"ann@example.com"}, "password": {"s3cret"}})
	if n := len(f.CallsOf("event")); n != 1 {
		t.Fatalf("a passing form called its submit %d times", n)
	}
}

// A check answering a field the form hasn't fails to run: the submit is not called.
func TestHostFormCleanAnswerIsChecked(t *testing.T) {
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Check": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["count"] = 0
			return st, nil, nil
		},
		Clean: func(map[string]any, string, string, map[string]any, bool) (map[string][]string, error) {
			return map[string][]string{"nope": {"x"}}, nil
		},
	}})
	app, err := host.NewApp(hosttest.CheckApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/check")
	c.Fire("form", ui.Event{Type: "submit", Form: url.Values{"email": {"ann@example.com"}, "password": {"x"}}})
	if n := len(f.CallsOf("event")); n != 0 {
		t.Fatalf("a form whose check failed to run called its submit %d times", n)
	}
	if len(f.CallsOf("clean")) == 0 {
		t.Fatal("the check was never asked")
	}
}
