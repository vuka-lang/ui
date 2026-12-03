package host_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

// readsManifest is an app with a database and two pages: /orders lists
// orders by a status bound from the URL, /orders/{id} shows one order,
// its fields filled by its read's columns; comps replaces the components'
// reads and mount when given.
func readsManifest(db, listReads, oneReads, oneMount string) string {
	return `{"v":0,"name":"shop",` + db + `
	"routes":[{"path":"/orders","component":"Orders","cache":{"ttl":60}},{"path":"/orders/{id}","component":"Order"}],
	"components":[
		{"name":"Orders","ir":{"s":["<p>","</p>"],"d":[{"t":"v","p":["status"],"esc":"text"}]},
		 "state":{"status":{"kind":"string","url":"status"},"orders":{"kind":"any"},"n":{"kind":"int"},"later":{"kind":"any"}},
		 "deferred":{"slow":{"fields":["later"]}},"events":["Ship"]` + listReads + `},
		{"name":"Order","ir":{"s":["<p>","</p>"],"d":[{"t":"v","p":["status"],"esc":"text"}]},
		 "state":{"id":{"kind":"int","url":"id"},"total":{"kind":"float"},"status":{"kind":"string"}},"events":[]` + oneReads + oneMount + `}]}`
}

const (
	dbOK      = `"db":{"dir":"/srv/app"},"config":[{"section":"db","fields":{"url":"string","pool_size":"int"}}],`
	listReads = `,"reads":[{"name":"orders","sql":"select id, total from orders where status = :status and owner = :me order by id limit :n","into":"orders",
		"params":{"status":{"field":"status","default":"open"},"me":{"visitor":"user.id"},"n":{"config":"shop.page"}},"where":"orders.vuka.html:3"}]`
	oneReads = `,"reads":[{"name":"load","sql":"select id, total, status from orders where id = :id","params":{"id":{"field":"id"}},"one":true}]`
	oneMount = `,"mount":{"state":{"total":0,"status":""},"subscribe":["orders"]}`
)

func TestDecodeReads(t *testing.T) {
	m, err := host.DecodeManifest([]byte(readsManifest(dbOK, listReads, oneReads, oneMount)))
	if err != nil {
		t.Fatal(err)
	}
	if m.DB == nil || m.DB.Dir != "/srv/app" || !m.HasReads() {
		t.Fatalf("db: %+v", m.DB)
	}
	list, one := m.Components[0], m.Components[1]
	r := list.Reads[0]
	if r.Into != "orders" || r.One || r.Where != "orders.vuka.html:3" || strings.Join(r.Placeholders(), ",") != "status,me,n" {
		t.Fatalf("%+v %v", r, r.Placeholders())
	}
	if p := r.Params["status"]; p.Field != "status" || p.Default != "open" {
		t.Fatalf("%+v", p)
	}
	if !list.ReadsVisitor() || one.ReadsVisitor() {
		t.Fatal("ReadsVisitor")
	}
	if !m.CachedPerVisitor(m.Routes[0]) {
		t.Fatal("a cached page whose reads bind the visitor is kept per visitor")
	}
	if one.Mount == nil || one.Mount.State["total"] != float64(0) || one.Mount.Subscribe[0] != "orders" {
		t.Fatalf("%+v", one.Mount)
	}
	// a manifest without reads marshals as it did
	b, _ := json.Marshal(&host.Manifest{Name: "x"})
	if strings.Contains(string(b), "db") {
		t.Fatalf("%s", b)
	}
}

