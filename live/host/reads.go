package host

import (
	"fmt"
	"slices"
	"strings"
)

// Engine-run reads (vuka-lang/web#203, vuka-lang/vuka
// docs/design/host-engine.md, "Engine-run reads"): a component's state
// fields filled by queries the engine runs against the app's database
// itself, before the page renders — no host call for a list or a detail
// page whose mount is declared:
//
//	"db": {"dir": "/srv/app"},
//	"components": [{"name": "Order", …,
//	  "reads": [{"name": "load", "sql": "select id, total, status from orders where id = :id",
//	             "params": {"id": {"field": "id"}}, "one": true, "where": "pages/order.vuka.html:4"}],
//	  "mount": {"state": {"id": 0, "total": 0, "status": ""}}}]
//
// A read's SQL is the app's own (as trusted as its Go code would be); its
// parameters are :name placeholders the engine always binds, never
// splices into the text, from three sources only: a URL-bound field, the
// visitor, the app's configuration. The engine runs a component's reads
// in one read-only transaction when an instance mounts and when a patch
// moves it to another URL of its route, and again when a result names
// them in "reread". A read with "into" fills that field — every row, or
// the first ("one") or null —; a read without fills the fields its
// columns name from its one row, and no row is the page's 404. A
// component whose manifest declares "mount" is mounted by the engine
// alone: its state starts from mount's state, its URL fields and reads
// over it, with no mount call (and no update call) to the host.

// DB is the manifest's database: the app's [db] configuration section
// (its "url", resolved through the configuration's layers) is the one the
// engine runs reads against. Dir is the folder a relative SQLite path is
// read from ("": the project file's, else the engine's working
// directory).
type DB struct {
	Dir string `json:"dir,omitempty"`
}

// DBSection is the configuration section the database is: its url,
// pool_size and busy_timeout.
const DBSection = "db"

// Read is a declared query of a component.
type Read struct {
	// Name names it in errors and in a result's reread: an identifier,
	// once per component.
	Name string `json:"name"`
	// SQL is one read-only statement (SELECT, or WITH … SELECT), its
	// parameters :name placeholders.
	SQL string `json:"sql"`
	// Params gives each placeholder its source, by name.
	Params map[string]ReadParam `json:"params,omitempty"`
	// Into is the field the rows fill: a list of row objects, or with One
	// the first row's object (null for none). "": the one row's columns
	// fill the fields they name, and no row is the page's not found.
	Into string `json:"into,omitempty"`
	One  bool   `json:"one,omitempty"`
	// Where is the declaration's place ("pages/order.vuka.html:4"), which
	// the engine's errors name.
	Where string `json:"where,omitempty"`

	parts []SQLPart
}

// ReadParam is a placeholder's source, one of: Field, a URL-bound field
// of the component (Default its value when the URL leaves it out);
// Visitor, a path of the visitor ("id", "user.id", "values.<key>"); Config,
// a dotted key of the app's configuration.
type ReadParam struct {
	Field   string `json:"field,omitempty"`
	Default any    `json:"default,omitempty"`
	Visitor string `json:"visitor,omitempty"`
	Config  string `json:"config,omitempty"`
}

// EngineMount is a component's mount when the engine does it alone: the
// state an instance starts from (the host's defaults) and the topics it
// subscribes to.
type EngineMount struct {
	State     map[string]any `json:"state"`
	Subscribe []string       `json:"subscribe,omitempty"`
}

// SQLPart is a piece of a read's SQL: text as written, or a placeholder.
type SQLPart struct {
	Text  string
	Param string
}

// Parts is the read's SQL split at its placeholders: a checked manifest's.
func (r *Read) Parts() []SQLPart { return r.parts }

// Placeholders are the names the read's SQL binds, each once, in the order
// they first appear.
func (r *Read) Placeholders() []string {
	var out []string
	for _, p := range r.parts {
		if p.Param != "" && !slices.Contains(out, p.Param) {
			out = append(out, p.Param)
		}
	}
	return out
}

// HasReads reports whether a component of m declares reads.
func (m *Manifest) HasReads() bool {
	for _, c := range m.Components {
		if c != nil && len(c.Reads) > 0 {
			return true
		}
	}
	return false
}

// ReadsVisitor reports whether a component's reads bind the visitor: a
// cached page rendering it is kept per visitor.
func (c *Component) ReadsVisitor() bool {
	for _, r := range c.Reads {
		for _, p := range r.Params {
			if p.Visitor != "" {
				return true
			}
		}
	}
	return false
}

// checkReads checks the database and every component's reads and mount.
func (m *Manifest) checkReads() error {
	if m.DB != nil {
		i := slices.IndexFunc(m.Config, func(s ConfigSection) bool { return s.Section == DBSection })
		if i < 0 {
			return fmt.Errorf("db: the manifest's config declares no [%s] section: the database is its url", DBSection)
		}
		if k := m.Config[i].Fields["url"]; k != "string" {
			return fmt.Errorf("db: config [%s] declares url as %q, not a string", DBSection, k)
		}
	}
	for i, c := range m.Components {
		at := fmt.Sprintf("components[%d] (%s)", i, c.Name)
		if len(c.Reads) > 0 && m.DB == nil {
			return fmt.Errorf("%s.reads: the manifest declares no database (\"db\"): the engine runs reads only against the app's [%s]", at, DBSection)
		}
		if err := c.checkReads(at); err != nil {
			return err
		}
		if err := c.checkMount(at); err != nil {
			return err
		}
	}
	return nil
}

