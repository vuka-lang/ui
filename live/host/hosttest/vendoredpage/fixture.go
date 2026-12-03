// Package vendoredpage is the parity fixture of the components vuka ui add
// writes into an app: design/ holds the registry's Go components as a Go
// app gets them, vendored.vuka.html a Go page using them. A host app gets
// the same components converted to template components
// (../../testdata/vendored/components/ui, what vuka ui add writes into a
// host project), and its page is the Go page's markup with each design.
// written ui. (Markup). A test renders the two and holds them to
// byte-identical HTML; vendored.html is the Go page's, which a host in any
// language holds its page to.
package vendoredpage

import (
	_ "embed"
	"strings"
)

//go:embed vendored.vuka.html
var source string

//go:embed vendored.html
var page []byte

// HTML is the Go page's HTML as it mounts with State: the live root's
// markup.
func HTML() []byte { return page }

// Markup is the host page's template: the Go page's markup, each design.
// written ui., its header blanked with every line kept.
func Markup() string {
	end := strings.Index(source, "</script>") + len("</script>")
	return strings.Repeat("\n", strings.Count(source[:end], "\n")) + strings.ReplaceAll(source[end:], "design.", "ui.")
}

// State is the host page's state as it mounts: what New's fields hold.
func State() map[string]any { return map[string]any{"tone": "outline", "label": "Go <on>"} }

// New is the Go page as it mounts, holding what State holds.
func New() *Vendored {
	v := &Vendored{}
	v.tone.Set("outline")
	v.label.Set("Go <on>")
	return v
}