func TestDecodeReadsErrors(t *testing.T) {
	for _, tc := range []struct{ db, list, one, mount, want string }{
		{"", listReads, "", "", `components[0] (Orders).reads: the manifest declares no database ("db")`},
		{`"db":{},`, "", "", "", `db: the manifest's config declares no [db] section`},
		{`"db":{},"config":[{"section":"db","fields":{"url":"int"}}],`, "", "", "", `config [db] declares url as "int"`},
		{dbOK, `,"reads":[{"name":"x","sql":"delete from orders","into":"orders"}]`, "", "", `reads[0] (x).sql: DELETE: a read is a SELECT`},
		{dbOK, `,"reads":[{"name":"x","sql":"select 1; select 2","into":"orders"}]`, "", "", `one statement`},
		{dbOK, `,"reads":[{"name":"x","sql":"select * from t where a = ?","into":"orders"}]`, "", "", `? at byte 26: write a parameter as :name`},
		{dbOK, `,"reads":[{"name":"x","sql":"select * from t where a = $1","into":"orders"}]`, "", "", `write a parameter as :name`},
		{dbOK, `,"reads":[{"name":"x","sql":"select 'it''s","into":"orders"}]`, "", "", `an unterminated '`},
		{dbOK, `,"reads":[{"name":"x","sql":"select :a","into":"orders"}]`, "", "", `the sql binds :a, which params doesn't give`},
		{dbOK, `,"reads":[{"name":"x","sql":"select 1","into":"orders","params":{"a":{"config":"x"}}}]`, "", "", `params.a: the sql binds no :a`},
		{dbOK, `,"reads":[{"name":"x","sql":"select :a","into":"orders","params":{"a":{}}}]`, "", "", `a parameter is one of`},
		{dbOK, `,"reads":[{"name":"x","sql":"select :a","into":"orders","params":{"a":{"field":"n"}}}]`, "", "", `n binds from no URL`},
		{dbOK, `,"reads":[{"name":"x","sql":"select :a","into":"orders","params":{"a":{"field":"statsu"}}}]`, "", "", `no field "statsu", did you mean status?`},
		{dbOK, `,"reads":[{"name":"x","sql":"select :a","into":"orders","params":{"a":{"visitor":"user.name"}}}]`, "", "", `not id, user.id or values.<key>`},
		{dbOK, `,"reads":[{"name":"x","sql":"select :a","into":"orders","params":{"a":{"config":"x","default":1}}}]`, "", "", `a default is a field's`},
		{dbOK, `,"reads":[{"name":"x","sql":"select 1"}]`, "", "", `a read without into fills the fields its columns name from one row`},
		{dbOK, `,"reads":[{"name":"x","sql":"select 1","into":"n"}]`, "", "", `n is an int: the rows fill a field of kind any`},
		{dbOK, `,"reads":[{"name":"x","sql":"select 1","into":"status"}]`, "", "", `status binds from the URL`},
		{dbOK, `,"reads":[{"name":"x","sql":"select 1","into":"later"}]`, "", "", `later is deferred in slow`},
		{dbOK, `,"reads":[{"name":"x","sql":"select 1","into":"orders"},{"name":"y","sql":"select 1","into":"orders"}]`, "", "", `orders is read into by x too`},
		{dbOK, `,"reads":[{"name":"x","sql":"select 1","into":"orders"},{"name":"x","sql":"select 1","one":true}]`, "", "", `a second read named x`},
		{dbOK, `,"reads":[{"name":"1x","sql":"select 1","into":"orders"}]`, "", "", `"1x" isn't a read's name`},
		{dbOK, "", "", `,"mount":{"state":{"total":"x"}}`, `mount.state: host: Order's state field total is a string, not a float`},
		{dbOK, "", "", `,"mount":{"state":{"nope":1}}`, `a field its manifest doesn't declare`},
		{dbOK, "", "", `,"mount":{"state":{},"subscribe":[""]}`, `mount.subscribe[0]: empty`},
	} {
		_, err := host.DecodeManifest([]byte(readsManifest(tc.db, tc.list, tc.one, tc.mount)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s / %s / %s: got %v, want %q", tc.db, tc.list, tc.mount, err, tc.want)
		}
	}
}

func TestParseSQL(t *testing.T) {
	parts, err := host.ParseSQL(`-- lead
		WITH t AS (SELECT x::int AS y, ':no' AS "a:b", ` + "`c:d`" + `, $$ :no $$, $q$ ? $q$ FROM s /* :no */)
		SELECT * FROM t WHERE y = :y AND z = :z OR y = :y;  -- tail`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range parts {
		if p.Param != "" {
			names = append(names, p.Param)
		}
	}
	if strings.Join(names, ",") != "y,z,y" {
		t.Fatalf("%v", names)
	}
	if _, err := host.ParseSQL(""); err == nil {
		t.Fatal("empty")
	}
	if _, err := host.ParseSQL("select 1 /* open"); err == nil || !strings.Contains(err.Error(), "unterminated /*") {
		t.Fatal(err)
	}
	if _, err := host.ParseSQL("(select :a)"); err != nil {
		t.Fatal(err)
	}
}
