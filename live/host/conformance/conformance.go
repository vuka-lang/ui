// Package conformance is the host conformance corpus: the fixtures any
// host SDK must pass (vuka-lang/vuka docs/design/host-parity.md, "The
// conformance suite"). Each fixture is a group — one app, described in a
// language-neutral form, and the cases a client plays against it through
// the real engine: HTTP requests and live sockets, the replies they must
// get. A host SDK turns the app into an app of its language (a small
// generator: the markup is the same in every language, only the
// declarations and the handlers' few operations are spelled per
// language); vuka-lang/web's cmd/vuka-conformance starts that app with
// its engine and plays the cases.
//
// The corpus is JSON (corpus/*.json, embedded as Corpus), read by any
// language's standard library. The format is the types below; FORMAT.md
// beside them spells it out for an SDK's generator.
package conformance

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Corpus is the corpus: corpus/<group>.json, one group per file.
//
//go:embed corpus/*.json
var Corpus embed.FS

// Format is FORMAT.md: the corpus's format, for an SDK's generator.
//
//go:embed FORMAT.md
var Format string

// Group is one fixture: an app and the cases played against it, each on
// a fresh start of the app (the cases of a group share nothing but the
// app's code: a case starts with an empty host store, no sessions, no
// visitors).
type Group struct {
	// Group is the group's name, its file's name without .json.
	Group string `json:"group"`
	// Capability is the parity matrix row the group tests (Capabilities).
	Capability string `json:"capability"`
	// Doc says what the group pins, for its report.
	Doc string `json:"doc,omitempty"`
	// Dev runs the app in development (VUKA_DEV=1): errors carry their
	// messages, the engine logs the host's err frames.
	Dev bool `json:"dev,omitempty"`
	// Todo lists what the group doesn't cover yet: behaviours of its
	// capability in flight or not yet expressible, for the report.
	Todo  []string `json:"todo,omitempty"`
	App   App      `json:"app"`
	Cases []Case   `json:"cases"`
}

// App is the app a host builds, in the corpus's neutral form.
type App struct {
	// Name is the app's name: the title of a page without one.
	Name       string      `json:"name"`
	Pages      []Page      `json:"pages"`
	Layouts    []Layout    `json:"layouts,omitempty"`
	Components []Template  `json:"components,omitempty"`
	Guards     []Guard     `json:"guards,omitempty"`
	Endpoints  []Endpoint  `json:"endpoints,omitempty"`
	Context    []Processor `json:"context,omitempty"`
	Crons      []Cron      `json:"crons,omitempty"`
	Jobs       []JobDef    `json:"jobs,omitempty"`
	// Head is the document's head file (layouts/head.vuka.html): markup
	// every page's <head> holds.
	Head string `json:"head,omitempty"`
	// Errors are the error pages, by status ("404") or "default":
	// markup reading status, statusText and message.
	Errors map[string]string `json:"errors,omitempty"`
	// Store is the host's own memory, shared by every call of the app
	// (a module's globals): keys and their starting values.
	Store map[string]any `json:"store,omitempty"`
	// Config declares the app's settings tables, and Files the project
	// files beside the app (vuka.toml), by name.
	Config []ConfigSection   `json:"config,omitempty"`
	Files  map[string]string `json:"files,omitempty"`
	// Users is the app's users table, by id, when it signs visitors in
	// (the identity capability): each a record with optional "perms".
	Users    map[string]map[string]any `json:"users,omitempty"`
	Identity map[string]any            `json:"identity,omitempty"`
	// DB is the app's database: an SQLite file (app.db beside the app) the
	// host creates and seeds at startup, declares as its [db], and runs
	// its pages' queries and writes against.
	DB *DBApp `json:"db,omitempty"`
	// API declares path prefixes other clients call: token-only routes
	// and CORS (the manifest's "api", as given).
	API []API `json:"api,omitempty"`
	// Raw are path prefixes the host answers whole, any method, bodies
	// streamed (the manifest's "raw"): each a raw handler's operations.
	Raw []RawHandler `json:"raw,omitempty"`
}

