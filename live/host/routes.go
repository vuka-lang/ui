package host

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Named routes (vuka-lang/vuka docs/design/host-engine.md, "Named routes"):
// every route and endpoint of a manifest has a name, as a Go app's folder
// routes do — its path's segments with dots, parameters left out
// (/orders/{order}/edit is orders.edit), or with them when two paths have
// the same name without (/orders and /orders/{order}: orders and
// orders.order), / being index — unless it declares its own ("name"). A
// tree links to a route by name with a url expression, Go's route("name",
// args…, query{…}) in markup:
//
//	{"url": "orders.edit", "args": [<expr>…], "query": {"tab": <expr>}, "path": true}
//
// args are the path's parameters in its order, query the page's URL
// parameters (each left out at its zero value), and path, when set, leaves
// the app's mount prefix out (Go's routePath). The manifest's check makes
// each name name a route, each link give the path's parameters and only
// query keys its page binds; a value that can't be written into the URL
// (a list as a path segment) renders "#" and is logged, as a Go link's.

// Link is a url expression: a link to the route Name.
type Link struct {
	Name  string
	Args  []Expr
	Query []LinkQuery // by key, sorted
	Path  bool        // without the mount prefix (routePath)

	pattern string // the route's path, once the manifest's check found it
}

// LinkQuery is a query parameter a link gives.
type LinkQuery struct {
	Key string
	X   Expr
}

// MountPrefix is the path the app is mounted under, for ctx's request: the
// prefix links carry. A serving engine sets it (web's mount prefix: what a
// trusted proxy's X-Forwarded-Prefix says, else what http.StripPrefix
// took off); nil, or "" for a request at the root, is none.
var MountPrefix func(ctx context.Context) string

func (l *Link) marshal() ([]byte, error) {
	v := struct {
		URL   string          `json:"url"`
		Args  []Expr          `json:"args,omitempty"`
		Query map[string]Expr `json:"query,omitempty"`
		Path  bool            `json:"path,omitempty"`
	}{URL: l.Name, Args: l.Args, Path: l.Path}
	if len(l.Query) > 0 {
		v.Query = map[string]Expr{}
		for _, q := range l.Query {
			v.Query[q.Key] = q.X
		}
	}
	return json.Marshal(v)
}

// decodeLink decodes a url expression, m its members.
func decodeLink(m map[string]json.RawMessage, at string) (*Link, error) {
	for k := range m {
		if k != "url" && k != "args" && k != "query" && k != "path" {
			return nil, fmt.Errorf("%s: a link is {\"url\", \"args\", \"query\", \"path\"}, not %q", at, k)
		}
	}
	l := &Link{}
	if err := json.Unmarshal(m["url"], &l.Name); err != nil || strings.TrimSpace(l.Name) == "" {
		return nil, fmt.Errorf("%s.url: a route's name, not %s", at, short(m["url"]))
	}
	if raw, ok := m["args"]; ok && !isNull(raw) {
		var args []json.RawMessage
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, fmt.Errorf("%s.args: want a list of expressions", at)
		}
		for i, a := range args {
			x, err := decodeExpr(a, fmt.Sprintf("%s.args[%d]", at, i))
			if err != nil {
				return nil, err
			}
			l.Args = append(l.Args, *x)
		}
	}
	if raw, ok := m["query"]; ok && !isNull(raw) {
		var q map[string]json.RawMessage
		if err := json.Unmarshal(raw, &q); err != nil {
			return nil, fmt.Errorf("%s.query: want an object of expressions by key", at)
		}
		for _, k := range sortedKeys(q) {
			if k == "" {
				return nil, fmt.Errorf("%s.query: an empty key", at)
			}
			x, err := decodeExpr(q[k], fmt.Sprintf("%s.query.%s", at, k))
			if err != nil {
				return nil, err
			}
			l.Query = append(l.Query, LinkQuery{Key: k, X: *x})
		}
	}
	if raw, ok := m["path"]; ok {
		if err := json.Unmarshal(raw, &l.Path); err != nil {
			return nil, fmt.Errorf("%s.path: want a bool", at)
		}
	}
	return l, nil
}

// linkUse is a link a checked tree holds, where it stands.
type linkUse struct {
	l  *Link
	at string
}

