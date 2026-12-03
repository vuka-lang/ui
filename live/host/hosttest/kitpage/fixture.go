// Package kitpage is the ui kit's parity fixture: kit.vuka.html is a Go
// page (its header) whose markup a host page renders too. Compiled for Go
// (kit_html.go, vuka gen) it is the page Kit; compiled for a host build
// (transpile.EmitIR of Markup) it is the IR kit.ir.json, which the engine
// renders against State with the host's events Events. A test renders the
// two and holds them to byte-identical HTML, before and after the same
// events: the kit renders the same on a host page as on a Go page, whatever
// the host's language, since only the engine runs it.
package kitpage

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

//go:embed kit.vuka.html
var source string

//go:embed kit.ir.json
var ir []byte

//go:embed kit.html
var html []byte

// HTML is the Go page's HTML as it mounts, kit.html: the live root's
// markup, which a host page of Markup renders byte for byte.
func HTML() []byte { return html }

// Source is kit.vuka.html as written.
func Source() string { return source }

// Markup is the template a host build compiles: kit.vuka.html with its Go
// header blanked, every line kept, so a position is the file's own.
func Markup() string {
	end := strings.Index(source, "</script>") + len("</script>")
	return strings.Repeat("\n", strings.Count(source[:end], "\n")) + source[end:]
}

// IR is the host build's IR of Markup, kit.ir.json, which a test keeps
// what the compiler emits.
func IR() []byte { return ir }

// Rows are the table's rows: twelve people, five to a page.
var Rows = func() []map[string]any {
	roles := []string{"admin", "editor", "viewer"}
	out := make([]map[string]any, 12)
	for i := range out {
		out[i] = map[string]any{"name": "Person " + strconv.Itoa(i+1), "role": roles[i%3]}
	}
	return out
}()

// PageSize is how many rows a page of the table shows.
const PageSize = 5

// State is the host page's state as it mounts: what New's fields hold.
func State() map[string]any {
	return map[string]any{
		"status": "active", "title": "Members", "count": 3, "note": "Three <people> & counting",
		"email": "ann@example.com", "ageError": "", "editing": false, "page": PageOf(1),
	}
}

// PageOf is page n of Rows as the host holds it: the items and the
// counts, which the engine completes as ui.NewPage would.
func PageOf(n int) map[string]any {
	lo, hi := (n-1)*PageSize, min(n*PageSize, len(Rows))
	items := make([]any, 0, hi-lo)
	for _, r := range Rows[lo:hi] {
		items = append(items, r)
	}
	return map[string]any{"items": items, "total": len(Rows), "page": n, "size": PageSize}
}

// New is the Go page as it mounts, holding what State holds.
func New() *Kit {
	k := &Kit{}
	k.status.Set("active")
	k.title.Set("Members")
	k.count.Set(3)
	k.note.Set("Three <people> & counting")
	k.email.Set("ann@example.com")
	k.page.Set(goPage(1))
	return k
}

func goPage(n int) ui.Page[row] {
	lo, hi := (n-1)*PageSize, min(n*PageSize, len(Rows))
	var items []row
	for _, r := range Rows[lo:hi] {
		items = append(items, row{name: r["name"].(string), role: r["role"].(string)})
	}
	return ui.NewPage(items, len(Rows), n, PageSize)
}

// Events are the host's events, as an SDK runs a page's methods: each
// takes the state and the event's arguments and returns the new state.
// They do what Kit's methods do.
var Events = map[string]func(state map[string]any, args []any) map[string]any{
	"save":   func(st map[string]any, _ []any) map[string]any { return st },
	"open":   func(st map[string]any, _ []any) map[string]any { st["editing"] = true; return st },
	"cancel": func(st map[string]any, _ []any) map[string]any { st["editing"] = false; return st },
	"goTo": func(st map[string]any, args []any) map[string]any {
		n := 1
		if len(args) > 0 {
			switch a := args[0].(type) {
			case string:
				n, _ = strconv.Atoi(a)
			case float64:
				n = int(a)
			}
		}
		st["page"] = PageOf(n)
		return st
	},
}

// EventNames are Events' names, sorted.
func EventNames() []string { return []string{"cancel", "goTo", "open", "save"} }

// StateJSON is State as JSON.
func StateJSON() []byte {
	b, _ := json.Marshal(State())
	return b
}
