package host

import (
	"fmt"
	"slices"
	"strings"
)

// Engine-run writes (vuka-lang/web#251, vuka-lang/vuka
// docs/design/host-engine.md, "Engine-run writes"): declared mutations the
// engine runs against the app's database when an event fires — no host
// call for the "archive this row", "increment this counter", "insert this
// form" class:
//
//	"components": [{"name": "Orders", …,
//	  "writes": [{"name": "archive",
//	              "sql": "update orders set status = 'done' where id = :id and owner = :me",
//	              "params": {"id": {"arg": 0}, "me": {"visitor": "user.id"}},
//	              "reread": ["orders"], "where": "pages/orders.vuka.html:9"}]}]
//
// A write's name is the event it takes: the engine runs it in the event's
// place, never calling the host. Its SQL is the app's own (as trusted as
// its Go code would be) and is exactly one INSERT, UPDATE or DELETE whose
// parameters are :name placeholders the engine always binds, never
// splices into the text, from the event's arguments ("arg", by position;
// "form", a submit's field), a URL-bound field, the visitor or the app's
// configuration — a signed-out visitor's "user.id" binds NULL, so an
// ownership test in the WHERE clause matches nothing. "reread" names
// reads of the component the engine runs after the statement, statement
// and reads in one read-write transaction, so the event's reply renders
// the new rows. A write returns no rows (no RETURNING): the page
// refreshes through its reread.

// Write is a declared mutation of a component, run by the engine when the
// event of its name fires.
type Write struct {
	// Name is the event the write takes: an identifier, once per
	// component, and not one of the host's events.
	Name string `json:"name"`
	// SQL is one INSERT, UPDATE or DELETE, its parameters :name
	// placeholders.
	SQL string `json:"sql"`
	// Params gives each placeholder its source, by name.
	Params map[string]WriteParam `json:"params,omitempty"`
	// Reread names reads of the component the engine runs after the
	// statement, in the same transaction.
	Reread []string `json:"reread,omitempty"`
	// Where is the declaration's place ("pages/orders.vuka.html:9"), which
	// the engine's errors name.
	Where string `json:"where,omitempty"`

	parts []SQLPart
}

// WriteParam is a placeholder's source, one of: Arg, the event's argument
// at that position; Form, a field of the submit's form; Field, a
// URL-bound field of the component (Default its value when the URL leaves
// it out); Visitor, a path of the visitor ("id", "user.id",
// "values.<key>"); Config, a dotted key of the app's configuration.
type WriteParam struct {
	Arg     *int   `json:"arg,omitempty"`
	Form    string `json:"form,omitempty"`
	Field   string `json:"field,omitempty"`
	Default any    `json:"default,omitempty"`
	Visitor string `json:"visitor,omitempty"`
	Config  string `json:"config,omitempty"`
}

// Parts is the write's SQL split at its placeholders: a checked manifest's.
func (w *Write) Parts() []SQLPart { return w.parts }

// Placeholders are the names the write's SQL binds, each once, in the
// order they first appear.
func (w *Write) Placeholders() []string {
	var out []string
	for _, p := range w.parts {
		if p.Param != "" && !slices.Contains(out, p.Param) {
			out = append(out, p.Param)
		}
	}
	return out
}

// HasWrites reports whether a component of m declares writes.
func (m *Manifest) HasWrites() bool {
	for _, c := range m.Components {
		if c != nil && len(c.Writes) > 0 {
			return true
		}
	}
	return false
}

// WriteByName is the component's write the event name fires: nil for a
// name that is no write's.
func (c *Component) WriteByName(name string) *Write {
	i := slices.IndexFunc(c.Writes, func(w *Write) bool { return w != nil && w.Name == name })
	if i < 0 {
		return nil
	}
	return c.Writes[i]
}

// checkWrites checks every component's writes: their SQL, parameters and
// rereads. Names are the component's check's (check), which takes them as
// events of the engine's before the IR is analyzed.
func (m *Manifest) checkWrites() error {
	for i, c := range m.Components {
		at := fmt.Sprintf("components[%d] (%s)", i, c.Name)
		if len(c.Writes) > 0 && m.DB == nil {
			return fmt.Errorf("%s.writes: the manifest declares no database (\"db\"): the engine runs writes only against the app's [%s]", at, DBSection)
		}
		if err := c.checkWrites(at); err != nil {
			return err
		}
	}
	return nil
}

