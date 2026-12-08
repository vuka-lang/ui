package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

func TestServerOperations(t *testing.T) {
	st := `{"n":7,"m":2,"f":2.5,"z":0,"l":["a","b","c"],"o":{"k":"v","1":"one"},"s":"AB","no":null,"rows":[{"name":"x"},{"name":"y"}]}`
	for _, tc := range []struct{ x, want string }{
		{`{"op":"*","args":[{"p":["n"]},{"p":["m"]}]}`, "14"},
		{`{"op":"*","args":[{"p":["f"]},{"lit":2}]}`, "5"},
		{`{"op":"/","args":[{"p":["n"]},{"p":["m"]}]}`, "3"},
		{`{"op":"/","args":[{"lit":-7},{"lit":2}]}`, "-3"},
		{`{"op":"/","args":[{"p":["f"]},{"lit":2}]}`, "1.25"},
		{`{"op":"%","args":[{"p":["n"]},{"p":["m"]}]}`, "1"},
		{`{"op":"%","args":[{"lit":-7},{"lit":3}]}`, "-1"},
		{`{"op":"index","args":[{"p":["l"]},{"lit":1}]}`, "b"},
		{`{"op":"index","args":[{"p":["l"]},{"op":"-","args":[{"op":"len","args":[{"p":["l"]}]},{"lit":1}]}]}`, "c"},
		{`{"op":"index","args":[{"p":["o"]},{"lit":"k"}]}`, "v"},
		{`{"op":"index","args":[{"p":["o"]},{"lit":1}]}`, "one"},
		{`{"op":"index","args":[{"p":["o"]},{"lit":"nope"}]}`, ""},
		{`{"op":"index","args":[{"p":["no"]},{"lit":"nope"}]}`, ""},
		{`{"op":"index","args":[{"p":["s"]},{"lit":0}]}`, "65"},
		{`{"op":"index","args":[{"op":"index","args":[{"p":["rows"]},{"lit":1}]},{"lit":"name"}]}`, "y"},
		{`{"op":"index","args":[{"op":"list","args":[{"lit":"p"},{"p":["l","0"]}]},{"lit":1}]}`, "a"},
		{`{"op":"index","args":[{"op":"object","args":[{"lit":"a"},{"p":["n"]}]},{"lit":"a"}]}`, "7"},
		{`{"op":"+","args":[{"lit":"n="},{"op":"*","args":[{"p":["n"]},{"lit":2}]}]}`, "n=14"},
	} {
		tr, err := host.Render(exprTree(t, tc.x), state(t, st), "")
		if err != nil {
			t.Errorf("%s: %v", tc.x, err)
			continue
		}
		if got := html(tr); got != "<p>"+tc.want+"</p>" {
			t.Errorf("%s: %s, want <p>%s</p>", tc.x, got, tc.want)
		}
	}
}

func TestServerOperationErrors(t *testing.T) {
	st := `{"n":7,"z":0,"f":2.5,"l":["a"],"s":"x"}`
	for _, tc := range []struct{ x, want string }{
		{`{"op":"/","args":[{"p":["n"]},{"p":["z"]}]}`, "integer divide by zero"},
		{`{"op":"%","args":[{"p":["n"]},{"p":["z"]}]}`, "integer divide by zero"},
		{`{"op":"%","args":[{"p":["f"]},{"lit":2}]}`, "takes two whole numbers"},
		{`{"op":"*","args":[{"p":["s"]},{"lit":2}]}`, "*: takes two numbers, not a string and a number"},
		{`{"op":"index","args":[{"p":["l"]},{"lit":1}]}`, "index out of range [1] with length 1"},
		{`{"op":"index","args":[{"p":["l"]},{"lit":-1}]}`, "index out of range [-1] with length 1"},
		{`{"op":"index","args":[{"p":["l"]},{"lit":"a"}]}`, "a list's position is a whole number"},
		{`{"op":"index","args":[{"p":["n"]},{"lit":0}]}`, "reads a list, a string or an object"},
	} {
		_, err := host.Render(exprTree(t, tc.x), state(t, st), "")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.x, err, tc.want)
		}
	}
}

