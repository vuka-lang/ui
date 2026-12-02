package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"sort"
	"strings"
)

// The component manifest (vuka-lang/vuka docs/design/host-engine.md, "The
// component manifest"): what a host declares of its app once, at startup.

// Manifest is a host app: its routes and its components.
type Manifest struct {
	V          int          `json:"v"`
	Name       string       `json:"name"`
	Routes     []Route      `json:"routes"`
	Components []*Component `json:"components"`
	// Layouts are the templates routes render their pages in (layout.go).
	Layouts []*Layout `json:"layouts,omitempty"`
	// Endpoints are the routes the host answers itself (endpoint.go).
	Endpoints []*Endpoint `json:"endpoints,omitempty"`
	// Templates are the host build's template components, which trees
	// render with call nodes (template.go).
	Templates []*Template `json:"templates,omitempty"`
	// CSS is the app's stylesheet: the path of a file the host keeps built,
	// absolute or relative to the engine's working directory. Every page
	// links it as a Go app's pages link theirs. "": none.
	CSS string `json:"css,omitempty"`
	// Head is markup every page's <head> holds, and Lang its <html>'s
	// lang (page.go).
	Head *Tree  `json:"head,omitempty"`
	Lang string `json:"lang,omitempty"`
}

// Route renders Component at Path: segments, each literal or a path
// parameter, {name}.
type Route struct {
	Path      string `json:"path"`
	Component string `json:"component"`
	// Layouts are the route's layout chain, by name, outermost first: the
	// page renders in the last, which renders in the one before (layout.go).
	Layouts []string `json:"layouts,omitempty"`
	// Guards are the host's guards the route's page passes before it
	// mounts, in order, by name (guard.go).
	Guards []string `json:"guards,omitempty"`
}

// Component is a host component: its template, the fields of its state,
// the events it takes, and the key its sessions share broadcast renders by.
type Component struct {
	Name   string                `json:"name"`
	IR     *Tree                 `json:"ir"`
	State  map[string]StateField `json:"state"`
	Events []string              `json:"events"`
	// Key, when set, makes the component a live.BroadcastKeyer: sessions
	// showing it with the same key and URL render a broadcast once. Nil:
	// never shared.
	Key *Key `json:"key,omitempty"`
	// Title and Crumbs are the page's title and breadcrumbs, read from
	// its URL fields (page.go).
	Title  *Text      `json:"title,omitempty"`
	Crumbs []CrumbDef `json:"crumbs,omitempty"`

	events map[string]bool
	urls   []urlField // the fields bound from the URL, by name
}

// Kind is a state field's kind.
type Kind string

const (
	KindString Kind = "string"
	KindInt    Kind = "int"
	KindFloat  Kind = "float"
	KindBool   Kind = "bool"
	KindAny    Kind = "any"
)

// StateField is a field of a component's state: its kind, and URL, the
// path or query parameter it binds from when set.
type StateField struct {
	Kind Kind   `json:"kind"`
	URL  string `json:"url,omitempty"`
}

// Key is a component's broadcast key: Const, a fixed key ("" shares by URL
// alone), or Path, the key read from the state after each batch's updates.
type Key struct {
	Const *string `json:"const,omitempty"`
	Path  Path    `json:"path,omitempty"`
}

type urlField struct {
	field string
	param string
	kind  Kind
}

