package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

func crons(cs string) string {
	return `{"v":0,"name":"app","routes":[{"path":"/","component":"C"}],"components":[{"name":"C","ir":` + okIR + `,"state":{"n":{"kind":"int"}},"events":["Add"]}],"crons":` + cs + `}`
}

func TestDecodeCrons(t *testing.T) {
	m, err := host.DecodeManifest([]byte(crons(`[
		{"name":"sweep","spec":"*/10 * * * *","where":"jobs.sweep at jobs.py:12"},
		{"name":"jobs.report","spec":"CRON_TZ=Africa/Dar_es_Salaam 0 7 * * 1-5"},
		{"name":"Add","spec":"@every 30s"}]`)))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Crons) != 3 || m.Crons[0].Name != "sweep" || m.Crons[0].Where != "jobs.sweep at jobs.py:12" || m.Crons[2].Spec != "@every 30s" {
		t.Fatalf("%+v", m.Crons)
	}
	// a manifest without crons decodes as before
	if m, err := host.DecodeManifest([]byte(comp(`"state":{"n":{"kind":"int"}},"events":["Add"]`))); err != nil || m.Crons != nil {
		t.Fatalf("%v %+v", err, m)
	}
}

func TestDecodeCronErrors(t *testing.T) {
	for _, tc := range []struct{ cs, want string }{
		{`[{"name":"a","spec":"@hourly","extra":1}]`, `unknown field "extra"`},
		{`[{"spec":"@hourly"}]`, `crons[0]: missing "name"`},
		{`[{"name":"a b","spec":"@hourly"}]`, `crons[0] (a b): "a b" isn't a cron's name`},
		{`[{"name":"1a","spec":"@hourly"}]`, `isn't a cron's name`},
		{`[{"name":"a","spec":" "}]`, `crons[0] (a): missing "spec"`},
		{`[{"name":"a","spec":"@hourly"},{"name":"a","spec":"@daily"}]`, `crons[1] (a): a second cron named a (crons[0])`},
		{`[null]`, `crons[0]: null`},
	} {
		_, err := host.DecodeManifest([]byte(crons(tc.cs)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want …%s…", tc.cs, err, tc.want)
		}
	}
}
