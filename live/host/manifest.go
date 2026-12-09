package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/vuka-lang/ui/v2"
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
	// External are routes of the host app the engine doesn't serve, which
	// links name like its own (routes.go).
	External []ExternalRoute `json:"external,omitempty"`
	// Endpoints are the routes the host answers itself (endpoint.go).
	Endpoints []*Endpoint `json:"endpoints,omitempty"`
	// Templates are the host build's template components, which trees
	// render with call nodes (template.go).
	Templates []*Template `json:"templates,omitempty"`
	// CSS is the app's stylesheet: the path of a file the host keeps built,
	// absolute or relative to the engine's working directory. Every page
	// links it as a Go app's pages link theirs. "": none.
	CSS string `json:"css,omitempty"`
	// Assets is a directory of static files the engine serves (assets.go).
	Assets string `json:"assets,omitempty"`
	// Head is markup every page's <head> holds, and Lang its <html>'s
	// lang (page.go).
	Head *Tree  `json:"head,omitempty"`
	Lang string `json:"lang,omitempty"`
	// Config are the tables of vuka.toml the app reads (config.go), which
	// the engine resolves; ConfigFile is the project's vuka.toml, absolute
	// or relative to the engine's working directory. "": none.
	Config     []ConfigSection `json:"config,omitempty"`
	ConfigFile string          `json:"config_file,omitempty"`
	// Errors are the app's error pages (errorpage.go).
	Errors []*ErrorPage `json:"errors,omitempty"`
	// Context is the host's template variables, which every tree reads
	// by name beside the built-ins (context.go).
	Context []*ContextVar `json:"context,omitempty"`

	vars map[string]*ContextVar // Builtins and Context, once checked
	live map[string]*Component  // the embedded components, once checked (embedded.go)
	// names is the route names and the path each names, once checked
	// (routes.go); errorUses the links the error pages' trees hold
	names     map[string]string
	errorUses []*treeUses
	// Islands are the browser components its trees place, built into a
	// directory the engine serves (island.go). Nil: none.
	Islands *Islands `json:"islands,omitempty"`
	// Identity is how the engine signs visitors in (identity.go): with
	// the "identity" capability. Nil: the defaults.
	Identity *IdentityConfig `json:"identity,omitempty"`
	// Crons are the host's functions the engine runs on a schedule
	// (cron.go).
	Crons []*Cron `json:"crons,omitempty"`
	// Jobs are the host's functions the engine runs from a queue
	// (job.go).
	Jobs []*Job `json:"jobs,omitempty"`
	// Forms is how the app's forms render, app-wide (form.go): ui.Config's
	// switches and the message catalogue. Nil: the defaults.
	Forms *FormsConfig `json:"forms,omitempty"`
	// DB is the app's database, which components' reads run against
	// (reads.go). Nil: none, and no component reads.
	DB *DB `json:"db,omitempty"`
	// API declares path prefixes other clients call (api.go): token-only
	// routes and CORS.
	API []*API `json:"api,omitempty"`
	// Raw declares path prefixes the host answers whole, any method, its
	// bodies streamed (stream.go).
	Raw []*Raw `json:"raw,omitempty"`
}

