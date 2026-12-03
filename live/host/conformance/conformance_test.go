package conformance

import (
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// The corpus loads, strictly, and every capability it names has cases.
func TestCorpus(t *testing.T) {
	groups, err := Load(Corpus)
	if err != nil {
		t.Fatal(err)
	}
	counts := Count(groups)
	for _, c := range Capabilities {
		if counts[c] == 0 {
			t.Errorf("capability %s has no case", c)
		}
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	t.Logf("%d groups, %d cases: %v", len(groups), total, counts)
}

// FORMAT.md documents every operation and capability the types know.
func TestFormatDocumentsTheOperations(t *testing.T) {
	doc, err := os.ReadFile("FORMAT.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range Ops {
		if !strings.Contains(string(doc), `"`+op+`"`) {
			t.Errorf("FORMAT.md doesn't document the operation %s", op)
		}
	}
}

func TestDecodeRefuses(t *testing.T) {
	const ok = `{"group":"g","capability":"pages","app":{"name":"a","pages":[{"name":"P","path":"/","markup":"<p></p>"}]},"cases":[{"name":"c","steps":[%s]}]}`
	for _, tc := range []struct{ name, src, want string }{
		{"unknown key", `{"group":"g","capability":"pages","nope":1,"app":{"name":"a"},"cases":[]}`, `unknown field "nope"`},
		{"capability", strings.Replace(strings.Replace(ok, "%s", `{"get":"/"}`, 1), `"pages"`, `"paging"`, 1), `capability "paging"`},
		{"two things", strings.Replace(ok, "%s", `{"get":"/","wait":5}`, 1), "a step does one thing, this one 2"},
		{"no socket", strings.Replace(ok, "%s", `{"event":"add","on":"a"}`, 1), `socket "a": no join named it`},
		{"no cases", `{"group":"g","capability":"pages","app":{"name":"a","pages":[]},"cases":[]}`, "no cases"},
		{"operation", strings.Replace(strings.Replace(ok, "%s", `{"get":"/"}`, 1), `"markup":"<p></p>"`, `"markup":"<p></p>","mount":[{"sett":"x"}]`, 1), "names none of"},
		{"field kind", strings.Replace(strings.Replace(ok, "%s", `{"get":"/"}`, 1), `"markup":"<p></p>"`, `"markup":"<p></p>","fields":[{"name":"n","kind":"integer"}]`, 1), `kind "integer"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(tc.src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error holding %q", err, tc.want)
			}
		})
	}
}

func TestLoadNamesTheFile(t *testing.T) {
	fsys := fstest.MapFS{"corpus/other.json": {Data: []byte(`{"group":"g","capability":"pages","app":{"name":"a","pages":[]},"cases":[{"name":"c","steps":[{"get":"/"}]}]}`)}}
	if _, err := Load(fsys); err == nil || !strings.Contains(err.Error(), `not its file's name "other"`) {
		t.Fatalf("got %v", err)
	}
	fsys = fstest.MapFS{
		"b.json": {Data: []byte(`{"group":"b","capability":"cache","app":{"name":"a","pages":[]},"cases":[{"name":"c","steps":[{"get":"/"}]}]}`)},
		"a.json": {Data: []byte(`{"group":"a","capability":"cache","app":{"name":"a","pages":[]},"cases":[{"name":"c","steps":[{"get":"/"}]}]}`)},
		"z.json": {Data: []byte(`{"group":"z","capability":"pages","app":{"name":"a","pages":[]},"cases":[{"name":"c","steps":[{"get":"/"}]}]}`)},
	}
	groups, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, g := range groups {
		names = append(names, g.Group)
	}
	if !slices.Equal(names, []string{"z", "a", "b"}) {
		t.Fatalf("order %v, want by capability then name", names)
	}
}
