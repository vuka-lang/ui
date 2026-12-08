package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

// A prop of markup the caller trusts: the caller hands a state field of
// kind html, the template writes it as is where any other string would be
// escaped.
const articleTemplate = `{"name":"components.Article","params":[{"name":"Body","kind":"html"},{"name":"Note","kind":"any"}],"children":false,
	"ir":{"s":["<div>","</div><i>","</i><u>","</u>"],"d":[
		{"t":"v","p":["Body"],"esc":"html"},
		{"t":"v","p":["Note"],"esc":"text"},
		{"t":"call","component":"components.Quote","args":{"Body":{"p":["Body"]}},"children":null}]}}`

const quoteTemplate = `{"name":"components.Quote","params":[{"name":"Body","kind":"html"}],"children":false,
	"ir":{"s":["<q>","</q>"],"d":[{"t":"v","p":["Body"],"esc":"text"}]}}`

func htmlManifest(args string) string {
	return `{"v":0,"name":"app","routes":[{"path":"/","component":"Page"}],
	"components":[{"name":"Page","ir":{"s":["<main>","</main>"],"d":[{"t":"call","component":"components.Article","args":{` + args + `},"children":null}]},
	"state":{"body":{"kind":"html"},"plain":{"kind":"string"}}}],
	"templates":[` + articleTemplate + `,` + quoteTemplate + `]}`
}

func TestHTMLPropWritesMarkupAsIs(t *testing.T) {
	m := htmlManifest(`"Body":{"p":["body"]},"Note":{"p":["plain"]}`)
	tr := renderPage(t, m, `{"body":"<b>hi</b>","plain":"<b>x</b>"}`)
	want := `<main><div><b>hi</b></div><i>&lt;b&gt;x&lt;/b&gt;</i><u><q><b>hi</b></q></u></main>`
	if got := html(tr); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestHTMLPropRefusesWhatIsNoMarkOfTrust(t *testing.T) {
	for _, c := range []struct{ name, args, want string }{
		{"a plain string field", `"Body":{"p":["plain"]},"Note":{"lit":null}`, "kind html"},
		{"a number", `"Body":{"lit":3},"Note":{"lit":null}`, "string literal"},
		{"an expression with a plain field", `"Body":{"op":"+","args":[{"p":["body"]},{"p":["plain"]}]},"Note":{"lit":null}`, "holds something else"},
		{"an expression that isn't a concatenation", `"Body":{"op":"len","args":[{"p":["body"]}]},"Note":{"lit":null}`, "holds something else"},
		{"a call of a method the component doesn't say returns markup", `"Body":{"call":"Title","self":true,"args":[]},"Note":{"lit":null}`, "holds something else"},
	} {
		_, err := host.DecodeManifest([]byte(htmlManifest(c.args)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if _, err := host.DecodeManifest([]byte(htmlManifest(`"Body":{"lit":null},"Note":{"lit":null}`))); err != nil {
		t.Errorf("none: %v", err)
	}
	m := htmlManifest(`"Body":{"lit":"<b>lit</b>"},"Note":{"lit":null}`)
	if got := html(renderPage(t, m, `{"body":"","plain":""}`)); !strings.Contains(got, "<div><b>lit</b></div>") {
		t.Errorf("a literal the author wrote is markup: %s", got)
	}
}

func TestHTMLPropTakesAnExpressionOfMarkup(t *testing.T) {
	m := htmlManifest(`"Body":{"op":"+","args":[{"op":"+","args":[{"lit":"<i>"},{"p":["body"]}]},{"lit":"</i>"}]},"Note":{"lit":null}`)
	if got := html(renderPage(t, m, `{"body":"<b>hi</b>","plain":""}`)); !strings.Contains(got, "<div><i><b>hi</b></i></div>") {
		t.Errorf("a concatenation of markup is markup: %s", got)
	}
	call := strings.Replace(htmlManifest(`"Body":{"call":"Title","self":true,"args":[]},"Note":{"lit":null}`), `"state":{"body"`, `"html_methods":["Title"],"state":{"body"`, 1)
	if _, err := host.DecodeManifest([]byte(call)); err != nil {
		t.Errorf("a method the component says returns markup: %v", err)
	}
}
