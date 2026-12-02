package host

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// The app's configuration (vuka-lang/vuka docs/design/host-engine.md, "The
// app's configuration"): the tables of vuka.toml a host app reads, which
// the engine resolves through the six layers a Go app's are resolved by
// (web/config) and returns in ready's reply.

// ConfigSection is one table of the app's configuration the host declares:
// a Go app's config.Section, its struct spelled as fields and their kinds.
type ConfigSection struct {
	// Section is the table's name, a dotted key: "pay", "pay.cards".
	Section string `json:"section"`
	// Fields are the table's keys, each with its kind (ConfigKinds); a
	// dotted name is a key of a sub-table: "smtp.host" is [pay.smtp] host.
	Fields map[string]string `json:"fields"`
	// Defaults are the fields' values when no layer sets them, as a file
	// would write them: a duration as a string ("30s"). A field without
	// one defaults to its kind's zero.
	Defaults map[string]any `json:"defaults,omitempty"`
	// From is where the host declared it ("app.py:12"), which errors and
	// the config dump name.
	From string `json:"from,omitempty"`
}

// The scalar kinds of a config field: what a Go app's config converts a
// value to. A list is "[]" + a scalar kind, a table of any keys
// "map[string]" + a scalar kind.
var configScalars = []string{"string", "int", "float", "bool", "duration", "any"}

// ConfigKind reports whether k is a config field's kind: a scalar kind, a
// list of one or a table of one.
func ConfigKind(k string) bool {
	if rest, ok := strings.CutPrefix(k, "[]"); ok {
		k = rest
	} else if rest, ok := strings.CutPrefix(k, "map[string]"); ok {
		k = rest
	}
	return slices.Contains(configScalars, k)
}

func decodeConfig(raw []json.RawMessage) ([]ConfigSection, error) {
	var out []ConfigSection
	for i, r := range raw {
		var s ConfigSection
		at := fmt.Sprintf("config[%d]", i)
		if err := strict(r, &s); err != nil {
			return nil, fmt.Errorf("%s: %v", at, err)
		}
		out = append(out, s)
	}
	return out, nil
}

// checkConfig checks the manifest's config sections: names, kinds,
// defaults naming fields, one section per table.
func (m *Manifest) checkConfig() error {
	seen := map[string]bool{}
	for i, s := range m.Config {
		at := fmt.Sprintf("config[%d]", i)
		if !dottedKey(s.Section) {
			return fmt.Errorf("%s: section %q: a table's name is a dotted key, like \"pay\" or \"pay.cards\"", at, s.Section)
		}
		at += " (" + s.Section + ")"
		if seen[s.Section] {
			return fmt.Errorf("%s: a second section [%s]", at, s.Section)
		}
		seen[s.Section] = true
		names := make([]string, 0, len(s.Fields))
		for n := range s.Fields {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if !dottedKey(n) {
				return fmt.Errorf("%s: field %q: a field's name is a key, dotted for a sub-table's", at, n)
			}
			if !ConfigKind(s.Fields[n]) {
				return fmt.Errorf("%s: field %s: kind %q: the kinds are %s, a list of one ([]int) or a table of one (map[string]int)", at, n, s.Fields[n], strings.Join(configScalars, ", "))
			}
			for _, o := range names {
				if strings.HasPrefix(o, n+".") {
					return fmt.Errorf("%s: field %s is a key, and %s makes it a table", at, n, o)
				}
			}
		}
		for n := range s.Defaults {
			if _, ok := s.Fields[n]; !ok {
				return fmt.Errorf("%s: a default for %s, which isn't one of its fields", at, n)
			}
		}
	}
	return nil
}

func dottedKey(k string) bool {
	if k == "" {
		return false
	}
	for _, part := range strings.Split(k, ".") {
		if part == "" || strings.ContainsAny(part, " []\"'=#") {
			return false
		}
	}
	return true
}