// DecodeManifest decodes a manifest strictly — an unknown field anywhere,
// a missing one, a version other than 0, a component a route names that
// isn't declared, an IR that doesn't decode — and checks it, an error
// naming what is wrong ("components[0] (Index).ir.d[1] (send): …").
func DecodeManifest(data []byte) (*Manifest, error) {
	var raw struct {
		V          *int              `json:"v"`
		Name       string            `json:"name"`
		Routes     []Route           `json:"routes"`
		Components []json.RawMessage `json:"components"`
		Layouts    []json.RawMessage `json:"layouts"`
		Endpoints  []*Endpoint       `json:"endpoints"`
		Templates  []json.RawMessage `json:"templates"`
		CSS        *string           `json:"css"`
		Head       json.RawMessage   `json:"head"`
		Lang       *string           `json:"lang"`
	}
	if err := strict(data, &raw); err != nil {
		return nil, fmt.Errorf("host: manifest: %v", err)
	}
	if raw.V == nil {
		return nil, fmt.Errorf("host: manifest: missing \"v\"")
	}
	m := &Manifest{V: *raw.V, Name: raw.Name, Routes: raw.Routes, Endpoints: raw.Endpoints}
	if raw.CSS != nil {
		if *raw.CSS == "" {
			return nil, fmt.Errorf("host: manifest: \"css\": an empty path (leave the key out for no stylesheet)")
		}
		m.CSS = *raw.CSS
	}
	if raw.Lang != nil {
		if *raw.Lang == "" {
			return nil, fmt.Errorf("host: manifest: \"lang\": empty (leave the key out for none)")
		}
		m.Lang = *raw.Lang
	}
	if len(raw.Head) > 0 && !isNull(raw.Head) {
		t, err := decodeTree(raw.Head, "head")
		if err != nil {
			return nil, fmt.Errorf("host: manifest: %v", err)
		}
		m.Head = t
	}
	for i, rc := range raw.Components {
		var c struct {
			Name   string                `json:"name"`
			IR     json.RawMessage       `json:"ir"`
			State  map[string]StateField `json:"state"`
			Events []string              `json:"events"`
			Key    json.RawMessage       `json:"key"`
			Title  json.RawMessage       `json:"title"`
			Crumbs json.RawMessage       `json:"crumbs"`
		}
		at := fmt.Sprintf("components[%d]", i)
		if err := strict(rc, &c); err != nil {
			return nil, fmt.Errorf("host: manifest: %s: %v", at, err)
		}
		if c.Name != "" {
			at += " (" + c.Name + ")"
		}
		comp := &Component{Name: c.Name, State: c.State, Events: c.Events}
		if len(c.IR) == 0 || isNull(c.IR) {
			return nil, fmt.Errorf("host: manifest: %s: missing \"ir\"", at)
		}
		t, err := decodeTree(c.IR, at+".ir")
		if err != nil {
			return nil, fmt.Errorf("host: manifest: %v", err)
		}
		comp.IR = t
		if len(c.Key) > 0 && !isNull(c.Key) {
			k, err := decodeKey(c.Key, at+".key")
			if err != nil {
				return nil, fmt.Errorf("host: manifest: %v", err)
			}
			comp.Key = k
		}
		if len(c.Title) > 0 && !isNull(c.Title) {
			if comp.Title, err = decodeText(c.Title, at+".title"); err != nil {
				return nil, fmt.Errorf("host: manifest: %v", err)
			}
		}
		if len(c.Crumbs) > 0 && !isNull(c.Crumbs) {
			if comp.Crumbs, err = decodeCrumbs(c.Crumbs, at+".crumbs"); err != nil {
				return nil, fmt.Errorf("host: manifest: %v", err)
			}
		}
		m.Components = append(m.Components, comp)
	}
	ls, err := decodeLayouts(raw.Layouts)
	if err != nil {
		return nil, err
	}
	m.Layouts = ls
	for i, rt := range raw.Templates {
		t, err := decodeTemplate(rt, fmt.Sprintf("templates[%d]", i))
		if err != nil {
			return nil, fmt.Errorf("host: manifest: %v", err)
		}
		m.Templates = append(m.Templates, t)
	}
	if err := m.Check(); err != nil {
		return nil, err
	}
	return m, nil
}

func strict(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return fmt.Errorf("more than one JSON value")
	}
	return nil
}

func decodeKey(raw json.RawMessage, at string) (*Key, error) {
	m, err := fields(raw, at, "const", "path")
	if err != nil {
		return nil, err
	}
	if len(m) != 1 {
		return nil, fmt.Errorf("%s: a key is {\"const\":…} or {\"path\":[…]}, one of them", at)
	}
	k := &Key{}
	if c, ok := m["const"]; ok {
		var s string
		if err := json.Unmarshal(c, &s); err != nil {
			return nil, fmt.Errorf("%s.const: want a string: %v", at, err)
		}
		k.Const = &s
		return k, nil
	}
	if k.Path, err = decodePath(m["path"], at+".path"); err != nil {
		return nil, err
	}
	return k, nil
}

// Check checks a manifest built in Go as DecodeManifest checks a decoded
// one, and prepares it for rendering: each component's IR analyzed
// against its state and events.
func (m *Manifest) Check() error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("host: manifest: "+format, args...)
	}
	if m.V != 0 {
		return fail("version %d: this engine speaks v0", m.V)
	}
	if m.Name == "" {
		return fail("missing \"name\"")
	}
	tpls, err := m.checkTemplates()
	if err != nil {
		return fail("%v", err)
	}
	names := map[string]bool{}
	for i, c := range m.Components {
		at := fmt.Sprintf("components[%d]", i)
		if c == nil {
			return fail("%s: null", at)
		}
		if c.Name == "" {
			return fail("%s: missing \"name\"", at)
		}
		at += " (" + c.Name + ")"
		if names[c.Name] {
			return fail("%s: a second component named %s", at, c.Name)
		}
		names[c.Name] = true
		if err := c.check(at, tpls); err != nil {
			return fail("%v", err)
		}
	}
	paths := map[string]bool{}
	for i, r := range m.Routes {
		at := fmt.Sprintf("routes[%d]", i)
		if _, err := parsePattern(r.Path); err != nil {
			return fail("%s: %v", at, err)
		}
		if !names[r.Component] {
			return fail("%s: %s renders component %q, which the manifest doesn't declare", at, r.Path, r.Component)
		}
		if paths[r.Path] {
			return fail("%s: a second route for %s", at, r.Path)
		}
		paths[r.Path] = true
	}
	if err := m.checkEndpoints(); err != nil {
		return fail("%v", err)
	}
	if err := m.checkHead(); err != nil {
		return fail("%v", err)
	}
	return m.checkLayouts()
}

