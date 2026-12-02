// Package filetype is what a file field's accept list takes, shared by
// ui.File fields and host components' upload fields (live/host).
package filetype

import (
	"mime"
	"path/filepath"
	"strings"
)

// Accepts reports whether a file of name and types (declared, sniffed) is
// one accept lists, as the HTML attribute does ("image/*", ".pdf",
// "application/pdf"); an empty list takes any.
func Accepts(accept, name string, types ...string) bool {
	if strings.TrimSpace(accept) == "" {
		return true
	}
	ext := strings.ToLower(filepath.Ext(name))
	for _, a := range strings.Split(accept, ",") {
		a = strings.TrimSpace(strings.ToLower(a))
		for _, t := range types {
			t, _, _ = mime.ParseMediaType(t)
			switch {
			case a == "":
			case strings.HasPrefix(a, "."):
			case strings.HasSuffix(a, "/*") && strings.HasPrefix(t, strings.TrimSuffix(a, "*")):
				return true
			case a == t:
				return true
			}
		}
		if strings.HasPrefix(a, ".") && a == ext {
			return true
		}
	}
	return false
}
