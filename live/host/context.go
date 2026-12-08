package host

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Template variables (vuka-lang/vuka docs/design/host-engine.md, "Context
// processors"): what a Go app's context processors are, for a host's
// templates. The manifest's "context" declares the host's own —
//
//	"context": [{"name": "site", "fields": ["title", "year"]}, {"name": "cart", "personal": true}]
//
// — and the engine gives built-ins (Builtins) with no host call. Every
// tree — a page's, a layout's, a template component's — reads one by a
// bare path whose root no loop around it binds and no field of the state
// (no param of a template) names, {site.title}; a layout, which has no
// state of its own, reads a variable before the page's state. A read goes
// through the render's variable source (ui.VarSourceOf): package web's
// store, which runs the variable's processor when a render first reads it
// — the host's context call, or the engine's own for a built-in — at most
// once per request or live event, keeps the value out of the page's
// state, and records the read against the instance rendering. A result's
// "refresh" (event, info, update) makes the processors of the variables
// it names run again on their next read, which the render after the call
// is: the spots showing them change in that call's reply. A page whose
// render reads a personal variable shares no broadcast render
// (ui.ReadPersonal): its value is one visitor's.

// ContextVar is a template variable: its name, the fields a read may name
// after it (nil: any — a host that doesn't know them), and whether its
// value is one visitor's own (Personal).
type ContextVar struct {
	Name     string   `json:"name"`
	Fields   []string `json:"fields,omitempty"`
	Personal bool     `json:"personal,omitempty"`

	// Members are the members of a field whose value the host knows the
	// shape of, by the field's dotted path from the variable ("nav" for
	// ctx.shared.nav): a read naming another is an error. A path absent
	// reads any member.
	Members map[string][]string `json:"members,omitempty"`

	scalar bool // a value with no members (csrfToken): a built-in's alone
	fields map[string]bool
}

// Builtins are the template variables the engine gives every host app
// with no host call: request (the page's path, query — each parameter's
// first value — and path parameters), csrfToken (personal: the visitor's
// browser's token), messages (personal: the visitor's flash messages, a
// list of {"level", "text"}, messages.go), page (the page's title,
// component and route) and ctx (personal: the signed-in visitor, CtxName,
// and the app's shared data, ctx.shared: the manifest's variable SharedName).
// A manifest's variable can't take one of their names. The table grows as
// the engine gives more.
var Builtins = []*ContextVar{
	{Name: "csrfToken", Personal: true, scalar: true},
	{Name: CtxName, Fields: []string{"shared", "user"}, Personal: true},
	{Name: "messages", Personal: true},
	{Name: "page", Fields: []string{"component", "route", "title"}},
	{Name: "request", Fields: []string{"params", "path", "query"}},
}

// CtxName is the built-in variable of the signed-in visitor
// (vuka-lang/web#217): ctx.user is the user's record — null for an
// anonymous visitor, so if ctx.user tests a sign-in — and ctx.can("perm"),
// the IR's operation "can", whether the user has the perm, matched as the
// identity cap's gates match (PermMatch); ctx.can("ability", record) asks
// the host (can.go), and ctx.shared.name reads the app's shared data
// (SharedName). The engine fills it from the
// identity it holds, with no host call; a render reading it is personal,
// and so is a cached page whose tree reads it (CachedPerVisitor). The
// name is reserved: no state field, template variable or loop's item
// takes it.
const CtxName = "ctx"

// SharedName is the manifest's template variable that ctx.shared reads:
// the app's shared page data (what an Inertia app shares with every page),
// declared like any variable — its fields typed when it lists them, its
// processor the host's context call — but read only as ctx.shared.name,
// never bare.
const SharedName = "shared"

// CtxValue is ctx's value for the visitor signed in as u (nil: anonymous):
// {"user": the record, its id beside its members, "perms": u's perms}.
// The perms are read by can alone: a template reads ctx.user.
func CtxValue(u *User) map[string]any {
	if u == nil {
		return map[string]any{"user": nil, "perms": []any{}}
	}
	rec := map[string]any{}
	if m, err := Canon(u.Record); err == nil {
		if obj, ok := m.(map[string]any); ok {
			rec = obj
		}
	}
	if _, ok := rec["id"]; !ok {
		rec["id"] = u.ID
	}
	perms := make([]any, len(u.Perms))
	for i, p := range u.Perms {
		perms[i] = p
	}
	return map[string]any{"user": rec, "perms": perms}
}

// can is ctx.can(perm) for the render: whether the visitor ctx holds has
// the perm; false for an anonymous one, or where nothing gives ctx.
func (r *renderer) can(perm any) (bool, error) {
	s, ok := perm.(string)
	if !ok {
		return false, &EvalError{"can", "takes a perm's name, a string, not " + jsonType(perm)}
	}
	v := r.cvars[CtxName]
	if v == nil || r.ctx == nil {
		return false, nil
	}
	val, _ := r.contextVar(v).(map[string]any)
	perms, _ := val["perms"].([]any)
	for _, p := range perms {
		if g, ok := p.(string); ok && PermMatch(g, s) {
			return true, nil
		}
	}
	return false, nil
}

// IsBuiltin reports whether name is a built-in variable's.
func IsBuiltin(name string) bool {
	return slices.ContainsFunc(Builtins, func(v *ContextVar) bool { return v.Name == name })
}

// Vars is every variable a checked manifest's trees may read: the
// built-ins and its context, by name.
func (m *Manifest) Vars() map[string]*ContextVar { return m.vars }

// checkContext checks the manifest's context — each variable named as an
// identifier, once, none a built-in's, its fields identifiers, each once
// — and sets m.vars.
func (m *Manifest) checkContext() error {
	vars := map[string]*ContextVar{}
	for _, v := range Builtins {
		v.prepare()
		vars[v.Name] = v
	}
	for i, v := range m.Context {
		at := fmt.Sprintf("context[%d]", i)
		switch {
		case v == nil:
			return fmt.Errorf("%s: null", at)
		case !isIdent(v.Name):
			return fmt.Errorf("%s: %q isn't a template variable's name: a letter or _, then letters, digits and _", at, v.Name)
		case IsBuiltin(v.Name):
			return fmt.Errorf("%s: %s is a built-in variable (%s): the host's can't take its name", at, v.Name, builtinNames())
		case vars[v.Name] != nil:
			return fmt.Errorf("%s: a second variable named %s", at, v.Name)
		}
		seen := map[string]bool{}
		for _, f := range v.Fields {
			if !isIdent(f) {
				return fmt.Errorf("%s (%s).fields: %q isn't a field's name", at, v.Name, f)
			}
			if seen[f] {
				return fmt.Errorf("%s (%s).fields: %s twice", at, v.Name, f)
			}
			seen[f] = true
		}
		for path, names := range v.Members {
			for _, part := range strings.Split(path, ".") {
				if !isIdent(part) {
					return fmt.Errorf("%s (%s).members: %q isn't a path of fields", at, v.Name, path)
				}
			}
			for _, n := range names {
				if !isIdent(n) {
					return fmt.Errorf("%s (%s).members[%s]: %q isn't a member's name", at, v.Name, path, n)
				}
			}
		}
		v.scalar = false
		v.prepare()
		vars[v.Name] = v
	}
	m.vars = vars
	return nil
}

func (v *ContextVar) prepare() {
	if v.Fields == nil {
		v.fields = nil
		return
	}
	v.fields = make(map[string]bool, len(v.Fields))
	for _, f := range v.Fields {
		v.fields[f] = true
	}
}

func builtinNames() string {
	names := make([]string, len(Builtins))
	for i, v := range Builtins {
		names[i] = v.Name
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// checkRead checks a read of the variable, p its path: the member it
// names, if any, one the variable gives.
func (v *ContextVar) checkRead(p Path, at string) error {
	if v.Name == CtxName && len(p) < 2 {
		return fmt.Errorf("%s: path ctx: ctx is read by its members, ctx.user and ctx.can(\"perm\"), not whole", at)
	}
	if len(p) < 2 {
		return nil
	}
	switch {
	case v.scalar:
		return fmt.Errorf("%s: path %s: the template variable %s has no members", at, strings.Join(p, "."), v.Name)
	case v.fields != nil && !v.fields[p[1]]:
		return fmt.Errorf("%s: path %s: the template variable %s has no field %q (its fields: %s)%s", at, strings.Join(p, "."), v.Name, p[1], strings.Join(v.Fields, ", "), didYouMean(p[1], v.Fields))
	}
	for i := 2; i < len(p) && v.Members != nil; i++ {
		names, typed := v.Members[strings.Join(p[1:i], ".")]
		if typed && !slices.Contains(names, p[i]) {
			return fmt.Errorf("%s: path %s: %s.%s has no member %q (its members: %s)%s", at, strings.Join(p, "."), v.Name, strings.Join(p[1:i], "."), p[i], strings.Join(names, ", "), didYouMean(p[i], names))
		}
	}
	return nil
}

// contextRead is the variable a path of the scope reads, nil when it reads
// a loop's item or the state: its root no loop binds, no field (param)
// names — a layout's state is the page's, which a variable comes before —
// and a variable does.
func (sc *scope) contextRead(p Path) *ContextVar {
	if sc == nil || sc.cvars == nil || slices.Contains(sc.loops, p[0]) {
		return nil
	}
	if _, isField := sc.fields[p[0]]; isField && sc.slots == nil {
		return nil
	}
	v := sc.cvars[p[0]]
	if v != nil && sc.uses != nil {
		sc.uses.vars[v.Name] = true
	}
	return v
}

// readsShared reports whether p reads ctx.shared: the path ctx.shared…,
// where ctx is no loop's item.
func (sc *scope) readsShared(p Path) bool {
	return sc != nil && sc.cvars != nil && len(p) > 1 && p[0] == CtxName && p[1] == SharedName && !slices.Contains(sc.loops, p[0])
}

// checkShared checks a read of ctx.shared: the manifest declares the
// variable, and a member it names is one of its fields.
func (sc *scope) checkShared(p Path, at string) error {
	v := sc.cvars[SharedName]
	if v == nil {
		return fmt.Errorf("%s: path %s: the manifest declares no shared data: a host giving ctx.shared declares the template variable %q in its context", at, strings.Join(p, "."), SharedName)
	}
	if sc.uses != nil {
		sc.uses.vars[SharedName] = true
	}
	return v.checkRead(p[1:], at)
}

// Value is a context call's result as the variable's value: an object
// whose members are fields the variable declares (fields none sent are
// null). An error names what doesn't fit.
func (v *ContextVar) Value(res ContextResult) (map[string]any, error) {
	if res.Values == nil {
		return nil, fmt.Errorf("host: the context call for %s returned no values (an object)", v.Name)
	}
	out := make(map[string]any, len(res.Values)+len(v.Fields))
	for k, x := range res.Values {
		if v.fields != nil && !v.fields[k] {
			return nil, fmt.Errorf("host: the context call for %s returned %q, a field the manifest doesn't declare (%s)", v.Name, k, strings.Join(v.Fields, ", "))
		}
		c, err := Canon(x)
		if err != nil {
			return nil, fmt.Errorf("host: the context call for %s: %s: %w", v.Name, k, err)
		}
		out[k] = c
	}
	for _, f := range v.Fields {
		if _, ok := out[f]; !ok {
			out[f] = nil
		}
	}
	return out, nil
}

// ContextBridge is a bridge whose host answers the context call: the
// values of one of the manifest's variables for a render (ready's
// "context" cap). Package web's engine calls it from the variable's
// processor; the host computes and returns, holding nothing.
type ContextBridge interface {
	HostBridge
	Context(ctx context.Context, req ContextRequest) (ContextResult, error)
}

// ContextRequest is context's params: the variable, and the page the
// render is of — its URL and its route's path parameters. Visitor is
// who the render is for (the "session" capability); absent without it.
type ContextRequest struct {
	Name    string            `json:"name"`
	Visitor *Visitor          `json:"visitor,omitempty"`
	URL     string            `json:"url"`
	Params  map[string]string `json:"params"`
}

// ContextResult is context's result: the variable's value, an object
// whose members are its fields.
type ContextResult struct {
	Values map[string]any `json:"values"`
}

// varValuer is what keeps a render's template variables (ui.VarSourceOf)
// when it reads them for a renderer outside Go code: package web's.
type varValuer interface {
	VarValue(ctx context.Context, name string) (any, error)
}

// varRefresher is a variable source whose processors run again on their
// next read once refreshed: package web's (web.RefreshVars).
type varRefresher interface {
	RefreshVars(ctx context.Context, names ...string)
}

// contextVar is the value of the variable v for the render, as JSON: read
// once per render (the renderer keeps it), through the render's variable
// source; nil when it keeps none or the read failed. A personal one keeps
// the render from being shared.
func (r *renderer) contextVar(v *ContextVar) any {
	if got, ok := r.got[v.Name]; ok {
		return got
	}
	if v.Personal {
		ui.ReadPersonal(r.ctx)
	}
	var out any
	if src, ok := ui.VarSourceOf(r.ctx).(varValuer); ok && r.ctx != nil {
		if x, err := src.VarValue(r.ctx, v.Name); err == nil {
			out, _ = Canon(x)
		} else if development() && r.fail != nil && *r.fail == nil {
			// a failed context call is loud in development: the render
			// fails with the host's (located) message instead of showing
			// the variable empty (vuka-lang/web#218). In production the
			// variable stays empty, as before.
			*r.fail = &RenderError{"the template variable " + v.Name, err}
		}
	}
	if r.got == nil {
		r.got = map[string]any{}
	}
	r.got[v.Name] = out
	return out
}

// refreshVars has the processors of the variables a result names run
// again on their next read: the render after the call. A name the
// manifest doesn't declare, or a result refreshing where nothing keeps
// variables, fails the call.
func refreshVars(ctx context.Context, vars map[string]*ContextVar, names []string) error {
	if len(names) == 0 {
		return nil
	}
	for _, n := range names {
		if vars[n] == nil {
			return fmt.Errorf("host: a result refreshes %q, which is no template variable of the manifest%s", n, didYouMean(n, keys(vars)))
		}
	}
	src, ok := ui.VarSourceOf(ctx).(varRefresher)
	if !ok {
		return fmt.Errorf("host: a result refreshes %s, and nothing here keeps template variables", strings.Join(names, ", "))
	}
	src.RefreshVars(ctx, names...)
	return nil
}

// RouteOf is the route matching path, with its path parameters: what an
// engine's built-in variables (page, request) say of the page a render is
// of. False when no route matches.
func (a *App) RouteOf(path string) (Route, map[string]string, bool) {
	r, params, ok := a.matchRoute(path)
	if !ok {
		return Route{}, nil, false
	}
	return r.Route, params, true
}