func TestServerOperandErrors(t *testing.T) {
	for _, tc := range []struct{ ir, want string }{
		{`{"s":["",""],"d":[{"t":"expr","x":{"op":"index","args":[{"lit":1}]},"esc":"text"}]}`, "index takes 2 operands"},
		{`{"s":["",""],"d":[{"t":"expr","x":{"op":"object","args":[{"lit":"a"}]},"esc":"text"}]}`, "args"},
		{`{"s":["",""],"d":[{"t":"let","name":"ctx","x":{"lit":1}}]}`, "isn't a name a statement binds"},
		{`{"s":["<p","></p>"],"d":[{"t":"for","over":["a"],"as":"x","index":"x","tree":{"s":[""],"d":[]}}]}`, "isn't a name another than the item's"},
	} {
		_, err := host.DecodeTree([]byte(tc.ir))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.ir, err, tc.want)
		}
	}
	for _, c := range []struct{ ir, want string }{
		{`{"s":["<p>","</p>"],"d":[{"t":"bind","x":{"op":"*","args":[{"lit":1},{"lit":2}]}}]}`, "the server's operation"},
		{`{"s":["<p>","</p>"],"d":[{"t":"let","name":"x","set":true,"x":{"lit":1}}]}`, "x is no name bound by a let or a loop"},
		{`{"s":["<p>","","</p>"],"d":[{"t":"let","name":"x","x":{"lit":1}},{"t":"v","p":["x"],"esc":"text"}]}`, ""},
		{`{"s":["<p>","","</p>"],"d":[{"t":"v","p":["x"],"esc":"text"},{"t":"let","name":"x","x":{"lit":1}}]}`, "state declares no field"},
		{`{"s":["<p>","","</p>"],"d":[{"t":"if","c":["a"],"then":{"s":["",""],"d":[{"t":"let","name":"x","x":{"lit":1}}]},"else":null},{"t":"v","p":["x"],"esc":"text"}]}`, "state declares no field"},
	} {
		_, err := host.DecodeManifest([]byte(`{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + c.ir + `,"state":{"a":{"kind":"bool"}},"events":[]}]}`))
		if c.want == "" && err != nil {
			t.Errorf("%s: %v", c.ir, err)
		}
		if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", c.ir, err, c.want)
		}
	}
}

func TestLetAndLoopIndex(t *testing.T) {
	for _, tc := range []struct{ name, ir, st, want string }{
		{"a let binds for the rest of its tree",
			`{"s":["<p>","|","|","</p>"],"d":[{"t":"let","name":"n","x":{"op":"len","args":[{"p":["l"]}]}},{"t":"v","p":["n"],"esc":"text"},{"t":"let","name":"n","x":{"op":"*","args":[{"p":["n"]},{"lit":10}]}}]}`,
			`{"l":[1,2,3]}`, "<p>|3|</p>"},
		{"a let reads what it binds",
			`{"s":["<p>","","</p>"],"d":[{"t":"let","name":"o","x":{"op":"object","args":[{"lit":"a"},{"p":["n"]}]}},{"t":"expr","x":{"p":["o","a"]},"esc":"text"}]}`,
			`{"n":4}`, "<p>4</p>"},
		{"x = 2 shows where it stands",
			`{"s":["","<p>","</p>","<p>","</p>"],"d":[{"t":"let","name":"x","x":{"lit":1}},{"t":"v","p":["x"],"esc":"text"},{"t":"let","name":"x","set":true,"x":{"lit":2}},{"t":"v","p":["x"],"esc":"text"}]}`,
			`{}`, "<p>1</p><p>2</p>"},
		{"an assignment in a branch changes the outer name, a binding stays inside it",
			`{"s":["","","<p>","</p>"],"d":[{"t":"let","name":"x","x":{"lit":1}},{"t":"if","c":[ "t"],"then":{"s":["","",""],"d":[{"t":"let","name":"x","set":true,"x":{"lit":5}},{"t":"let","name":"y","x":{"lit":9}}]},"else":null},{"t":"v","p":["x"],"esc":"text"}]}`,
			`{"t":true}`, "<p>5</p>"},
		{"a loop's index",
			`{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["l"],"as":"it","index":"i","tree":{"s":["<li>","|","</li>"],"d":[{"t":"expr","x":{"op":"+","args":[{"p":["i"]},{"lit":1}]},"esc":"text"},{"t":"v","p":["it"],"esc":"text"}]}}]}`,
			`{"l":["a","b"]}`, "<ul><li>1|a</li><li>2|b</li></ul>"},
		{"a let in a loop's body ends each pass",
			`{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["l"],"as":"it","tree":{"s":["<li>","","</li>"],"d":[{"t":"let","name":"d","x":{"op":"*","args":[{"p":["it"]},{"lit":2}]}},{"t":"v","p":["d"],"esc":"text"}]}}]}`,
			`{"l":[1,2]}`, "<ul><li>2</li><li>4</li></ul>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, err := host.Render(decode(t, tc.ir), state(t, tc.st), "")
			if err != nil {
				t.Fatal(err)
			}
			if got := html(tr); got != tc.want {
				t.Fatalf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}