func (c *Component) checkReads(at string) error {
	names := map[string]bool{}
	into := map[string]string{}
	for i, r := range c.Reads {
		rat := fmt.Sprintf("%s.reads[%d]", at, i)
		if r == nil {
			return fmt.Errorf("%s: null", rat)
		}
		if !isIdent(r.Name) {
			return fmt.Errorf("%s.name: %q isn't a read's name: a letter or _, then letters, digits and _", rat, r.Name)
		}
		rat += " (" + r.Name + ")"
		if r.Where != "" {
			rat += " at " + r.Where
		}
		if names[r.Name] {
			return fmt.Errorf("%s: a second read named %s", rat, r.Name)
		}
		names[r.Name] = true
		parts, err := ParseSQL(r.SQL)
		if err != nil {
			return fmt.Errorf("%s.sql: %v", rat, err)
		}
		r.parts = parts
		used := r.Placeholders()
		for _, p := range used {
			if _, ok := r.Params[p]; !ok {
				return fmt.Errorf("%s.params: the sql binds :%s, which params doesn't give%s", rat, p, didYouMean(p, sortedKeys(r.Params)))
			}
		}
		for _, name := range sortedKeys(r.Params) {
			if !slices.Contains(used, name) {
				return fmt.Errorf("%s.params.%s: the sql binds no :%s", rat, name, name)
			}
			if err := c.checkReadParam(rat+".params."+name, r.Params[name]); err != nil {
				return err
			}
		}
		if r.Into == "" {
			if !r.One {
				return fmt.Errorf("%s: a read without into fills the fields its columns name from one row: set one (or into, a field the rows fill)", rat)
			}
			continue
		}
		f, ok := c.State[r.Into]
		switch {
		case !ok:
			return fmt.Errorf("%s.into: the state declares no field %q%s", rat, r.Into, didYouMean(r.Into, sortedKeys(c.State)))
		case f.URL != "":
			return fmt.Errorf("%s.into: %s binds from the URL (%s)", rat, r.Into, f.URL)
		case f.Kind != KindAny:
			return fmt.Errorf("%s.into: %s is %s: the rows fill a field of kind any", rat, r.Into, kindName(f.Kind))
		}
		if g, ok := c.deferredOf[r.Into]; ok {
			return fmt.Errorf("%s.into: %s is deferred in %s, which the host loads", rat, r.Into, g)
		}
		if other, ok := into[r.Into]; ok {
			return fmt.Errorf("%s.into: %s is read into by %s too", rat, r.Into, other)
		}
		into[r.Into] = r.Name
	}
	return nil
}

