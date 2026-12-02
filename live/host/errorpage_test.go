package host_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

const notFoundIR = `{"s":["<main class=\"err\"><h1>","</h1><p>","</p></main>"],"d":[{"t":"v","p":["status"],"esc":"text"},{"t":"v","p":["message"],"esc":"text"}]}`

const anyErrorIR = `{"s":["<main class=\"any\">","</main>"],"d":[{"t":"v","p":["statusText"],"esc":"text"}]}`

// errorPages is a manifest of component C at / with the error pages
// given.
func errorPages(pages string) string {
	return `{"v":0,"name":"app","errors":[` + pages + `],"routes":[{"path":"/","component":"C"}],` +
		`"components":[{"name":"C","ir":` + okIR + `,"state":{"n":{"kind":"int"}},"events":["Add"]}]}`
}

func TestErrorPages(t *testing.T) {
	m, err := host.DecodeManifest([]byte(errorPages(`{"status":404,"ir":` + notFoundIR + `},{"ir":` + anyErrorIR + `}`)))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Errors) != 2 || m.Errors[0].Status != 404 || m.Errors[1].Status != 0 {
		t.Fatalf("%+v", m.Errors)
	}
	app, err := host.NewApp(m, hosttest.NewFake(nil))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := app.ErrorPage(404, "no such <page>"); !ok || got != `<main class="err"><h1>404</h1><p>no such &lt;page&gt;</p></main>` {
		t.Fatalf("404: %v %s", ok, got)
	}
	if got, ok := app.ErrorPage(500, "boom"); !ok || got != `<main class="any">Internal Server Error</main>` {
		t.Fatalf("500: %v %s", ok, got)
	}
	// without one for the status nor one without a status: none
	m, err = host.DecodeManifest([]byte(errorPages(`{"status":404,"ir":` + notFoundIR + `}`)))
	if err != nil {
		t.Fatal(err)
	}
	app, _ = host.NewApp(m, hosttest.NewFake(nil))
	if _, ok := app.ErrorPage(403, "no"); ok {
		t.Fatal("403 has no page")
	}
	// a manifest without error pages marshals as it did
	b, _ := json.Marshal(hosttest.App())
	if strings.Contains(string(b), `"errors"`) {
		t.Fatalf("%s", b)
	}
}

func TestErrorPageErrors(t *testing.T) {
	for _, tc := range []struct{ pages, want string }{
		{`{"status":404,"ir":` + notFoundIR + `},{"status":404,"ir":` + notFoundIR + `}`, `errors[1] (404): a second error page for 404`},
		{`{"ir":` + anyErrorIR + `},{"ir":` + anyErrorIR + `}`, `errors[1]: a second error page without a status`},
		{`{"status":302,"ir":` + anyErrorIR + `}`, `errors[0]: status 302: an error page answers 400–599`},
		{`{"status":404}`, `errors[0] (404): missing "ir"`},
		{`{"status":404,"ir":` + anyErrorIR + `,"layouts":[]}`, `errors[0]: json: unknown field "layouts"`},
		{`{"ir":{"s":["<p>","</p>"],"d":[{"t":"v","p":["n"],"esc":"text"}]}}`, `errors[0].ir.d[0] (v): path n: an error page reads status, statusText and message, not "n"`},
		{`{"ir":{"s":["<p>","</p>"],"d":[{"t":"v","p":["messages"],"esc":"text"}]}}`, `an error page reads status, statusText and message, not "messages"`},
		{`{"ir":{"s":["<button","></button>"],"d":[{"t":"send","event":"Add"}]}}`, `errors[0].ir.d[0] (send)`},
	} {
		_, err := host.DecodeManifest([]byte(errorPages(tc.pages)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\ngot  %v\nwant …%s…", tc.pages, err, tc.want)
		}
	}
}
