package host_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

// writesManifest is readsManifest's /orders page with writes: an archive
// taking the row's id from the event, owned by the visitor, rereading the
// list; and an insert from a form's fields.
func writesManifest(db, writes string) string {
	return readsManifest(db, listReads+writes, oneReads, oneMount)
}

const listWrites = `,"writes":[
	{"name":"archive","sql":"update orders set status = 'done' where id = :id and owner = :me",
	 "params":{"id":{"arg":0},"me":{"visitor":"user.id"}},"reread":["orders"],"where":"orders.vuka.html:9"},
	{"name":"add","sql":"insert into orders(title, status, n) values (:title, :status, :n)",
	 "params":{"title":{"form":"title"},"status":{"field":"status","default":"open"},"n":{"config":"shop.page"}}}]`

func TestDecodeWrites(t *testing.T) {
	m, err := host.DecodeManifest([]byte(writesManifest(dbOK, listWrites)))
	if err != nil {
		t.Fatal(err)
	}
	if !m.HasWrites() {
		t.Fatal("HasWrites")
	}
	list := m.Components[0]
	w := list.WriteByName("archive")
	if w == nil || w.Where != "orders.vuka.html:9" || strings.Join(w.Placeholders(), ",") != "id,me" {
		t.Fatalf("%+v", w)
	}
	if p := w.Params["id"]; p.Arg == nil || *p.Arg != 0 {
		t.Fatalf("%+v", p)
	}
	if w.Reread[0] != "orders" {
		t.Fatalf("%+v", w.Reread)
	}
	add := list.WriteByName("add")
	if add == nil || add.Params["title"].Form != "title" || len(add.Reread) != 0 {
		t.Fatalf("%+v", add)
	}
	if list.WriteByName("Ship") != nil || list.WriteByName("nope") != nil {
		t.Fatal("WriteByName names only writes")
	}
	// a manifest without writes marshals as it did
	b, _ := json.Marshal(&host.Manifest{Name: "x", Components: []*host.Component{{Name: "P"}}})
	if strings.Contains(string(b), "writes") {
		t.Fatalf("%s", b)
	}
}

// TestWriteIsAnEvent: the IR binds a write's name like any event, and a
// host result can't reread what an engine would have (unchanged).
func TestWriteIsAnEvent(t *testing.T) {
	ir := `{"s":["<button","></button>"],"d":[{"t":"send","event":"archive","args":[{"lit":1}]}]}`
	man := `{"v":0,"name":"shop",` + dbOK + `
	"routes":[{"path":"/orders","component":"Orders"}],
	"components":[{"name":"Orders","ir":` + ir + `,
	 "state":{"status":{"kind":"string","url":"status"},"orders":{"kind":"any"}},"events":[]` + listReads + listWrites + `}]}`
	if _, err := host.DecodeManifest([]byte(man)); err != nil {
		t.Fatal(err)
	}
	// without the write, the same IR's event is undeclared
	man = strings.Replace(man, `"archive"`, `"archive2"`, 1)
	if _, err := host.DecodeManifest([]byte(man)); err == nil || !strings.Contains(err.Error(), `event "archive2" isn't one the component declares`) {
		t.Fatalf("got %v", err)
	}
}

func TestDecodeWritesErrors(t *testing.T) {
	for _, tc := range []struct{ db, writes, want string }{
		{"nodb", `,"writes":[{"name":"w","sql":"delete from orders"}]`, `components[0] (Orders).writes: the manifest declares no database ("db")`},
		{dbOK, `,"writes":[{"name":"w","sql":"select 1"}]`, `SELECT: a write is an INSERT, UPDATE or DELETE`},
		{dbOK, `,"writes":[{"name":"w","sql":"with t as (select 1) update orders set a = 1"}]`, `WITH: a write is an INSERT, UPDATE or DELETE`},
		{dbOK, `,"writes":[{"name":"w","sql":"drop table orders"}]`, `DROP: a write is an INSERT, UPDATE or DELETE`},
		{dbOK, `,"writes":[{"name":"w","sql":""}]`, `empty: a write is an INSERT, UPDATE or DELETE`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders; delete from orders"}]`, `one statement`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = ?"}]`, `write a parameter as :name`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = $1"}]`, `write a parameter as :name`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = :id returning id","params":{"id":{"arg":0}}}]`, `RETURNING at byte`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = :id"}]`, `the sql binds :id, which params doesn't give`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders","params":{"id":{"arg":0}}}]`, `params.id: the sql binds no :id`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = :id","params":{"id":{}}}]`, `a parameter is one of`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = :id","params":{"id":{"arg":0,"form":"id"}}}]`, `a parameter is one of`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = :id","params":{"id":{"arg":-1}}}]`, `not an argument's position`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = :id","params":{"id":{"form":"a b"}}}]`, `isn't a form field's name`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = :id","params":{"id":{"field":"orders"}}}]`, `orders binds from no URL`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = :id","params":{"id":{"field":"statsu"}}}]`, `no field "statsu", did you mean status?`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = :id","params":{"id":{"visitor":"user.name"}}}]`, `not id, user.id or values.<key>`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders where id = :id","params":{"id":{"arg":0,"default":1}}}]`, `a default is a field's`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders","reread":["orderz"]}]`, `declares no read "orderz", did you mean orders?`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders","reread":["orders","orders"]}]`, `reread[1]: orders twice`},
		{dbOK, `,"writes":[{"name":"1w","sql":"delete from orders"}]`, `"1w" isn't a write's name`},
		{dbOK, `,"writes":[{"name":"w","sql":"delete from orders"},{"name":"w","sql":"delete from orders"}]`, `a second write named w`},
		{dbOK, `,"writes":[{"name":"Ship","sql":"delete from orders"}]`, `the host takes an event Ship too (events)`},
	} {
		man := writesManifest(tc.db, tc.writes)
		if tc.db == "nodb" {
			man = readsManifest("", tc.writes, "", "") // no db, no reads
		}
		_, err := host.DecodeManifest([]byte(man))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.writes, err, tc.want)
		}
	}
}

func TestParseWriteSQL(t *testing.T) {
	parts, err := host.ParseWriteSQL(`-- lead
		UPDATE orders SET note = ':no', "returning" = :v, tag = $$ returning $$ WHERE id = :id;  -- returning`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range parts {
		if p.Param != "" {
			names = append(names, p.Param)
		}
	}
	if strings.Join(names, ",") != "v,id" {
		t.Fatalf("%v", names)
	}
	if _, err := host.ParseWriteSQL("update t set a = 1 /* returning */ where b = 2"); err != nil {
		t.Fatalf("a comment's returning: %v", err)
	}
}