// checkLink checks a link's expressions, all the server's, and records it
// for the manifest's check of its name.
func checkLink(l *Link, at string, sc *scope) error {
	for i := range l.Args {
		if err := checkServerExpr(&l.Args[i], fmt.Sprintf("%s.args[%d]", at, i), sc); err != nil {
			return err
		}
	}
	for _, q := range l.Query {
		if err := checkServerExpr(&q.X, fmt.Sprintf("%s.query.%s", at, q.Key), sc); err != nil {
			return err
		}
	}
	if sc != nil && sc.uses != nil {
		sc.uses.links = append(sc.uses.links, linkUse{l, at})
	}
	return nil
}

// Route names.

// routeName is a path's name: its segments with dots, its parameters'
// names among them when params is set; / is index.
func routeName(path string, params bool) string {
	if path == "/" {
		return "index"
	}
	var parts []string
	for _, seg := range strings.Split(strings.Trim(path, "/"), "/") {
		if strings.HasPrefix(seg, "{") {
			if !params {
				continue
			}
			seg = strings.TrimSuffix(strings.Trim(seg, "{}"), "...")
		}
		if seg != "" {
			parts = append(parts, seg)
		}
	}
	return strings.Join(parts, ".")
}

// DefaultRouteNames names paths as a Go app's folder routes name theirs:
// each its name without parameters, or, when another path has the same
// one (or it is empty), its name with them.
func DefaultRouteNames(paths []string) map[string]string {
	bases := map[string]int{}
	for _, p := range paths {
		bases[routeName(p, false)]++
	}
	out := make(map[string]string, len(paths))
	for _, p := range paths {
		n := routeName(p, false)
		if bases[n] > 1 || n == "" {
			n = routeName(p, true)
		}
		out[p] = n
	}
	return out
}