// RawHandler answers the requests under Prefix no route of the engine
// takes; its operations end with a respond, a stream or an echo.
type RawHandler struct {
	Prefix string `json:"prefix"`
	Do     []Op   `json:"do"`
	Limit  *Limit `json:"limit,omitempty"`
}

// Limit is a route's, an endpoint's or a prefix's rate limit, as the
// manifest has it: Rate (+ Burst) requests of one client per window of
// Per; Key "" or "user" counts the signed-in user (the client address
// when nobody is), "ip" the address alone; Events, on a page, counts its
// live events too.
type Limit struct {
	Rate   int    `json:"rate"`
	Per    string `json:"per,omitempty"`
	Burst  int    `json:"burst,omitempty"`
	Key    string `json:"key,omitempty"`
	Events bool   `json:"events,omitempty"`
}

// API is one of the app's API prefixes: the manifest's "api" entry a host
// declares for it.
type API struct {
	Prefix    string `json:"prefix"`
	TokenOnly bool   `json:"token_only,omitempty"`
	CORS      *CORS  `json:"cors,omitempty"`
	Limit     *Limit `json:"limit,omitempty"`
}

// CORS is an API prefix's cross-origin settings, as the manifest has them.
type CORS struct {
	Origins       []string `json:"origins"`
	Methods       []string `json:"methods,omitempty"`
	Headers       []string `json:"headers,omitempty"`
	ExposeHeaders []string `json:"expose_headers,omitempty"`
	Credentials   bool     `json:"credentials,omitempty"`
	MaxAge        string   `json:"max_age,omitempty"`
}

// DBApp is the app's database: the statements seeding it, run in order on
// a fresh file.
type DBApp struct {
	Seed []string `json:"seed"`
}

// Query is a field's declared read (the manifest's "reads"): the engine
// fills the field with its rows — every row, or with One the first or
// null. Params gives each :name placeholder its source; a placeholder
// not named binds the URL field of its name.
type Query struct {
	SQL    string            `json:"sql"`
	Params map[string]Source `json:"params,omitempty"`
	One    bool              `json:"one,omitempty"`
}

// WriteDef is a page's declared write (the manifest's "writes"): a
// mutation the engine runs when the event of its name fires, then its
// Reread queries, with no host call.
type WriteDef struct {
	Name   string            `json:"name"`
	SQL    string            `json:"sql"`
	Params map[string]Source `json:"params,omitempty"`
	Reread []string          `json:"reread,omitempty"`
}

// Source is a query's or a write's parameter source, one of: Arg, the
// event's argument at that position (writes only); Form, a field of the
// submit's form (writes only); Field, a URL-bound field (Default its
// value when the URL leaves it out); Visitor ("id", "user.id",
// "values.<key>"); Config, a dotted settings key.
type Source struct {
	Arg     *int   `json:"arg,omitempty"`
	Form    string `json:"form,omitempty"`
	Field   string `json:"field,omitempty"`
	Default any    `json:"default,omitempty"`
	Visitor string `json:"visitor,omitempty"`
	Config  string `json:"config,omitempty"`
}