// Route renders Component at Path: segments, each literal or a path
// parameter, {name}.
type Route struct {
	Path      string `json:"path"`
	Component string `json:"component"`
	// Name is the route's name, which links name it by (routes.go): ""
	// for its path's, which the check sets it to.
	Name string `json:"name,omitempty"`
	// Layouts are the route's layout chain, by name, outermost first: the
	// page renders in the last, which renders in the one before (layout.go).
	Layouts []string `json:"layouts,omitempty"`
	// Guards are the host's guards the route's page passes before it
	// mounts, in order, by name (guard.go).
	Guards []string `json:"guards,omitempty"`
	// Title is the page's title: its document's, and the template
	// variable page.title. "": the app's name.
	Title string `json:"title,omitempty"`
	// Cache, when set, lets the engine keep the page's mount and serve
	// its loads from it without calling the host (cache.go).
	Cache *Cache `json:"cache,omitempty"`
	// Auth is what the route's page needs of the visitor (identity.go),
	// checked before its guards; nil: open to everyone.
	Auth *Gate `json:"auth,omitempty"`
	// Limit is the route's rate limit (limit.go), checked before its gate;
	// nil: the app's, if it has one.
	Limit *Limit `json:"limit,omitempty"`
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
	// Deferred are its deferred groups, by name: fields of its state
	// loaded after its first render (deferred.go).
	Deferred map[string]*DeferredGroup `json:"deferred,omitempty"`
	// Title and Crumbs are the page's title and breadcrumbs, read from
	// its URL fields (page.go).
	Title  *Text      `json:"title,omitempty"`
	Crumbs []CrumbDef `json:"crumbs,omitempty"`
	// TitleCall and CrumbsCall say the host's own methods Title and Crumbs
	// give them, called with the instance's state after its mount and after
	// every call that changed it (page.go), in place of the texts over URL
	// fields.
	TitleCall  bool `json:"title_call,omitempty"`
	CrumbsCall bool `json:"crumbs_call,omitempty"`
	// OnChange: the host takes the change call after a write of a bound
	// field (bind.go); without it the engine applies writes alone.
	OnChange bool `json:"on_change,omitempty"`
	// RowForms are forms of stream rows, by name: types of forms with no
	// state field, which a <ui.RowForm> builds from a row's record at each
	// render (form.go).
	RowForms map[string]*FormDecl `json:"row_forms,omitempty"`
	// Live false makes a routed page a document: rendered once per request,
	// with no instance kept, no socket and no runtime (static.go). Absent is
	// live. Such a page declares no event, signal, stream, presence field or
	// deferred field group, and takes no update, info or change call.
	Live *bool `json:"live,omitempty"`
	// Embedded: no route renders it; a call node places it (embedded.go).
	Embedded bool `json:"embedded,omitempty"`
	// Shared: an embedded component rendered once for every page that
	// shows it (shared.go).
	Shared bool `json:"shared,omitempty"`
	// Children: an embedded component's tree renders the content its tag
	// holds, where it has a children node, in its parent's scope.
	Children bool `json:"children,omitempty"`
	// HTMLMethods are the component's methods whose result is markup it
	// trusts: an expression calling one may be given to a prop of markup.
	HTMLMethods []string `json:"html_methods,omitempty"`
	// Slots names the slots a caller fills (slots.go): fields of the
	// component's markup that are no state, the values its tag gave.
	Slots []string `json:"slots,omitempty"`
	// Reads are queries the engine runs to fill fields of its state, and
	// Mount, when set, its mount without the host (reads.go).
	Reads []*Read      `json:"reads,omitempty"`
	Mount *EngineMount `json:"mount,omitempty"`
	// Writes are mutations the engine runs in their events' place
	// (writes.go).
	Writes []*Write `json:"writes,omitempty"`

	events       map[string]bool
	liveSet      map[string]*Component       // the manifest's embedded components
	urls         []urlField                  // the fields bound from the URL, by name
	signals      map[string]StateField       // the fields of kind signal
	vars         map[string]*ContextVar      // the manifest's (Manifest.Vars)
	deferredOf   map[string]string           // its deferred fields, by the group each loads in
	deferGroups  []ui.DeferGroup             // its groups, by name
	partGroups   map[string]string           // its parts' groups: the group a live page loads each part's method in → the method (part.go)
	uses         *treeUses                   // the variables its tree reads, the templates it calls (cache.go)
	formTypes    map[string]*ui.HostFormType // its form fields' forms, by field (form.go)
	rowFormTypes map[string]*ui.HostFormType // its row forms, by name (form.go)
	plain        bool                        // its tree reads state alone: no variable, call or function (track.go)
	lets         map[string]bool             // the names its lets bind (track.go)
	fieldPos     map[string]int              // each state field's position, for the versions of its values (track.go)
}

// Kind is a state field's kind.
type Kind string