func (c *Component) checkWrites(at string) error {
	reads := make([]string, 0, len(c.Reads))
	for _, r := range c.Reads {
		reads = append(reads, r.Name)
	}
	for i, w := range c.Writes {
		wat := fmt.Sprintf("%s.writes[%d] (%s)", at, i, w.Name)
		if w.Where != "" {
			wat += " at " + w.Where
		}
		parts, err := ParseWriteSQL(w.SQL)
		if err != nil {
			return fmt.Errorf("%s.sql: %v", wat, err)
		}
		w.parts = parts
		used := w.Placeholders()
		for _, p := range used {
			if _, ok := w.Params[p]; !ok {
				return fmt.Errorf("%s.params: the sql binds :%s, which params doesn't give%s", wat, p, didYouMean(p, sortedKeys(w.Params)))
			}
		}
		for _, name := range sortedKeys(w.Params) {
			if !slices.Contains(used, name) {
				return fmt.Errorf("%s.params.%s: the sql binds no :%s", wat, name, name)
			}
			if err := c.checkWriteParam(wat+".params."+name, w.Params[name]); err != nil {
				return err
			}
		}
		seen := map[string]bool{}
		for j, name := range w.Reread {
			if !slices.Contains(reads, name) {
				return fmt.Errorf("%s.reread[%d]: the component declares no read %q%s", wat, j, name, didYouMean(name, reads))
			}
			if seen[name] {
				return fmt.Errorf("%s.reread[%d]: %s twice", wat, j, name)
			}
			seen[name] = true
		}
	}
	return nil
}

func (c *Component) checkWriteParam(at string, p WriteParam) error {
	n := 0
	if p.Arg != nil {
		n++
	}
	for _, s := range []string{p.Form, p.Field, p.Visitor, p.Config} {
		if s != "" {
			n++
		}
	}
	if n != 1 {
		return fmt.Errorf("%s: a parameter is one of {\"arg\"}, {\"form\"}, {\"field\"}, {\"visitor\"} or {\"config\"}", at)
	}
	if p.Default != nil && p.Field == "" {
		return fmt.Errorf("%s.default: a default is a field's, for a URL leaving it out", at)
	}
	switch {
	case p.Arg != nil:
		if *p.Arg < 0 {
			return fmt.Errorf("%s.arg: %d, not an argument's position (0 the first)", at, *p.Arg)
		}
	case p.Form != "":
		if !isIdent(p.Form) {
			return fmt.Errorf("%s.form: %q isn't a form field's name", at, p.Form)
		}
	case p.Field != "":
		f, ok := c.State[p.Field]
		if !ok {
			return fmt.Errorf("%s.field: the state declares no field %q%s", at, p.Field, didYouMean(p.Field, sortedKeys(c.State)))
		}
		if f.URL == "" {
			return fmt.Errorf("%s.field: %s binds from no URL: a write's parameters are the event's, the URL's, the visitor's or the configuration's", at, p.Field)
		}
		if p.Default != nil {
			if _, err := Canon(p.Default); err != nil {
				return fmt.Errorf("%s.default: %v", at, err)
			}
		}
	case p.Visitor != "":
		if !visitorPath(p.Visitor) {
			return fmt.Errorf("%s.visitor: %q, not id, user.id or values.<key>", at, p.Visitor)
		}
	case p.Config != "":
		if strings.HasPrefix(p.Config, ".") || strings.HasSuffix(p.Config, ".") || strings.Contains(p.Config, "..") {
			return fmt.Errorf("%s.config: %q isn't a dotted key", at, p.Config)
		}
	}
	return nil
}

// ParseWriteSQL splits a write's SQL at its :name placeholders, as
// ParseSQL splits a read's. It refuses what isn't one mutation whose
// parameters are all named: a first word other than INSERT, UPDATE or
// DELETE, a RETURNING clause, a second statement after a ;, a ? or $1
// placeholder, an unterminated quote.
func ParseWriteSQL(sql string) ([]SQLPart, error) {
	return parseSQL(sql, true)
}