// Page is a live page: a route, its component's state, handlers and
// markup.
type Page struct {
	Name string `json:"name"` // the component's name
	Path string `json:"path"` // the route, "/rooms/{room}"
	// Route is the route's name, which links name it by; absent: its
	// path's (/rooms/{room} is rooms.room beside /rooms, else rooms).
	Route  string  `json:"route,omitempty"`
	Markup string  `json:"markup"`
	Fields []Field `json:"fields,omitempty"`
	// Mount, Update and Info are the lifecycle hooks' operations; Update
	// runs on a patch to another URL of the route (its URL fields bound
	// already), Info on a topic's message ({"data": true} its data).
	Mount  []Op `json:"mount,omitempty"`
	Update []Op `json:"update,omitempty"`
	Info   []Op `json:"info,omitempty"`
	// Events are the page's events, by the name its markup sends.
	Events []Event `json:"events,omitempty"`
	// Writes are the page's declared writes (the app's db), each taking
	// the event of its name.
	Writes []WriteDef `json:"writes,omitempty"`
	// Loads are the deferred groups' loaders, by group.
	Loads map[string][]Op `json:"loads,omitempty"`
	// OnChange, when set, runs after each bound field's write.
	OnChange []Op `json:"on_change,omitempty"`
	// Subscribe is the page's topics: a template over its fields
	// ("room:{room}"), re-expanded as they change.
	Subscribe string `json:"subscribe,omitempty"`
	// Key is the shared broadcast key: absent never shared, "" shared
	// by URL and state.
	Key *string `json:"key,omitempty"`
	// Layouts is the page's layout chain, outermost first; absent or
	// empty: none.
	Layouts []string `json:"layouts,omitempty"`
	Guards  []string `json:"guards,omitempty"`
	// Title and Crumbs are templates over the page's URL fields.
	Title  string  `json:"title,omitempty"`
	Crumbs []Crumb `json:"crumbs,omitempty"`
	// Auth is the route's gate: "user", or "perm:<p>" (identity).
	Auth string `json:"auth,omitempty"`
	// Cache keeps the page's mount: its ttl in seconds and tags.
	Cache *Cache `json:"cache,omitempty"`
	// Limit is the route's rate limit.
	Limit *Limit `json:"limit,omitempty"`
}

// Field is a state field. Kind is int, float, string, bool, any or html
// (host state), signal (a browser signal), stream, presence or upload
// (engine-held).
type Field struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Default any    `json:"default,omitempty"`
	// URL binds the field from the route's path parameter or the query
	// parameter of its name.
	URL bool `json:"url,omitempty"`
	// Bind makes the field one the page's inputs write (bind:value),
	// with the browser's debounce in milliseconds.
	Bind *int `json:"bind,omitempty"`
	// Defer puts the field in a deferred group loaded after the page
	// renders, When "mount" (default) or "visible".
	Defer string `json:"defer,omitempty"`
	When  string `json:"when,omitempty"`
	// Signal's kind of value (kind "signal"): int, string, bool.
	Of string `json:"of,omitempty"`
	// Key is a stream row's key member (kind "stream").
	Key string `json:"key,omitempty"`
	// Topic is the field naming a presence list's topic (kind
	// "presence").
	Topic string `json:"topic,omitempty"`
	// Accept, MaxSize and MaxEntries are an upload field's rules.
	Accept     string `json:"accept,omitempty"`
	MaxSize    int64  `json:"max_size,omitempty"`
	MaxEntries int    `json:"max_entries,omitempty"`
	// Query, on a field of kind any, is the declared read that fills it
	// (the app's db).
	Query *Query `json:"query,omitempty"`
}

// Event is one of a page's events: its arguments, in order, and its
// operations. Form, instead of Params, makes it a form's submit taking
// the form's fields.
type Event struct {
	Name   string  `json:"name"`
	Params []Param `json:"params,omitempty"`
	Form   []Param `json:"form,omitempty"`
	Do     []Op    `json:"do,omitempty"`
}

// Param is an argument (or a form field) and its kind: int, float,
// string, bool, any.
type Param struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// Layout is markup around pages: {children} where the page renders.
type Layout struct {
	Name   string `json:"name"`
	Markup string `json:"markup"`
}

// Template is a stateless template component (components/<Name>.vuka.html).
type Template struct {
	Name   string `json:"name"`
	Markup string `json:"markup"`
}

// Guard runs before a guarded page mounts: its operations may redirect
// or refuse; running out of them lets the page through.
type Guard struct {
	Name string `json:"name"`
	Do   []Op   `json:"do"`
}

// Endpoint is a plain request/response route: Params gives path
// parameters their kinds; its operations end with a respond.
type Endpoint struct {
	Method string            `json:"method"`
	Path   string            `json:"path"`
	Params map[string]string `json:"params,omitempty"`
	Do     []Op              `json:"do"`
	Auth   string            `json:"auth,omitempty"`
	Cache  *Cache            `json:"cache,omitempty"`
	Limit  *Limit            `json:"limit,omitempty"`
}