func (c *Component) checkReadParam(at string, p ReadParam) error {
	n := 0
	for _, s := range []string{p.Field, p.Visitor, p.Config} {
		if s != "" {
			n++
		}
	}
	if n != 1 {
		return fmt.Errorf("%s: a parameter is one of {\"field\"}, {\"visitor\"} or {\"config\"}", at)
	}
	if p.Default != nil && p.Field == "" {
		return fmt.Errorf("%s.default: a default is a field's, for a URL leaving it out", at)
	}
	switch {
	case p.Field != "":
		f, ok := c.State[p.Field]
		if !ok {
			return fmt.Errorf("%s.field: the state declares no field %q%s", at, p.Field, didYouMean(p.Field, sortedKeys(c.State)))
		}
		if f.URL == "" {
			return fmt.Errorf("%s.field: %s binds from no URL: a read's parameters are the URL's, the visitor's or the configuration's", at, p.Field)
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

func visitorPath(p string) bool {
	if p == "id" || p == "user.id" {
		return true
	}
	k, ok := strings.CutPrefix(p, "values.")
	return ok && k != ""
}

func (c *Component) checkMount(at string) error {
	if c.Mount == nil {
		return nil
	}
	if c.Mount.State == nil {
		c.Mount.State = map[string]any{}
	}
	st, err := Canon(c.Mount.State)
	if err != nil {
		return fmt.Errorf("%s.mount.state: %v", at, err)
	}
	c.Mount.State = st.(map[string]any)
	for _, k := range sortedKeys(c.Mount.State) {
		if f, ok := c.State[k]; ok && (f.Kind == KindStream || f.Kind == KindPresence) {
			return fmt.Errorf("%s.mount.state: %s is a %s, which the engine holds", at, k, f.Kind)
		}
	}
	if err := c.checkState(c.Mount.State); err != nil {
		return fmt.Errorf("%s.mount.state: %v", at, err)
	}
	for i, t := range c.Mount.Subscribe {
		if t == "" {
			return fmt.Errorf("%s.mount.subscribe[%d]: empty", at, i)
		}
	}
	return nil
}

// ParseSQL splits a read's SQL at its :name placeholders. Quoted strings
// ('…', with ” inside), quoted names ("…", `…`), comments (-- and /* */),
// PostgreSQL's dollar quotes ($$…$$, $tag$…$tag$) and casts (::) are
// text. It refuses what isn't one read-only statement whose parameters
// are all named: a first word other than SELECT or WITH, a second
// statement after a ;, a ? or $1 placeholder, an unterminated quote.
func ParseSQL(sql string) ([]SQLPart, error) {
	return parseSQL(sql, false)
}

// parseSQL is ParseSQL (write false) and ParseWriteSQL (write true,
// writes.go): one scanner, the statement's first word and a write's
// RETURNING judged by mode.
func parseSQL(sql string, write bool) ([]SQLPart, error) {
	var parts []SQLPart
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			parts = append(parts, SQLPart{Text: text.String()})
			text.Reset()
		}
	}
	first, ended := "", false
	for i := 0; i < len(sql); {
		c := sql[i]
		if ended && !isSpace(c) {
			if c == '-' && i+1 < len(sql) && sql[i+1] == '-' || c == '/' && i+1 < len(sql) && sql[i+1] == '*' {
				// a comment after the statement
			} else {
				return nil, fmt.Errorf("one statement: text after the ; at byte %d", i)
			}
		}
		switch {
		case c == '\'' || c == '"' || c == '`':
			j := i + 1
			for {
				k := strings.IndexByte(sql[j:], c)
				if k < 0 {
					return nil, fmt.Errorf("an unterminated %c at byte %d", c, i)
				}
				j += k + 1
				if j < len(sql) && sql[j] == c {
					j++ // doubled: the quote itself
					continue
				}
				break
			}
			text.WriteString(sql[i:j])
			i = j
			continue
		case c == '-' && i+1 < len(sql) && sql[i+1] == '-':
			j := strings.IndexByte(sql[i:], '\n')
			if j < 0 {
				j = len(sql) - i
			}
			text.WriteString(sql[i : i+j])
			i += j
			continue
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			j := strings.Index(sql[i+2:], "*/")
			if j < 0 {
				return nil, fmt.Errorf("an unterminated /* at byte %d", i)
			}
			text.WriteString(sql[i : i+2+j+2])
			i += 2 + j + 2
			continue
		case c == '$':
			if i+1 < len(sql) && '0' <= sql[i+1] && sql[i+1] <= '9' {
				return nil, fmt.Errorf("$%c at byte %d: write a parameter as :name", sql[i+1], i)
			}
			if tag, ok := dollarTag(sql[i:]); ok {
				j := strings.Index(sql[i+len(tag):], tag)
				if j < 0 {
					return nil, fmt.Errorf("an unterminated %s at byte %d", tag, i)
				}
				text.WriteString(sql[i : i+len(tag)+j+len(tag)])
				i += len(tag) + j + len(tag)
				continue
			}
		case c == '?':
			return nil, fmt.Errorf("? at byte %d: write a parameter as :name", i)
		case c == ':':
			if i+1 < len(sql) && sql[i+1] == ':' {
				text.WriteString("::")
				i += 2
				continue
			}
			j := i + 1
			for j < len(sql) && identByte(sql[j], j > i+1) {
				j++
			}
			if j > i+1 {
				flush()
				parts = append(parts, SQLPart{Param: sql[i+1 : j]})
				i = j
				continue
			}
		case c == ';':
			ended = true
			i++
			continue
		case identByte(c, false):
			j := i
			for j < len(sql) && identByte(sql[j], true) {
				j++
			}
			w := strings.ToLower(sql[i:j])
			if first == "" {
				first = w
			}
			if write && w == "returning" {
				return nil, fmt.Errorf("RETURNING at byte %d: a write returns no rows (reread a read for the new ones)", i)
			}
			text.WriteString(sql[i:j])
			i = j
			continue
		}
		text.WriteByte(c)
		i++
	}
	flush()
	if write {
		switch first {
		case "insert", "update", "delete":
		case "":
			return nil, fmt.Errorf("empty: a write is an INSERT, UPDATE or DELETE")
		default:
			return nil, fmt.Errorf("%s: a write is an INSERT, UPDATE or DELETE; a query is a read's (reads)", strings.ToUpper(first))
		}
		return parts, nil
	}
	switch first {
	case "select", "with":
	case "":
		return nil, fmt.Errorf("empty: a read is a SELECT")
	default:
		return nil, fmt.Errorf("%s: a read is a SELECT (or WITH … SELECT); a mutation is a write's (writes)", strings.ToUpper(first))
	}
	return parts, nil
}

func identByte(c byte, digits bool) bool {
	return c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || digits && '0' <= c && c <= '9'
}

// dollarTag is the dollar quote s starts with ($$, $tag$).
func dollarTag(s string) (string, bool) {
	for j := 1; j < len(s); j++ {
		if s[j] == '$' {
			return s[:j+1], true
		}
		if !identByte(s[j], j > 1) {
			return "", false
		}
	}
	return "", false
}