const (
	KindString Kind = "string"
	KindInt    Kind = "int"
	KindFloat  Kind = "float"
	KindBool   Kind = "bool"
	KindAny    Kind = "any"
	// KindSignal is a browser signal: the browser keeps it, from Initial,
	// and the host never sees it — it is in no state the engine sends or
	// takes (signal.go).
	KindSignal Kind = "signal"
	// KindUpload is an upload field: files a visitor sends, which the
	// engine keeps and shows, and the host reads in its events (upload.go).
	KindUpload Kind = "upload"
	// KindStream is a stream (streams.go): rows the engine sends once and
	// forgets, which the host changes by operations in its results, never
	// in its state.
	KindStream Kind = "stream"
	// KindPresence is a presence list (presence.go): the members of a
	// topic, which the engine puts in the state it renders.
	KindPresence Kind = "presence"
)

// StateField is a field of a component's state: its kind, and URL, the
// path or query parameter it binds from when set.
type StateField struct {
	Kind Kind   `json:"kind"`
	URL  string `json:"url,omitempty"`
	// Prop marks a field of an embedded component its parent sets
	// (embedded.go).
	Prop bool `json:"prop,omitempty"`
	// AutoID marks a string prop that is an id: a tag that leaves it out
	// gets the instance's own, the same for its life (autoid.go).
	AutoID bool `json:"autoid,omitempty"`
	// Initial is a signal's value before the browser writes it: any JSON
	// (null when absent).
	Initial any `json:"initial,omitempty"`
	// An upload field's (KindUpload): what it accepts, as the HTML
	// attribute lists it; the largest file in bytes (DefaultUploadMax when
	// 0); how many files it holds at once (1 when 0).
	Accept     string `json:"accept,omitempty"`
	MaxSize    int64  `json:"max_size,omitempty"`
	MaxEntries int    `json:"max_entries,omitempty"`
	// A stream's: Key, the path in a row of its key, which its row's
	// element renders in data-vk-row; Limit, the most rows the browser
	// keeps (0: no limit), and Trim, the end the limit trims ("start",
	// "end"; "": the end away from where rows go in), as the stream starts
	// at each mount.
	Key   Path   `json:"key,omitempty"`
	Limit int    `json:"limit,omitempty"`
	Trim  string `json:"trim,omitempty"`
	// A presence list's: the topic whose members it holds, a const or the
	// text of the state at a path.
	Topic *Key `json:"topic,omitempty"`
	// Bind, when set, makes the field one a bindvalue writes (bind.go).
	Bind *Bind `json:"bind,omitempty"`
	// Form is a form field's declaration (KindForm, form.go).
	Form *FormDecl `json:"form,omitempty"`
	// A signal's (KindSignal, signalfield.go). Sync makes it one the host
	// reads and writes: the browser's writes ride each event and the host's
	// ride the reply, versioned. Keep stores it in the browser's
	// localStorage under the key; Shared sends its writes to the page's
	// other tabs; Scope "page" makes it one every component of the page
	// shares by name. Notify calls an event of the host with each value the
	// browser writes. From makes it a derived value: an expression of
	// other signals the browser computes, never written.
	Sync   bool            `json:"sync,omitempty"`
	Keep   string          `json:"keep,omitempty"`
	Shared bool            `json:"shared,omitempty"`
	Scope  string          `json:"scope,omitempty"`
	Notify *Notify         `json:"notify,omitempty"`
	From   json.RawMessage `json:"from,omitempty"`

	from *Expr // From, decoded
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
		External   []ExternalRoute   `json:"external"`
		Endpoints  []*Endpoint       `json:"endpoints"`
		Templates  []json.RawMessage `json:"templates"`
		CSS        *string           `json:"css"`
		Assets     *string           `json:"assets"`
		Head       json.RawMessage   `json:"head"`
		Lang       *string           `json:"lang"`
		Config     []json.RawMessage `json:"config"`
		ConfigFile string            `json:"config_file"`
		Errors     []json.RawMessage `json:"errors"`
		Context    []*ContextVar     `json:"context"`
		Islands    json.RawMessage   `json:"islands"`
		Identity   *IdentityConfig   `json:"identity"`
		Crons      []*Cron           `json:"crons"`
		Jobs       []*Job            `json:"jobs"`
		Forms      *FormsConfig      `json:"forms"`
		DB         *DB               `json:"db"`
		API        []*API            `json:"api"`
		Raw        []*Raw            `json:"raw"`
	}
	if err := strict(data, &raw); err != nil {
		return nil, fmt.Errorf("host: manifest: %v", err)
	}
	if raw.V == nil {
		return nil, fmt.Errorf("host: manifest: missing \"v\"")
	}
	m := &Manifest{V: *raw.V, Name: raw.Name, Routes: raw.Routes, External: raw.External, Endpoints: raw.Endpoints, ConfigFile: raw.ConfigFile, Context: raw.Context, Identity: raw.Identity, Crons: raw.Crons, Jobs: raw.Jobs, Forms: raw.Forms, DB: raw.DB, API: raw.API, Raw: raw.Raw}
	cfg, err := decodeConfig(raw.Config)
	if err != nil {
		return nil, fmt.Errorf("host: manifest: %v", err)
	}
	m.Config = cfg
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
	islands, err := decodeIslands(raw.Islands)
	if err != nil {
		return nil, err
	}
	m.Islands = islands
	assets, err := decodeAssets(raw.Assets)
	if err != nil {
		return nil, err
	}
	m.Assets = assets
	for i, rc := range raw.Components {
		var c struct {
			Name     string                    `json:"name"`
			IR       json.RawMessage           `json:"ir"`
			State    map[string]StateField     `json:"state"`
			Events   []string                  `json:"events"`
			Key      json.RawMessage           `json:"key"`
			Deferred map[string]*DeferredGroup `json:"deferred"`
			Title    json.RawMessage           `json:"title"`
			Crumbs   json.RawMessage           `json:"crumbs"`
			// page.go
			TitleCall  bool `json:"title_call"`
			CrumbsCall bool `json:"crumbs_call"`
			// bind.go
			OnChange bool     `json:"on_change"`
			Live     *bool    `json:"live"`
			Embedded bool     `json:"embedded"`
			Shared   bool     `json:"shared"`
			Children bool     `json:"children"`
			HTMLM    []string `json:"html_methods"`
			Slots    []string `json:"slots"`
			// reads.go
			Reads []*Read      `json:"reads"`
			Mount *EngineMount `json:"mount"`
			// writes.go
			Writes []*Write `json:"writes"`
			// form.go
			RowForms map[string]*FormDecl `json:"row_forms"`
		}
		at := fmt.Sprintf("components[%d]", i)
		if err := strict(rc, &c); err != nil {
			return nil, fmt.Errorf("host: manifest: %s: %v", at, err)
		}
		if c.Name != "" {
			at += " (" + c.Name + ")"
		}
		comp := &Component{Name: c.Name, State: c.State, Events: c.Events, Deferred: c.Deferred, OnChange: c.OnChange, Embedded: c.Embedded, Children: c.Children, HTMLMethods: c.HTMLM, Slots: c.Slots, Reads: c.Reads, Mount: c.Mount, Writes: c.Writes, TitleCall: c.TitleCall, CrumbsCall: c.CrumbsCall, Live: c.Live, RowForms: c.RowForms}
		comp.Shared = c.Shared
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
	if m.Errors, err = decodeErrorPages(raw.Errors); err != nil {
		return nil, err
	}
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
	if err := m.checkContext(); err != nil {
		return fail("%v", err)
	}
	if err := m.checkIdentity(); err != nil { // identity.go
		return fail("%v", err)
	}
	if err := m.checkEmbeddedSet(); err != nil {
		return fail("%v", err)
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
		c.vars, c.liveSet = m.vars, m.live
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
		if m.live[r.Component] != nil {
			return fail("%s: %s renders component %q, which is embedded: a call places it, no route does", at, r.Path, r.Component)
		}
		if paths[r.Path] {
			return fail("%s: a second route for %s", at, r.Path)
		}
		paths[r.Path] = true
	}
	if err := m.nameRoutes(); err != nil { // routes.go
		return fail("%v", err)
	}
	if err := m.checkConfig(); err != nil {
		return fail("%v", err)
	}
	if err := m.checkEndpoints(); err != nil {
		return fail("%v", err)
	}
	if err := m.checkCaches(); err != nil {
		return fail("%v", err)
	}
	if err := m.checkHead(); err != nil {
		return fail("%v", err)
	}
	if err := m.checkIslands(); err != nil {
		return fail("%v", err)
	}
	if err := m.checkCrons(); err != nil {
		return fail("%v", err)
	}
	if err := m.checkJobs(); err != nil { // job.go
		return fail("%v", err)
	}
	if err := m.Forms.check(); err != nil { // form.go
		return fail("forms: %v", err)
	}
	if err := m.checkReads(); err != nil { // reads.go
		return fail("%v", err)
	}
	if err := m.checkWrites(); err != nil { // writes.go
		return fail("%v", err)
	}
	if err := m.checkAPI(); err != nil { // api.go
		return fail("%v", err)
	}
	if err := m.checkRaw(); err != nil { // stream.go
		return fail("%v", err)
	}
	if err := m.checkLimits(); err != nil { // limit.go
		return fail("%v", err)
	}
	if err := m.checkTokens(); err != nil { // tokens.go
		return fail("%v", err)
	}
	if err := m.checkLayouts(tpls); err != nil {
		return err
	}
	if err := m.checkErrorPages(tpls); err != nil {
		return err
	}
	return m.checkLinks() // routes.go
}