// ExternalRoute is a route the host app answers itself, outside the
// manifest: a link names it as it names a route's, with the path's
// parameters as arguments. The engine serves nothing at its path.
type ExternalRoute struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// nameRoutes gives each route and endpoint its name — the one it declares,
// else its path's (DefaultRouteNames) — and checks that no name is two
// paths'. A page's route and the endpoints at its path share its name.
func (m *Manifest) nameRoutes() error {
	var paths []string
	for _, r := range m.Routes {
		paths = append(paths, r.Path)
	}
	for _, ep := range m.Endpoints {
		if ep != nil {
			paths = append(paths, ep.Path)
		}
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	defaults := DefaultRouteNames(paths)
	m.names = map[string]string{}
	where := map[string]string{}
	name := func(at, declared, path string) (string, error) {
		n := declared
		if n == "" {
			n = defaults[path]
		} else if strings.TrimSpace(n) != n || strings.ContainsAny(n, " \t\n\r/?#{}") {
			return "", fmt.Errorf("%s: name %q: a route's name is a word or words with dots, orders.edit", at, n)
		}
		if p, ok := m.names[n]; ok && p != path {
			why := "two routes declare it"
			if declared == "" {
				why = "it is " + path + "'s by its path; name one of them with \"name\""
			}
			return "", fmt.Errorf("%s: the route name %q is %s's (%s) too: %s", at, n, p, where[n], why)
		}
		m.names[n], where[n] = path, at
		return n, nil
	}
	for i := range m.Routes {
		r := &m.Routes[i]
		n, err := name(fmt.Sprintf("routes[%d] (%s)", i, r.Path), r.Name, r.Path)
		if err != nil {
			return err
		}
		r.Name = n
	}
	for i, ep := range m.Endpoints {
		if ep == nil {
			continue
		}
		declared := ep.Name
		if declared == "" {
			// the page at its path, when there is one, names it
			if j := slices.IndexFunc(m.Routes, func(r Route) bool { return r.Path == ep.Path }); j >= 0 {
				declared = m.Routes[j].Name
			}
		}
		n, err := name(fmt.Sprintf("endpoints[%d] (%s %s)", i, ep.Method, ep.Path), declared, ep.Path)
		if err != nil {
			return err
		}
		ep.Name = n
	}
	for i, x := range m.External {
		at := fmt.Sprintf("external[%d] (%s)", i, x.Name)
		if x.Name == "" || strings.TrimSpace(x.Name) != x.Name || strings.ContainsAny(x.Name, " \t\n\r/?#{}") {
			return fmt.Errorf("%s: name %q: a route's name is a word or words with dots, orders.edit", at, x.Name)
		}
		if _, err := parsePattern(x.Path); err != nil {
			return fmt.Errorf("%s: %v", at, err)
		}
		if p, ok := m.names[x.Name]; ok {
			return fmt.Errorf("%s: the route name %q is %s's (%s) too: an external route can't take a name the manifest's routes have", at, x.Name, p, where[x.Name])
		}
		m.names[x.Name], where[x.Name] = x.Path, at
	}
	return nil
}

// RouteNames is the checked manifest's route names and the path each
// names (/orders/{order}): what links resolve against.
func (m *Manifest) RouteNames() map[string]string {
	out := make(map[string]string, len(m.names))
	for n, p := range m.names {
		out[n] = p
	}
	return out
}

// checkLinks checks the links of the manifest's trees against its route
// names: a name no route has, path parameters the path doesn't take, a
// query key the route's page binds no field from.
func (m *Manifest) checkLinks() error {
	var trees []*treeUses
	for _, c := range m.Components {
		trees = append(trees, c.uses)
	}
	for _, l := range m.Layouts {
		if l != nil {
			trees = append(trees, l.uses)
		}
	}
	for _, t := range m.Templates {
		if t != nil {
			trees = append(trees, t.uses)
		}
	}
	trees = append(trees, m.errorUses...)
	for _, u := range trees {
		if u == nil {
			continue
		}
		for _, lu := range u.links {
			if err := m.checkLinkUse(lu); err != nil {
				return fmt.Errorf("host: manifest: %v", err)
			}
		}
	}
	return nil
}

func (m *Manifest) checkLinkUse(lu linkUse) error {
	l := lu.l
	path, ok := m.names[l.Name]
	if !ok {
		return fmt.Errorf("%s: a link to route %q: no route is named so%s", lu.at, l.Name, didYouMean(l.Name, keys(m.names)))
	}
	pat, _ := parsePattern(path)
	var params []string
	for _, s := range pat {
		if s.param != "" {
			params = append(params, s.param)
		}
	}
	if len(l.Args) != len(params) {
		takes := "no path parameters"
		if len(params) > 0 {
			takes = strconv.Itoa(len(params)) + " (" + strings.Join(params, ", ") + ")"
		}
		return fmt.Errorf("%s: a link to %s (%s) gives %d path parameters, and the path takes %s", lu.at, l.Name, path, len(l.Args), takes)
	}
	if len(l.Query) > 0 {
		if j := slices.IndexFunc(m.Routes, func(r Route) bool { return r.Path == path }); j >= 0 {
			var kept []string
			if c := m.component(m.Routes[j].Component); c != nil {
				for _, f := range c.urls {
					if !slices.Contains(params, f.param) {
						kept = append(kept, f.param)
					}
				}
			}
			sort.Strings(kept)
			for _, q := range l.Query {
				if !slices.Contains(kept, q.Key) {
					keeps := "binds no query parameter"
					if len(kept) > 0 {
						keeps = "binds " + strings.Join(kept, ", ")
					}
					return fmt.Errorf("%s: a link to %s (%s) gives the query key %q, and its page binds no field from it (it %s)%s", lu.at, l.Name, path, q.Key, keeps, didYouMean(q.Key, kept))
				}
			}
		}
	}
	l.pattern = path
	return nil
}

// base is the mount prefix of ctx's request (MountPrefix): a call's Base.
// A shared component's calls carry none: they serve no one request.
func base(ctx context.Context) string {
	if MountPrefix == nil || ctx == nil {
		return ""
	}
	if _, ok := ui.SharedFragment(ctx); ok {
		return ""
	}
	return MountPrefix(ctx)
}

func (m *Manifest) component(name string) *Component {
	for _, c := range m.Components {
		if c != nil && c.Name == name {
			return c
		}
	}
	return nil
}

// Rendering.

// link is l's URL: the route's path, its parameters written in, the query
// after it, the mount prefix of the render's request in front unless l is
// a routePath. A value the URL can't hold makes it "#", logged, as a Go
// link that fails at render is.
func (r *renderer) link(l *Link) string {
	args := make([]any, len(l.Args))
	for i := range l.Args {
		v, err := r.value(&l.Args[i])
		if err != nil {
			return r.badLink(l, err)
		}
		args[i] = v
	}
	q := map[string]any{}
	for _, lq := range l.Query {
		v, err := r.value(&lq.X)
		if err != nil {
			return r.badLink(l, err)
		}
		q[lq.Key] = v
	}
	u, err := LinkURL(l.pattern, args, q)
	if err != nil {
		return r.badLink(l, err)
	}
	if !l.Path {
		u = base(r.ctx) + u
	}
	return u
}

func (r *renderer) badLink(l *Link, err error) string {
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	slog.ErrorContext(ctx, "host: a route link", "route", l.Name, "err", err)
	return "#"
}

// LinkURL is the URL of the route whose path is pattern (/orders/{order}),
// its parameters args in the path's order and query its query, values as
// the IR's JSON has them: a path parameter a string (escaped) or a whole
// number; a query value a string, a number, a bool or a list of them,
// left out at its zero value ("", 0, false, null, an empty list), the keys
// sorted — the URL web.Route writes for the same values.
func LinkURL(pattern string, args []any, query map[string]any) (string, error) {
	if pattern == "" {
		return "", fmt.Errorf("no route: the manifest's check didn't resolve the link")
	}
	var b strings.Builder
	i := 0
	for j, s := range strings.Split(pattern, "/") {
		if j > 0 {
			b.WriteByte('/')
		}
		if !strings.HasPrefix(s, "{") {
			b.WriteString(s)
			continue
		}
		if i >= len(args) {
			return "", fmt.Errorf("the path %s takes more path parameters than %d", pattern, len(args))
		}
		seg, err := linkSegment(args[i])
		if err != nil {
			return "", fmt.Errorf("parameter %s: %v", strings.Trim(s, "{}"), err)
		}
		b.WriteString(seg)
		i++
	}
	if i != len(args) {
		return "", fmt.Errorf("the path %s takes %d path parameters, given %d", pattern, i, len(args))
	}
	out := b.String()
	if out == "" {
		out = "/"
	}
	v := url.Values{}
	for k, x := range query {
		t, err := linkQueryText(x)
		if err != nil {
			return "", fmt.Errorf("query %s: %v", k, err)
		}
		if len(t) > 0 {
			v[k] = t
		}
	}
	if s := v.Encode(); s != "" {
		out += "?" + s
	}
	return out, nil
}

func linkSegment(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return url.PathEscape(x), nil
	case float64:
		if s, ok := wholeText(x); ok {
			return s, nil
		}
		return "", fmt.Errorf("%v isn't a whole number: a path segment is a string or a whole number", x)
	}
	return "", fmt.Errorf("%s can't be a path segment: a string or a whole number", jsonType(v))
}

// linkQueryText is a query value's texts: none at its zero value.
func linkQueryText(v any) ([]string, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		if x == "" {
			return nil, nil
		}
		return []string{x}, nil
	case bool:
		if !x {
			return nil, nil
		}
		return []string{"true"}, nil
	case float64:
		if x == 0 {
			return nil, nil
		}
		return []string{numberText(x)}, nil
	case []any:
		var out []string
		for _, e := range x {
			switch e := e.(type) {
			case string:
				out = append(out, e)
			case bool:
				out = append(out, strconv.FormatBool(e))
			case float64:
				out = append(out, numberText(e))
			default:
				return nil, fmt.Errorf("a list holding %s: a query value is a string, a number, a bool or a list of them", jsonType(e))
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("%s: a query value is a string, a number, a bool or a list of them", jsonType(v))
}

// numberText is a number as a Go app writes the field holding it: a whole
// number as an int's text, another as a float64's.
func numberText(f float64) string {
	if s, ok := wholeText(f); ok {
		return s
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func wholeText(f float64) (string, bool) {
	if f != math.Trunc(f) || math.Abs(f) >= 1<<63 {
		return "", false
	}
	return strconv.FormatInt(int64(f), 10), true
}
