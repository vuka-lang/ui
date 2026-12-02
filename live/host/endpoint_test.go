package host_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

func endpoints(eps string) string {
	return `{"v":0,"name":"app","routes":[{"path":"/items","component":"C"}],"components":[{"name":"C","ir":` + okIR + `,"state":{"n":{"kind":"int"}},"events":["Add"]}],"endpoints":` + eps + `}`
}

func TestDecodeEndpoints(t *testing.T) {
	m, err := host.DecodeManifest([]byte(endpoints(`[
		{"method":"GET","path":"/api/items/{id}","params":{"id":"int"}},
		{"method":"POST","path":"/api/items"},
		{"method":"POST","path":"/items"}]`)))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Endpoints) != 3 || m.Endpoints[0].Params["id"] != host.KindInt || m.Endpoints[1].Method != "POST" {
		t.Fatalf("%+v", m.Endpoints)
	}
	// a manifest without endpoints decodes as before
	if m, err := host.DecodeManifest([]byte(comp(`"state":{"n":{"kind":"int"}},"events":["Add"]`))); err != nil || m.Endpoints != nil {
		t.Fatalf("%v %+v", err, m)
	}
}

func TestDecodeEndpointErrors(t *testing.T) {
	for _, tc := range []struct{ eps, want string }{
		{`[{"method":"GET","path":"/x","extra":1}]`, `unknown field "extra"`},
		{`[{"method":"get","path":"/x"}]`, `endpoints[0]: method "get", not one of GET, POST, PUT, PATCH, DELETE`},
		{`[{"method":"OPTIONS","path":"/x"}]`, `method "OPTIONS"`},
		{`[{"method":"GET","path":"x"}]`, `endpoints[0]: path "x" doesn't start with /`},
		{`[{"method":"GET","path":"/{a}/{a}"}]`, `parameter {a} twice`},
		{`[{"method":"GET","path":"/x/{id}","params":{"id":"any"}}]`, `endpoints[0].params.id: kind "any", not string, int, float or bool`},
		{`[{"method":"GET","path":"/x/{id}","params":{"ID":"int"}}]`, `endpoints[0].params.ID: /x/{id} has no path parameter {ID}`},
		{`[{"method":"GET","path":"/x/{id}"},{"method":"GET","path":"/x/{key}"}]`, `endpoints[1]: GET /x/{key} takes the requests of GET /x/{id}, declared before it`},
		{`[{"method":"GET","path":"/items"}]`, `endpoints[0]: GET /items takes the requests of the page route /items`},
		{`[null]`, `endpoints[0]: null`},
	} {
		_, err := host.DecodeManifest([]byte(endpoints(tc.eps)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want …%s…", tc.eps, err, tc.want)
		}
	}
}

func TestBindPath(t *testing.T) {
	m, err := host.DecodeManifest([]byte(endpoints(`[{"method":"GET","path":"/api/{shop}/{id}/{ok}","params":{"id":"int","ok":"bool"}}]`)))
	if err != nil {
		t.Fatal(err)
	}
	e := m.Endpoints[0]
	vals := map[string]string{"shop": "north", "id": "42", "ok": "true"}
	got, err := e.BindPath(func(n string) string { return vals[n] })
	if err != nil || !reflect.DeepEqual(got, map[string]any{"shop": "north", "id": float64(42), "ok": true}) {
		t.Fatalf("%v %#v", err, got)
	}
	vals["id"] = "x"
	_, err = e.BindPath(func(n string) string { return vals[n] })
	var ue *host.URLError
	if !errors.As(err, &ue) || ue.StatusCode() != 404 || ue.Fields["id"] == "" {
		t.Fatalf("%v", err)
	}
}

func TestBodyBytes(t *testing.T) {
	for _, tc := range []struct {
		body string
		want string
		err  string
	}{
		{`{"kind":"json","data":{"a":[1,2]}}`, `{"a":[1,2]}`, ""},
		{`{"kind":"text","data":"héllo"}`, "héllo", ""},
		{`{"kind":"base64","data":"AAEC"}`, "\x00\x01\x02", ""},
		{`{"kind":"text","data":1}`, "", "isn't a string"},
		{`{"kind":"base64","data":"!!"}`, "", "base64 body's data"},
		{`{"kind":"xml","data":""}`, "", `body kind "xml"`},
		{`{"kind":"json"}`, "", "isn't a JSON value"},
	} {
		var b host.Body
		if err := json.Unmarshal([]byte(tc.body), &b); err != nil {
			t.Fatal(err)
		}
		got, err := b.Bytes()
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: %v, want …%s…", tc.body, err, tc.err)
			}
			continue
		}
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: %q %v", tc.body, got, err)
		}
	}
}

// The request and response frames' shapes.
func TestRequestFrames(t *testing.T) {
	b, _ := json.Marshal(host.Request{Endpoint: "/api/items/{id}", Method: "GET", URL: "/api/items/7?x=1", Params: map[string]any{"id": 7}, Query: map[string][]string{"x": {"1"}}, Headers: map[string]string{"accept": "application/json"}})
	if want := `{"endpoint":"/api/items/{id}","method":"GET","url":"/api/items/7?x=1","params":{"id":7},"query":{"x":["1"]},"headers":{"accept":"application/json"}}`; string(b) != want {
		t.Fatalf("%s", b)
	}
	var r host.Response
	if err := json.Unmarshal([]byte(`{"status":201,"headers":{"Location":"/x"},"body":{"kind":"json","data":{"id":1}}}`), &r); err != nil || r.Status != 201 || r.Body.Kind != host.BodyJSON {
		t.Fatalf("%v %+v", err, r)
	}
}