func (c *Component) check(at string, tpls map[string]*Template) error {
	if c.IR == nil {
		return fmt.Errorf("%s: missing \"ir\"", at)
	}
	if c.Embedded {
		if err := c.checkEmbedded(at); err != nil {
			return err
		}
	}
	if err := c.checkShared(at); err != nil {
		return err
	}
	if err := c.checkStatic(at); err != nil {
		return err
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
	writes := map[string]bool{}
	for i, w := range c.Writes {
		wat := fmt.Sprintf("%s.writes[%d]", at, i)
		if w == nil {
			return fmt.Errorf("%s: null", wat)
		}
		if !isIdent(w.Name) {
			return fmt.Errorf("%s.name: %q isn't a write's name: a letter or _, then letters, digits and _", wat, w.Name)
		}
		if writes[w.Name] {
			return fmt.Errorf("%s (%s): a second write named %s", wat, w.Name, w.Name)
		}
		writes[w.Name] = true
		if c.events[w.Name] {
			return fmt.Errorf("%s (%s): the host takes an event %s too (events): a write's event is the engine's alone", wat, w.Name, w.Name)
		}
		c.events[w.Name] = true // the IR binds it like any event
	}
	params := map[string]string{}
	c.urls = nil
	c.signals = map[string]StateField{}
	c.formTypes = nil
	c.rowFormTypes = nil
	for _, name := range slices.Sorted(maps.Keys(c.RowForms)) {
		if err := c.checkRowForm(at+".row_forms."+name, name, c.RowForms[name]); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.State)) {
		f := c.State[name]
		if f.Form != nil && f.Kind != KindForm {
			return fmt.Errorf("%s.state.%s: form declares a form field's form, and this one is %s", at, name, f.Kind)
		}
		if f.Kind != KindForm {
			continue
		}
		if err := c.checkForm(at+".state."+name, name, f); err != nil {
			return err
		}
	}
	for name, f := range c.State {
		if name == CtxName {
			return fmt.Errorf("%s.state.ctx: ctx is the engine's template built-in (ctx.user, ctx.can(\"perm\")), so no state field takes its name: name the field otherwise", at)
		}
		switch f.Kind {
		case KindForm:
			continue
		case KindString, KindInt, KindFloat, KindBool, KindAny, KindStream, KindPresence, KindHTML:
			if f.Kind == KindHTML && f.URL != "" {
				return fmt.Errorf("%s.state.%s: markup (kind html) binds from no URL: the host sets it", at, name)
			}
			if f.Accept != "" || f.MaxSize != 0 || f.MaxEntries != 0 {
				return fmt.Errorf("%s.state.%s: accept, max_size and max_entries are an upload field's, and this one is %s", at, name, f.Kind)
			}
			if f.Initial != nil {
				return fmt.Errorf("%s.state.%s: initial is a signal's; a %s field's value is the host's", at, name, f.Kind)
			}
		case KindUpload:
			if err := f.checkUpload(); err != nil {
				return fmt.Errorf("%s.state.%s: %v", at, name, err)
			}
			if f.Initial != nil {
				return fmt.Errorf("%s.state.%s: initial is a signal's; a %s field's value is the host's", at, name, f.Kind)
			}
		case KindSignal:
			if f.URL != "" {
				return fmt.Errorf("%s.state.%s: a signal binds from no URL: the browser keeps it", at, name)
			}
			if err := c.checkField(at+".state."+name, f); err != nil {
				return err
			}
			v, err := Canon(f.Initial)
			if err != nil {
				return fmt.Errorf("%s.state.%s.initial: %v", at, name, err)
			}
			f.Initial = v
			if f, err = c.checkSignal(at+".state."+name, name, f); err != nil {
				return err
			}
			c.State[name] = f
			c.signals[name] = f
			continue
		default:
			return fmt.Errorf("%s.state.%s: kind %q, not string, int, float, bool, any, html, signal, stream, presence, upload or form", at, name, f.Kind)
		}
		if err := c.checkField(at+".state."+name, f); err != nil {
			return err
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
	if err := c.checkDerived(at); err != nil {
		return err
	}
	if err := c.checkBinds(at); err != nil {
		return err
	}
	if c.Key != nil {
		if (c.Key.Const == nil) == (c.Key.Path == nil) {
			return fmt.Errorf("%s.key: a key has const or path, one of them", at)
		}
		if c.Key.Path != nil {
			f, ok := c.State[c.Key.Path[0]]
			if !ok {
				return fmt.Errorf("%s.key.path: the state declares no field %q", at, c.Key.Path[0])
			}
			if f.Kind == KindSignal {
				return fmt.Errorf("%s.key.path: %s is a signal, which the browser keeps: a key is the host's state", at, c.Key.Path[0])
			}
		}
	}
	if err := c.checkDeferred(at); err != nil {
		return err
	}
	if err := c.checkPage(at); err != nil {
		return err
	}
	state := c.State
	if state == nil {
		state = map[string]StateField{}
	}
	if len(c.Slots) > 0 {
		state = maps.Clone(state)
		for _, s := range c.Slots {
			state[s] = StateField{Kind: KindAny}
		}
	}
	sc := &scope{fields: state, events: c.events, tpls: tpls, live: c.liveSet, children: c.Children, htmlMethods: nameSet(c.HTMLMethods), cvars: c.vars, deferred: c.deferredOf, groups: map[string]bool{}, uses: c.collectUses()}
	if sc.deferred == nil {
		sc.deferred = map[string]string{}
	}
	for g := range c.Deferred {
		sc.groups[g] = true
	}
	c.partGroups = map[string]string{}
	sc.parts = c.partGroups
	if err := c.IR.compile(at+".ir", sc); err != nil {
		return err
	}
	if err := c.checkSharedTree(at); err != nil {
		return err
	}
	for _, g := range sortedKeys(c.partGroups) {
		c.deferGroups = append(c.deferGroups, ui.DeferGroup{Name: g})
	}
	placeIslands(c.IR, c.Name)
	c.track()
	return nil
}

// hasUploads reports whether the component has an upload field.
func (c *Component) hasUploads() bool {
	for _, f := range c.State {
		if f.Kind == KindUpload {
			return true
		}
	}
	return false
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
		if f.Kind == KindSignal {
			return fmt.Errorf("host: %s's state has %q, a signal: the browser keeps it, and the host never returns it", c.Name, k)
		}
		if f.Kind == KindUpload {
			return fmt.Errorf("host: %s's state has %q, an upload field: the engine keeps it, and a host returns none", c.Name, k)
		}
		v := st[k]
		if v == nil || f.Kind == KindAny {
			continue
		}
		ok = false
		switch x := v.(type) {
		case string:
			ok = f.Kind == KindString || f.Kind == KindHTML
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
	case KindHTML:
		return "markup (a string, kind html)"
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