// Processor is a template variable's processor: Value is what it gives
// (an object), computed at each run; Personal makes it the visitor's.
type Processor struct {
	Name     string   `json:"name"`
	Fields   []string `json:"fields"`
	Value    Expr     `json:"value"`
	Personal bool     `json:"personal,omitempty"`
	// Count, when set, is a store key each run adds one to.
	Count string `json:"count,omitempty"`
}

// Cron is a function the engine runs on its schedule.
type Cron struct {
	Name string `json:"name"`
	Spec string `json:"spec"`
	Do   []Op   `json:"do"`
}

// JobDef is a function the engine runs from a queue: Params are its
// arguments in order, as an event's; Retries how many more attempts a
// failed run gets; Timeout and Unique in seconds.
type JobDef struct {
	Name    string  `json:"name"`
	Queue   string  `json:"queue,omitempty"`
	Retries int     `json:"retries,omitempty"`
	Timeout float64 `json:"timeout,omitempty"`
	Unique  float64 `json:"unique,omitempty"`
	Params  []Param `json:"params,omitempty"`
	Do      []Op    `json:"do"`
}

// ConfigSection is a settings table the app declares: its fields' kinds
// and defaults.
type ConfigSection struct {
	Section  string            `json:"section"`
	Fields   map[string]string `json:"fields"`
	Defaults map[string]any    `json:"defaults,omitempty"`
}

// Crumb is a breadcrumb: Label and Href templates over the page's URL
// fields; no Href for the page itself.
type Crumb struct {
	Label string `json:"label"`
	Href  string `json:"href,omitempty"`
}

// Cache declares a page's or a GET endpoint's cache.
type Cache struct {
	TTL      float64  `json:"ttl"`
	Tags     []string `json:"tags,omitempty"`
	Personal bool     `json:"personal,omitempty"`
}

// Op is one operation of a handler (FORMAT.md, "Operations"): an object
// whose first key names it.
type Op = map[string]any

// Expr is a value a handler computes (FORMAT.md, "Expressions").
type Expr = any

// Case is a scripted visit: steps in order, each checked as it runs.
type Case struct {
	Name  string `json:"name"`
	Doc   string `json:"doc,omitempty"`
	Steps []Step `json:"steps"`
}

// Step is one thing the client does, and what it must get. Exactly one
// of Get, Request, Join, Event, Navigate, Until, Send, Close, Upload,
// Burst, Wait is set.
type Step struct {
	// Get is an HTTP GET of a path; Request any request.
	Get     string   `json:"get,omitempty"`
	Request *Request `json:"request,omitempty"`
	// Join loads the page at a path and joins its live socket, named As.
	Join string `json:"join,omitempty"`
	As   string `json:"as,omitempty"`
	// V2 joins with protocol v2 and the stream extension.
	V2 bool `json:"v2,omitempty"`
	// Event sends an event to a socket's page (On) and waits for its
	// reply: Args its arguments, Form a form's fields, Kind the DOM
	// event (click; submit with Form), Value an input's value, Target a
	// target other than "<instance>:<Event>".
	Event  string              `json:"event,omitempty"`
	On     string              `json:"on,omitempty"`
	Args   []any               `json:"args,omitempty"`
	Form   map[string][]string `json:"form,omitempty"`
	Kind   string              `json:"kind,omitempty"`
	Value  *string             `json:"value,omitempty"`
	Target string              `json:"target,omitempty"`
	// TargetIn, in place of Target, is a regular expression whose
	// first group finds the target in the page's join render (a kit
	// control's push: "c1:4").
	TargetIn string `json:"target_in,omitempty"`
	// Navigate moves a socket's page to a URL (Patch: the same route).
	Navigate string `json:"navigate,omitempty"`
	Patch    bool   `json:"patch,omitempty"`
	// Until waits for a message on a socket whose markup holds the text.
	Until string `json:"until,omitempty"`
	// Send sends a raw message (its "type" and the rest) and waits for
	// nothing.
	Send map[string]any `json:"send,omitempty"`
	// Close closes a socket.
	Close string `json:"close,omitempty"`
	// Upload sends a file to a socket's page's upload field.
	Upload *Upload `json:"upload,omitempty"`
	// Burst sends Count events to a socket at once, then reads their
	// replies: each must arrive in order and hold Each with {n} the
	// event's number from From.
	Burst *Burst `json:"burst,omitempty"`
	// Wait pauses, in milliseconds (a schedule's tick).
	Wait int `json:"wait,omitempty"`

	// Browser names the cookie jar the step's requests carry (default
	// "main"): two browsers are two visitors.
	Browser string `json:"browser,omitempty"`
	// Timeout is the step's limit in milliseconds (default 10000).
	Timeout int `json:"timeout,omitempty"`

	Expect
}