func (c *Component) check(at string, tpls map[string]*Template) error {
	if c.IR == nil {
		return fmt.Errorf("%s: missing \"ir\"", at)
	}
	c.events = map[string]bool{}
	for _, e := range c.Events {
		if !isIdent(e) {
			return fmt.Errorf("%s.events: %q isn't an event's name: a letter or _, then letters, digits and _", at, e)
		}
		if c.events[e] {
			return fmt.Errorf("%s.events: %s twice", at, e)
		}
		c.events[e] = true
	}
	params := map[string]string{}
	c.urls = nil
	for name, f := range c.State {
		switch f.Kind {
		case KindString, KindInt, KindFloat, KindBool, KindAny:
		default:
			return fmt.Errorf("%s.state.%s: kind %q, not string, int, float, bool or any", at, name, f.Kind)
		}
		if f.URL == "" {
			continue
		}
		if other, ok := params[f.URL]; ok {
			return fmt.Errorf("%s.state.%s: URL parameter %q binds %s too", at, name, f.URL, other)
		}
		params[f.URL] = name
		c.urls = append(c.urls, urlField{field: name, param: f.URL, kind: f.Kind})
	}
	sort.Slice(c.urls, func(i, j int) bool { return c.urls[i].field < c.urls[j].field })
	if c.Key != nil {
		if (c.Key.Const == nil) == (c.Key.Path == nil) {
			return fmt.Errorf("%s.key: a key has const or path, one of them", at)
		}
		if c.Key.Path != nil {
			if _, ok := c.State[c.Key.Path[0]]; !ok {
				return fmt.Errorf("%s.key.path: the state declares no field %q", at, c.Key.Path[0])
			}
		}
	}
	if err := c.checkPage(at); err != nil {
		return err
	}
	state := c.State
	if state == nil {
		state = map[string]StateField{}
	}
	return c.IR.compile(at+".ir", &scope{fields: state, events: c.events, tpls: tpls})
}

// checkState checks a state a host returned against the component's
// declared fields: an object whose members are declared fields, each
// null or of its kind.
func (c *Component) checkState(st map[string]any) error {
	keys := make([]string, 0, len(st))
	for k := range st {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		f, ok := c.State[k]
		if !ok {
			return fmt.Errorf("host: %s's state has %q, a field its manifest doesn't declare", c.Name, k)
		}
		v := st[k]
		if v == nil || f.Kind == KindAny {
			continue
		}
		ok = false
		switch x := v.(type) {
		case string:
			ok = f.Kind == KindString
		case bool:
			ok = f.Kind == KindBool
		case float64:
			ok = f.Kind == KindFloat || f.Kind == KindInt && x == math.Trunc(x)
		}
		if !ok {
			return fmt.Errorf("host: %s's state field %s is %s, not %s", c.Name, k, jsonType(v), kindName(f.Kind))
		}
	}
	return nil
}

func kindName(k Kind) string {
	switch k {
	case KindInt:
		return "an int"
	case KindAny:
		return "any"
	}
	return "a " + string(k)
}

// pattern is a route's path: literal segments and parameters.
type pattern []segment

type segment struct {
	lit   string
	param string // "" for a literal
}

func parsePattern(p string) (pattern, error) {
	if !strings.HasPrefix(p, "/") {
		return nil, fmt.Errorf("path %q doesn't start with /", p)
	}
	var out pattern
	seen := map[string]bool{}
	for _, s := range strings.Split(p[1:], "/") {
		if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
			name := s[1 : len(s)-1]
			if !isIdent(name) {
				return nil, fmt.Errorf("path %q: parameter {%s} isn't a name", p, name)
			}
			if seen[name] {
				return nil, fmt.Errorf("path %q: parameter {%s} twice", p, name)
			}
			seen[name] = true
			out = append(out, segment{param: name})
			continue
		}
		if strings.ContainsAny(s, "{}") {
			return nil, fmt.Errorf("path %q: a segment is a literal or a parameter, {name}, alone", p)
		}
		out = append(out, segment{lit: s})
	}
	return out, nil
}

// match is the path parameters of path when the pattern matches it.
func (p pattern) match(path string) (map[string]string, bool) {
	if !strings.HasPrefix(path, "/") {
		return nil, false
	}
	segs := strings.Split(path[1:], "/")
	if len(segs) != len(p) {
		return nil, false
	}
	params := map[string]string{}
	for i, s := range p {
		switch {
		case s.param != "":
			v, err := url.PathUnescape(segs[i])
			if err != nil || v == "" {
				return nil, false
			}
			params[s.param] = v
		case s.lit != segs[i]:
			return nil, false
		}
	}
	return params, true
}
