package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

func jobs(js string) string {
	return `{"v":0,"name":"app","routes":[{"path":"/","component":"C"}],"components":[{"name":"C","ir":` + okIR + `,"state":{"n":{"kind":"int"}},"events":["Add"]}],"jobs":` + js + `}`
}

func TestDecodeJobs(t *testing.T) {
	m, err := host.DecodeManifest([]byte(jobs(`[
		{"name":"send","queue":"mail","retries":2,"timeout":30,"unique":60,"where":"mailer.send at mailer.py:12"},
		{"name":"mailer.digest"},
		{"name":"Add"}]`)))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Jobs) != 3 || m.Jobs[0].Name != "send" || m.Jobs[0].Queue != "mail" || m.Jobs[0].Retries != 2 ||
		m.Jobs[0].Timeout != 30 || m.Jobs[0].Unique != 60 || m.Jobs[0].Where != "mailer.send at mailer.py:12" {
		t.Fatalf("%+v", m.Jobs[0])
	}
	if q := m.Jobs[1].JobQueue(); q != "default" {
		t.Fatalf("JobQueue() = %q", q)
	}
	if qs := m.Queues(); len(qs) != 2 || qs[0] != "default" || qs[1] != "mail" {
		t.Fatalf("Queues() = %v", qs)
	}
	// a manifest without jobs decodes as before
	if m, err := host.DecodeManifest([]byte(comp(`"state":{"n":{"kind":"int"}},"events":["Add"]`))); err != nil || m.Jobs != nil {
		t.Fatalf("%v %+v", err, m)
	}
}

func TestDecodeJobErrors(t *testing.T) {
	for _, tc := range []struct{ js, want string }{
		{`[{"name":"a","extra":1}]`, `unknown field "extra"`},
		{`[{}]`, `jobs[0]: missing "name"`},
		{`[{"name":"a b"}]`, `jobs[0] (a b): "a b" isn't a job's name`},
		{`[{"name":"1a"}]`, `isn't a job's name`},
		{`[{"name":"a","queue":"q q"}]`, `queue "q q" isn't a queue's name`},
		{`[{"name":"a","retries":-1}]`, `retries -1, not 0 to 100`},
		{`[{"name":"a","timeout":-2}]`, `timeout -2, not a number of seconds`},
		{`[{"name":"a","unique":-2}]`, `unique -2, not a number of seconds`},
		{`[{"name":"a"},{"name":"a"}]`, `jobs[1] (a): a second job named a (jobs[0])`},
		{`[null]`, `jobs[0]: null`},
	} {
		_, err := host.DecodeManifest([]byte(jobs(tc.js)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want …%s…", tc.js, err, tc.want)
		}
	}
}