// Request is an HTTP request.
type Request struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	JSON    any               `json:"json,omitempty"`
	Text    *string           `json:"text,omitempty"`
	Size    int               `json:"size,omitempty"` // a body of Size bytes
	Type    string            `json:"type,omitempty"` // its Content-Type
	Headers map[string]string `json:"headers,omitempty"`
}

// Upload is a file sent to an upload field.
type Upload struct {
	On    string `json:"on"`
	Field string `json:"field"`
	Name  string `json:"name"`
	Type  string `json:"type,omitempty"`
	Data  string `json:"data"`
}

// Burst is Count events of one name sent at once.
type Burst struct {
	On    string `json:"on"`
	Event string `json:"event"`
	Args  []any  `json:"args,omitempty"`
	Count int    `json:"count"`
	Each  string `json:"each"`
	From  int    `json:"from"`
}

// Expect is what a step's answer must be. HTTP: Status, Location,
// Headers, JSON (the body, equal), Contains and Absent (the body). A
// live reply: Contains and Absent (the markup the message carries),
// Raw (the message's JSON text), Error (the reply is an error holding
// the text; "*" any), Redirect (a redirect to the URL), Result (the
// event's result), URL (a navigation's new URL), Title (the document
// title it carries).
type Expect struct {
	Status   int               `json:"status,omitempty"`
	Location string            `json:"location,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	JSON     any               `json:"json,omitempty"`
	Contains []string          `json:"contains,omitempty"`
	Absent   []string          `json:"absent,omitempty"`
	Raw      []string          `json:"raw,omitempty"`
	Error    string            `json:"error,omitempty"`
	Redirect string            `json:"redirect,omitempty"`
	Result   any               `json:"result,omitempty"`
	// Length is the HTTP body's length in bytes.
	Length *int `json:"length,omitempty"`
}

// Capabilities are the parity matrix's rows the corpus covers, in the
// order a report lists them.
var Capabilities = []string{
	"pages", "protocol", "broadcasts", "endpoints", "layouts", "guards",
	"components", "kit", "signals", "bind", "form_errors", "deferred", "streams",
	"presence", "uploads", "flash", "error_pages", "sessions", "context",
	"config", "titles", "push", "crons", "identity", "cache", "api", "routes",
	"streamed", "raw", "jobs", "limits", "writes",
}

// Load reads every group of fsys's corpus/*.json (or *.json at its root
// when it has no corpus directory), checked, sorted by capability and
// name.
func Load(fsys fs.FS) ([]*Group, error) {
	dir := "corpus"
	if st, err := fs.Stat(fsys, dir); err != nil || !st.IsDir() {
		dir = "."
	}
	names, err := fs.Glob(fsys, path.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	var groups []*Group
	for _, n := range names {
		b, err := fs.ReadFile(fsys, n)
		if err != nil {
			return nil, err
		}
		g, err := Decode(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		if want := strings.TrimSuffix(path.Base(n), ".json"); g.Group != want {
			return nil, fmt.Errorf("%s: group %q, not its file's name %q", n, g.Group, want)
		}
		groups = append(groups, g)
	}
	rank := func(c string) int { return slices.Index(Capabilities, c) }
	sort.SliceStable(groups, func(i, j int) bool {
		if a, b := rank(groups[i].Capability), rank(groups[j].Capability); a != b {
			return a < b
		}
		return groups[i].Group < groups[j].Group
	})
	return groups, nil
}

// Decode reads one group, strictly: an unknown key is an error.
func Decode(b []byte) (*Group, error) {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	var g Group
	if err := dec.Decode(&g); err != nil {
		return nil, err
	}
	if err := g.Check(); err != nil {
		return nil, err
	}
	return &g, nil
}

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Check is the group's own consistency: names, capabilities, the steps'
// sockets and the operations' names.
func (g *Group) Check() error {
	if g.Group == "" {
		return fmt.Errorf("no group name")
	}
	if !slices.Contains(Capabilities, g.Capability) {
		return fmt.Errorf("capability %q isn't one of %v", g.Capability, Capabilities)
	}
	if g.App.Name == "" {
		return fmt.Errorf("the app has no name")
	}
	if len(g.Cases) == 0 {
		return fmt.Errorf("no cases")
	}
	pages := map[string]bool{}
	for _, p := range g.App.Pages {
		if !identRe.MatchString(p.Name) || pages[p.Name] {
			return fmt.Errorf("page %q: a name is an identifier, given once", p.Name)
		}
		pages[p.Name] = true
		if !strings.HasPrefix(p.Path, "/") {
			return fmt.Errorf("page %s: path %q isn't one", p.Name, p.Path)
		}
		fields := map[string]bool{}
		for _, f := range p.Fields {
			if !identRe.MatchString(f.Name) || fields[f.Name] {
				return fmt.Errorf("page %s: field %q: a name is an identifier, given once", p.Name, f.Name)
			}
			fields[f.Name] = true
			if !slices.Contains(fieldKinds, f.Kind) {
				return fmt.Errorf("page %s: field %s: kind %q isn't one of %v", p.Name, f.Name, f.Kind, fieldKinds)
			}
			if f.Query != nil {
				if f.Kind != "any" {
					return fmt.Errorf("page %s: field %s: a query fills a field of kind any, not %s", p.Name, f.Name, f.Kind)
				}
				if g.App.DB == nil {
					return fmt.Errorf("page %s: field %s: a query needs the app's db", p.Name, f.Name)
				}
			}
		}
		events := map[string]bool{}
		for _, e := range p.Events {
			if !identRe.MatchString(e.Name) || events[e.Name] {
				return fmt.Errorf("page %s: event %q: a name is an identifier, given once", p.Name, e.Name)
			}
			events[e.Name] = true
			if err := checkOps(e.Do); err != nil {
				return fmt.Errorf("page %s: event %s: %w", p.Name, e.Name, err)
			}
		}
		for _, w := range p.Writes {
			if !identRe.MatchString(w.Name) || events[w.Name] {
				return fmt.Errorf("page %s: write %q: a name is an identifier, given once, and no event's", p.Name, w.Name)
			}
			events[w.Name] = true
			if g.App.DB == nil {
				return fmt.Errorf("page %s: write %s: a write needs the app's db", p.Name, w.Name)
			}
		}
		for what, ops := range map[string][]Op{"mount": p.Mount, "update": p.Update, "info": p.Info, "on_change": p.OnChange} {
			if err := checkOps(ops); err != nil {
				return fmt.Errorf("page %s: %s: %w", p.Name, what, err)
			}
		}
		for gname, ops := range p.Loads {
			if err := checkOps(ops); err != nil {
				return fmt.Errorf("page %s: loads %s: %w", p.Name, gname, err)
			}
		}
	}
	for _, gd := range g.App.Guards {
		if err := checkOps(gd.Do); err != nil {
			return fmt.Errorf("guard %s: %w", gd.Name, err)
		}
	}
	for _, e := range g.App.Endpoints {
		if err := checkOps(e.Do); err != nil {
			return fmt.Errorf("endpoint %s %s: %w", e.Method, e.Path, err)
		}
	}
	prefixes := map[string]bool{}
	for _, r := range g.App.Raw {
		if !strings.HasPrefix(r.Prefix, "/") || prefixes[r.Prefix] {
			return fmt.Errorf("raw %q: a prefix is a path, given once", r.Prefix)
		}
		prefixes[r.Prefix] = true
		if err := checkOps(r.Do); err != nil {
			return fmt.Errorf("raw %s: %w", r.Prefix, err)
		}
	}
	for _, c := range g.App.Crons {
		if err := checkOps(c.Do); err != nil {
			return fmt.Errorf("cron %s: %w", c.Name, err)
		}
	}
	jobNames := map[string]bool{}
	for _, j := range g.App.Jobs {
		if !identRe.MatchString(j.Name) || jobNames[j.Name] {
			return fmt.Errorf("job %q: a name is an identifier, given once", j.Name)
		}
		jobNames[j.Name] = true
		if err := checkOps(j.Do); err != nil {
			return fmt.Errorf("job %s: %w", j.Name, err)
		}
	}
	names := map[string]bool{}
	for _, c := range g.Cases {
		if c.Name == "" || names[c.Name] {
			return fmt.Errorf("case %q: a name is given once", c.Name)
		}
		names[c.Name] = true
		sockets := map[string]bool{}
		for i, s := range c.Steps {
			if err := s.check(sockets); err != nil {
				return fmt.Errorf("case %q: step %d: %w", c.Name, i+1, err)
			}
		}
	}
	return nil
}

var fieldKinds = []string{"int", "float", "string", "bool", "any", "html", "signal", "stream", "presence", "upload"}

// Ops are the operations' names (FORMAT.md, "Operations").
var Ops = []string{
	"set", "store", "publish", "fail", "invalid", "flash", "session_set",
	"session_delete", "cycle", "navigate", "patch", "push_event", "result",
	"refresh", "stream_insert", "stream_delete", "track", "sign_in",
	"sign_out", "if", "redirect", "refuse", "respond", "read_uploads",
	"stream", "echo", "enqueue", "cancel_job", "permanent",
}

func checkOps(ops []Op) error {
	for _, op := range ops {
		name := OpName(op)
		if name == "" {
			return fmt.Errorf("operation %v names none of %v", op, Ops)
		}
		if name == "if" {
			for _, k := range []string{"then", "else"} {
				sub, _ := op[k].([]any)
				var list []Op
				for _, s := range sub {
					m, ok := s.(map[string]any)
					if !ok {
						return fmt.Errorf("if: %s holds %v, not an operation", k, s)
					}
					list = append(list, m)
				}
				if err := checkOps(list); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// OpName is the operation op is: the one key of op that is an
// operation's name ("" for none or several).
func OpName(op Op) string {
	found := ""
	for k := range op {
		if slices.Contains(Ops, k) {
			if found != "" {
				return ""
			}
			found = k
		}
	}
	return found
}

func (s *Step) check(sockets map[string]bool) error {
	n := 0
	for _, set := range []bool{s.Get != "", s.Request != nil, s.Join != "", s.Event != "", s.Navigate != "", s.Until != "", s.Send != nil, s.Close != "", s.Upload != nil, s.Burst != nil, s.Wait > 0} {
		if set {
			n++
		}
	}
	if n != 1 {
		return fmt.Errorf("a step does one thing, this one %d", n)
	}
	on := s.On
	switch {
	case s.Join != "":
		if s.As == "" {
			return fmt.Errorf("join %s: no as", s.Join)
		}
		sockets[s.As] = true
		return nil
	case s.Close != "":
		on = s.Close
	case s.Upload != nil:
		on = s.Upload.On
	case s.Burst != nil:
		on = s.Burst.On
	case s.Event == "" && s.Navigate == "" && s.Until == "" && s.Send == nil:
		return nil
	}
	if !sockets[on] {
		return fmt.Errorf("socket %q: no join named it", on)
	}
	return nil
}

// Count is the corpus's cases by capability.
func Count(groups []*Group) map[string]int {
	out := map[string]int{}
	for _, g := range groups {
		out[g.Capability] += len(g.Cases)
	}
	return out
}
