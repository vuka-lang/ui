package host

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// MergeTailwind is a cat's "merge" for a class list: a template's
// class={a, "b"}, merged as a Go component's is.
const MergeTailwind = "tailwind"

// decodeMerge reads a cat's "merge": "tailwind", for a class list. A class
// list's parts are its values; none has a condition (if), and the cat
// isn't a toggled class list (classes) too.
func (d *Dyn) decodeMerge(m map[string]json.RawMessage, at string) error {
	raw, ok := m["merge"]
	if !ok || isNull(raw) {
		return nil
	}
	if err := json.Unmarshal(raw, &d.Merge); err != nil {
		return fmt.Errorf("%s.merge: want a string", at)
	}
	switch {
	case d.Merge != MergeTailwind:
		return fmt.Errorf("%s.merge: %q, not %q", at, d.Merge, MergeTailwind)
	case d.Classes:
		return fmt.Errorf("%s: a cat merges (merge) or toggles classes (classes), not both", at)
	}
	for i, o := range d.Parts {
		if o.If != nil {
			return fmt.Errorf("%s.parts[%d]: a class list's value has no condition (if): write it as an expression, on && \"classes\"", at, i)
		}
	}
	return nil
}

// catMerge renders a class list: ui.MergeClasses of its values, as the
// Go backend renders class={a, "b"}, so a later Tailwind utility wins over
// an earlier one setting the same thing. A value that is null or false
// adds nothing; another is its text.
func (r *renderer) catMerge(d *Dyn) (string, error) {
	values := make([]string, 0, len(d.Parts))
	for _, o := range d.Parts {
		v, err := r.operandValue(o)
		if err != nil {
			return "", err
		}
		if b, ok := v.(bool); ok && !b {
			continue
		}
		s, err := text(v)
		if err != nil {
			return "", err
		}
		if s = strings.TrimSpace(s); s != "" {
			values = append(values, s)
		}
	}
	return ui.MergeClasses(values...), nil
}
