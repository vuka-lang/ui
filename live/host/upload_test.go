package host_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

// upComp is a manifest of one component C whose IR is ir and whose state
// is state.
func upComp(ir, state string) string {
	return `{"v":0,"name":"app","routes":[],"components":[{"name":"C","ir":` + ir + `,"state":{` + state + `},"events":["Add"]}]}`
}

const upIR = `{"s":["<form>","</form>"],"d":[{"t":"upload","field":"f"}]}`

func TestDecodeUploads(t *testing.T) {
	m := hosttest.UploadApp()
	f := m.Components[0].State["avatar"]
	if f.Kind != host.KindUpload || f.Accept != "image/*" || f.MaxSize != 2048 || f.MaxEntries != 0 {
		t.Fatalf("avatar: %+v", f)
	}
	b, _ := json.Marshal(m.Components[0].State["docs"])
	if string(b) != `{"kind":"upload","max_entries":2}` {
		t.Fatalf("docs: %s", b)
	}
	tr, err := host.DecodeTree([]byte(`{"s":["<form>","</form>"],"d":[{"t":"upload","field":"f","class":"wide"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(tr.D); string(b) != `[{"t":"upload","field":"f","class":"wide"}]` {
		t.Fatalf("round trip: %s", b)
	}
}

func TestDecodeUploadErrors(t *testing.T) {
	for _, tc := range []struct{ m, want string }{
		{upComp(upIR, `"f":{"kind":"string","accept":"image/*"}`), `state.f: accept, max_size and max_entries are an upload field's, and this one is string`},
		{upComp(upIR, `"f":{"kind":"upload","url":"f"}`), `state.f: an upload field binds from no URL parameter`},
		{upComp(upIR, `"f":{"kind":"upload","max_size":-1}`), `state.f: max_size -1`},
		{upComp(upIR, `"f":{"kind":"upload","max_entries":-2}`), `state.f: max_entries -2`},
		{upComp(upIR, `"f":{"kind":"int"}`), `ir.d[0] (upload): f is a int field, and an upload control is an upload field's`},
		{upComp(upIR, `"g":{"kind":"upload"}`), `ir.d[0] (upload): the component's state declares no field "f"`},
		{upComp(`{"s":["<form","></form>"],"d":[{"t":"upload","field":"f"}]}`, `"f":{"kind":"upload"}`), `ir.d[0] (upload): an upload control renders between tags, not the start tag <form>`},
		{upComp(`{"s":["<ul>","</ul>"],"d":[{"t":"for","over":["xs"],"as":"x","tree":{"s":["<li>","</li>"],"d":[{"t":"upload","field":"f"}]}}]}`, `"f":{"kind":"upload"},"xs":{"kind":"any"}`), `an upload control inside a for`},
		{`{"v":0,"name":"app","routes":[],"components":[],"templates":[{"name":"T","params":[{"name":"x","kind":"any"}],"children":false,` +
			`"ir":{"s":["<i>","</i>"],"d":[{"t":"upload","field":"x"}]}}]}`, `template T has no upload control`},
		{upComp(`{"s":["<p>","</p>"],"d":[{"t":"upload","field":"f","name":"x"}]}`, `"f":{"kind":"upload"}`), `ir.d[0] (upload): unknown field "name"`},
		{upComp(`{"s":["<p>","</p>"],"d":[{"t":"upload","field":"a.b"}]}`, `"f":{"kind":"upload"}`), `ir.d[0] (upload).field: "a.b" isn't a state field's name`},
	} {
		_, err := host.DecodeManifest([]byte(tc.m))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s:\n  got  %v\n  want …%s…", tc.m, err, tc.want)
		}
	}
}

// A host's state never carries an upload field: the engine keeps it.
func TestHostStateNoUploads(t *testing.T) {
	f := hosttest.NewFake(map[string]hosttest.Behavior{"Upload": {
		Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
			st["avatar"] = "mine"
			return st, nil, nil
		},
	}})
	app, err := host.NewApp(hosttest.UploadApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	s, err := app.NewSession(t.Context(), "/upload")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Render(); err == nil || !strings.Contains(err.Error(), `Upload's state has "avatar", an upload field: the engine keeps it`) {
		t.Fatalf("mount: %v", err)
	}
}
