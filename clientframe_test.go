package ui_test

import (
	"context"
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/uigen"
)

// A program's frames are served compiled against their templates' plans:
// the statics the renderer writes around each dynamic; a value the
// server renders goes in the mount, written where its template puts it.
func TestClientFrames(t *testing.T) {
	p := uigen.ClientProgram(`{"v":1,"p":["Open"],"st":[],"s":[["if",[[["p","Open"],{"tpl":0,"h":[["h",["p","Open"]],["k",0]]}],[null,null]]]]}`,
		`<button disabled={uigen.ClientHole(0, open)} title={x} data-vk-br="c0.0">go</button>`)
	open := true
	arm := ui.HTML(`<button disabled={uigen.ClientHole(0, open)} title={x} data-vk-br="c0.0">go</button>`, open, `a "b"`)
	m := uigen.ClientMount(p, open, `a "b"`)
	out, err := ui.String(context.Background(), ui.HTML(`<div data-vk-c={m}>{uigen.ClientFrame(0, arm)}</div>`, m, uigen.ClientFrame(0, arm)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `<!--vk-c:0--><button disabled title="a &#34;b&#34;" data-vk-br="c0.0">go</button><!--/vk-c-->`) {
		t.Errorf("render: %s", out)
	}
	var mount struct {
		C string
		K []string
	}
	json.Unmarshal([]byte(html.UnescapeString(regexp.MustCompile(`data-vk-c="([^"]*)"`).FindStringSubmatch(out)[1])), &mount)
	if len(mount.K) != 1 || mount.K[0] != ` title="a &#34;b&#34;"` {
		t.Errorf("mount values: %q", mount.K)
	}
	src, _ := ui.ClientProgram(mount.C)
	var prog struct{ S []json.RawMessage }
	json.Unmarshal(src, &prog)
	if want := `["if",[[["p","Open"],{"d":[["a","disabled",["p","Open"]],["k",0]],"s":["\u003cbutton",""," data-vk-br=\"c0.0\"\u003ego\u003c/button\u003e"]}],[null,null]]]`; string(prog.S[0]) != want {
		t.Errorf("frame:\n got %s\nwant %s", prog.S[0], want)
	}
}

// A program's derived twins (hd) are served as written, frames or not.
func TestClientDerivedTwins(t *testing.T) {
	hd := `"hd":{"example.com/app.Plural":[["0"],["?",["==",["l","0"],1],"one","many"]]}`
	p := uigen.ClientProgram(`{"v":1,"p":["Open"],"st":[],"h":["example.com/app.Plural"],"s":[["if",[[["p","Open"],{"tpl":0,"h":[["h",["call","example.com/app.Plural",1]]]}],[null,null]]]],`+hd+`}`,
		`<b title={uigen.ClientHole(0, x)}>go</b>`)
	m := uigen.ClientMount(p, true)
	out, err := ui.String(context.Background(), ui.HTML(`<div data-vk-c={m}></div>`, m))
	if err != nil {
		t.Fatal(err)
	}
	var mount struct{ C string }
	json.Unmarshal([]byte(html.UnescapeString(regexp.MustCompile(`data-vk-c="([^"]*)"`).FindStringSubmatch(out)[1])), &mount)
	src, _ := ui.ClientProgram(mount.C)
	if !strings.Contains(string(src), hd) {
		t.Errorf("program without its derived twins:\n%s", src)
	}
}
