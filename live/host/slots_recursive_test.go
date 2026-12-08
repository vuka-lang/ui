package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

// A markup func assigned to a name it was declared with calls itself by
// that name; without an end it is a render error, not a hang.
func recursiveIR(body string) string {
	return `{"s":["<ul>","","","</ul>"],"d":[
		{"t":"let","name":"tree","x":{"lit":null}},
		{"t":"let","name":"tree","set":true,"x":{"slot":{"let":["c"],"tree":` + body + `}}},
		{"t":"for","over":["items"],"as":"it","key":null,"tree":{"s":["",""],"d":[{"t":"cslot","p":["tree"],"args":[{"p":["it"]}]}]}}]}`
}

func TestSlotCallsItself(t *testing.T) {
	ir := recursiveIR(`{"s":["<li>","","</li>"],"d":[{"t":"v","p":["c","name"],"esc":"text"},
		{"t":"for","over":["c","kids"],"as":"k","key":null,"tree":{"s":["",""],"d":[{"t":"cslot","p":["tree"],"args":[{"p":["k"]}]}]}}]}`)
	m := templatesManifest(ir, `[]`)
	tr := renderPage(t, m, `{"title":"T","items":[{"name":"a","kids":[{"name":"b","kids":[]},{"name":"c","kids":[{"name":"d","kids":[]}]}]}]}`)
	if got, want := html(tr), `<ul><li>a<li>b</li><li>c<li>d</li></li></li></ul>`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestSlotCallingItselfWithoutEndFails(t *testing.T) {
	ir := recursiveIR(`{"s":["<i>","</i>"],"d":[{"t":"cslot","p":["tree"],"args":[{"p":["c"]}]}]}`)
	m, err := host.DecodeManifest([]byte(templatesManifest(ir, `[]`)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = host.Render(m.Components[0].IR, state(t, `{"title":"T","items":[{"name":"a"}]}`), "c1")
	if err == nil || !strings.Contains(err.Error(), "without end") {
		t.Fatalf("an endless markup func: %v", err)
	}
}

// Funcs declared before either is assigned call each other.
func TestSlotsCallEachOther(t *testing.T) {
	ir := `{"s":["<p>","","","","","</p>"],"d":[
		{"t":"let","name":"a","x":{"lit":null}},
		{"t":"let","name":"b","x":{"lit":null}},
		{"t":"let","name":"a","set":true,"x":{"slot":{"let":["n"],"tree":{"s":["<i>","","</i>"],"d":[{"t":"v","p":["n"],"esc":"text"},{"t":"if","c":{"op":"<","args":[{"p":["n"]},{"lit":3}]},"then":{"s":["",""],"d":[{"t":"cslot","p":["b"],"args":[{"op":"+","args":[{"p":["n"]},{"lit":1}]}]}]},"else":null}]}}}},
		{"t":"let","name":"b","set":true,"x":{"slot":{"let":["n"],"tree":{"s":["<b>","","</b>"],"d":[{"t":"v","p":["n"],"esc":"text"},{"t":"if","c":{"op":"<","args":[{"p":["n"]},{"lit":3}]},"then":{"s":["",""],"d":[{"t":"cslot","p":["a"],"args":[{"op":"+","args":[{"p":["n"]},{"lit":1}]}]}]},"else":null}]}}}},
		{"t":"cslot","p":["a"],"args":[{"lit":0}]}]}`
	tr := renderPage(t, templatesManifest(ir, `[]`), `{"title":"T","items":[]}`)
	if got, want := html(tr), `<p><i>0<b>1<i>2<b>3</b></i></b></i></p>`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
