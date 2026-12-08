package host_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
)

// A loop whose key is [] — present and empty — keys each item by its own
// value: the item is the identity, a list of scalars. An object item keys
// by its canonical JSON, and a null item makes the list pair by position.
func TestRenderScalarKeys(t *testing.T) {
	ir := decode(t, `{"s":["<ul>","</ul>"],"d":[
		{"t":"for","over":["names"],"as":"n","key":[],"tree":{"s":["<li>","</li>"],"d":[{"t":"v","p":["n"],"esc":"text"}]}}]}`)
	tr, err := host.Render(ir, state(t, `{"names":["Alpha","Beta",7,true]}`), "")
	if err != nil {
		t.Fatal(err)
	}
	checkAligned(t, tr)
	if got := html(tr); got != `<ul><li data-vk-key="Alpha">Alpha</li><li data-vk-key="Beta">Beta</li><li data-vk-key="7">7</li><li data-vk-key="true">true</li></ul>` {
		t.Fatalf("got %s", got)
	}
	l := tr.Dyn[0].(*ui.TreeList)
	if strings.Join(l.Keys, ",") != "string=Alpha,string=Beta,int=7,bool=true" {
		t.Fatalf("keys %q", l.Keys)
	}

	// an object item keys by its whole (canonical) value
	tr, err = host.Render(ir, state(t, `{"names":[{"a":1},{"b":2}]}`), "")
	if err != nil {
		t.Fatal(err)
	}
	l = tr.Dyn[0].(*ui.TreeList)
	if strings.Join(l.Keys, ",") != `json={"a":1},json={"b":2}` {
		t.Fatalf("object keys %q", l.Keys)
	}

	// a null item has no key: the whole list pairs by position
	tr, err = host.Render(ir, state(t, `{"names":["Alpha",null]}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if keys := tr.Dyn[0].(*ui.TreeList).Keys; keys != nil {
		t.Fatalf("a list with a null item: keys %q", keys)
	}
}

// "key": [] survives a decode → marshal round trip (omitempty must not
// drop it back to an unkeyed loop), and null still decodes as no key.
func TestItemKeyRoundTrip(t *testing.T) {
	src := `{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["xs"],"as":"x","key":[],"tree":{"s":["<li>","</li>"],"d":[{"t":"v","p":["x"],"esc":"text"}]}}]}`
	j, err := json.Marshal(decode(t, src))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(j), `"key":[]`) {
		t.Fatalf("the empty key didn't survive the round trip: %s", j)
	}
	back, err := host.Render(decode(t, string(j)), state(t, `{"xs":["a"]}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if keys := back.Dyn[0].(*ui.TreeList).Keys; strings.Join(keys, ",") != "string=a" {
		t.Fatalf("keys %q", keys)
	}
	if _, err := host.DecodeTree([]byte(`{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["xs"],"as":"x","key":null,"tree":{"s":["x"],"d":[]}}]}`)); err != nil {
		t.Fatalf("a null key: %v", err)
	}
}

// Rendering a value is strict about member reads: a member of a scalar, a
// member an object doesn't have, and a named member of a list fail the
// render naming the path, the node's template position (its "at") and the
// value — never a silent empty spot. Null still renders as nothing.
func TestRenderStrictReads(t *testing.T) {
	for _, tc := range []struct {
		name, ir, state, want string
	}{
		{"member of a string",
			`{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["items","all"],"as":"item","tree":{"s":["<li>","</li>"],"d":[{"t":"v","p":["item","name"],"esc":"text","at":"pages/index.vuka.html:3"}]}}]}`,
			`{"items":{"all":["Alpha","Beta"]}}`,
			`value item.name (pages/index.vuka.html:3): item is a string ("Alpha"), which has no member "name"`},
		{"missing member of an object",
			`{"s":["<p>","</p>"],"d":[{"t":"v","p":["user","nmae"],"esc":"text","at":"pages/user.vuka.html:2"}]}`,
			`{"user":{"name":"Ann"}}`,
			`value user.nmae (pages/user.vuka.html:2): user is an object with no member "nmae", did you mean name?`},
		{"named member of a list",
			`{"s":["<p>","</p>"],"d":[{"t":"v","p":["items","name"],"esc":"text"}]}`,
			`{"items":["a"]}`,
			`value items.name: items is a list, which has no member "name"`},
		{"a concat's part",
			`{"s":["<a href=\"/u/","\"></a>"],"d":[{"t":"cat","parts":[{"lit":"u-"},{"p":["user","slug"]}],"at":"pages/user.vuka.html:4"}]}`,
			`{"user":{"name":"Ann"}}`,
			`concat (pages/user.vuka.html:4): user is an object with no member "slug"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := host.Render(decode(t, tc.ir), state(t, tc.state), "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got  %v\nwant …%s…", err, tc.want)
			}
		})
	}

	// null is the host's explicit "no value": it renders as nothing, and
	// members read through it read as nothing
	ir := decode(t, `{"s":["<p>","/","</p>"],"d":[
		{"t":"v","p":["user","name"],"esc":"text"},
		{"t":"v","p":["user","name","first"],"esc":"text"}]}`)
	tr, err := host.Render(ir, state(t, `{"user":{"name":null}}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := html(tr); got != `<p>/</p>` {
		t.Fatalf("null renders %s", got)
	}
}
