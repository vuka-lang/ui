package host

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Layouts (vuka-lang/vuka docs/design/host-engine.md, "Clarifications"):
// a host app's shared markup around its pages, what a Go app's folder
// layouts are. A layout is a template compiled to the IR like a page's,
// with one slot node ({"t":"slot"}) where the page renders — or the next
// layout of the route's chain. A route names its chain, outermost first:
//
//	"layouts": [{"name": "site", "ir": <tree>}, {"name": "admin", "ir": <tree>}],
//	"routes":  [{"path": "/admin", "component": "Admin", "layouts": ["site", "admin"]}]
//
// Layouts are stateless in v1: no state, events or host calls of their
// own. A layout reads the state of the page it wraps by its paths, as the
// page's own markup does, so every field it reads must be one each
// component it wraps declares; it renders again with each render of the
// page — an event, a message, an update — and the page's instance renders
// the whole chain as nested trees, the layouts' statics fingerprinted as a
// page's are. Its slot renders once: between tags, outside any if or for.
// A layout with state of its own, a load or events comes later.

// Layout is a layout: its name, which routes name it by, and its IR, a
// tree with one slot.
type Layout struct {
	Name string `json:"name"`
	IR   *Tree  `json:"ir"`

	reads []string               // the state fields it reads, sorted (checkLayouts)
	vars  map[string]*ContextVar // the manifest's (Manifest.Vars)
	uses  *treeUses              // the variables its tree reads, the templates it calls (cache.go)
}

// Reads is the fields of the page's state the layout reads, sorted; set
// once the manifest is checked.
func (l *Layout) Reads() []string { return slices.Clone(l.reads) }

func decodeLayouts(raws []json.RawMessage) ([]*Layout, error) {
	var out []*Layout
	for i, rl := range raws {
		at := fmt.Sprintf("layouts[%d]", i)
		var l struct {
			Name string          `json:"name"`
			IR   json.RawMessage `json:"ir"`
		}
		if err := strict(rl, &l); err != nil {
			return nil, fmt.Errorf("host: manifest: %s: %v", at, err)
		}
		if l.Name != "" {
			at += " (" + l.Name + ")"
		}
		if len(l.IR) == 0 || isNull(l.IR) {
			return nil, fmt.Errorf("host: manifest: %s: missing \"ir\"", at)
		}
		t, err := decodeTree(l.IR, at+".ir")
		if err != nil {
			return nil, fmt.Errorf("host: manifest: %v", err)
		}
		out = append(out, &Layout{Name: l.Name, IR: t})
	}
	return out, nil
}

// checkLayouts checks the layouts and the routes' chains and guards: a
// layout's name given once, its IR with exactly one slot and no events;
// a route's chain naming declared layouts, each once, whose reads its
// component declares; its guards named, each once.
func (m *Manifest) checkLayouts(tpls map[string]*Template) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("host: manifest: "+format, args...)
	}
	byName := map[string]*Layout{}
	for i, l := range m.Layouts {
		at := fmt.Sprintf("layouts[%d]", i)
		if l == nil {
			return fail("%s: null", at)
		}
		if !isLayoutName(l.Name) {
			return fail("%s: %q isn't a layout's name: letters, digits, _, - and /, from a letter or _", at, l.Name)
		}
		at += " (" + l.Name + ")"
		if byName[l.Name] != nil {
			return fail("%s: a second layout named %s", at, l.Name)
		}
		byName[l.Name] = l
		l.vars = m.vars
		if err := l.check(at, tpls); err != nil {
			return fail("%v", err)
		}
	}
	comps := map[string]*Component{}
	for _, c := range m.Components {
		comps[c.Name] = c
	}
	for i, r := range m.Routes {
		at := fmt.Sprintf("routes[%d] (%s)", i, r.Path)
		seen := map[string]bool{}
		for _, name := range r.Layouts {
			l := byName[name]
			if l == nil {
				return fail("%s: layout %q isn't one the manifest declares (layouts)%s", at, name, didYouMean(name, keys(byName)))
			}
			if seen[name] {
				return fail("%s: layout %s twice in the chain", at, name)
			}
			seen[name] = true
			c := comps[r.Component]
			for _, f := range l.reads {
				sf, ok := c.State[f]
				if !ok {
					return fail("%s: layout %s reads %s, which component %s's state doesn't declare", at, name, f, c.Name)
				}
				if sf.Kind == KindSignal {
					return fail("%s: layout %s reads %s, a signal of component %s: the browser keeps it, and a layout reads server state", at, name, f, c.Name)
				}
			}
		}
		guards := map[string]bool{}
		for _, g := range r.Guards {
			if !isLayoutName(g) {
				return fail("%s.guards: %q isn't a guard's name: letters, digits, _, - and /, from a letter or _", at, g)
			}
			if guards[g] {
				return fail("%s.guards: %s twice", at, g)
			}
			guards[g] = true
		}
	}
	return nil
}

func (l *Layout) check(at string, tpls map[string]*Template) error {
	if l.IR == nil {
		return fmt.Errorf("%s: missing \"ir\"", at)
	}
	slots := 0
	sc := &scope{events: map[string]bool{}, slots: &slots, reads: map[string]bool{}, cvars: l.vars, tpls: tpls, uses: l.collectUses()}
	if err := l.IR.compile(at+".ir", sc); err != nil {
		return err
	}
	if slots != 1 {
		return fmt.Errorf("%s.ir: a layout has one slot ({\"t\":\"slot\"}), where the page renders; this one has %d", at, slots)
	}
	l.reads = keys(sc.reads)
	return nil
}

// checkSlot checks a slot where it stands: in a layout's tree, between
// tags, outside any if or for, and the first of the tree.
func checkSlot(at string, hc htmlCtx, tk *tokenizer, sc *scope) error {
	if hc.kind != stText {
		return fmt.Errorf("%s: a slot renders between tags, not %s", at, tk.where())
	}
	if sc == nil {
		return nil
	}
	if sc.slots == nil {
		return fmt.Errorf("%s: a slot renders only in a layout's tree (layouts), not a component's", at)
	}
	if sc.inArm {
		return fmt.Errorf("%s: a layout's slot renders outside any if or for: the page renders once, whatever the state", at)
	}
	*sc.slots++
	if *sc.slots > 1 {
		return fmt.Errorf("%s: a second slot: a layout renders the page once", at)
	}
	return nil
}

// isLayoutName reports whether s may name a layout or a guard: letters,
// digits, _, - and / (a folder's), from a letter or _.
func isLayoutName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '_', 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		case i > 0 && ('0' <= c && c <= '9' || c == '-' || c == '/'):
		default:
			return false
		}
	}
	return true
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// didYouMean is ", did you mean x?" for the name of have closest to
// name, when one is close; "" otherwise.
func didYouMean(name string, have []string) string {
	best, bestD := "", len(name)/2+1
	for _, h := range have {
		if d := editDistance(strings.ToLower(name), strings.ToLower(h)); d < bestD {
			best, bestD = h, d
		}
	}
	if best == "" {
		return ""
	}
	return ", did you mean " + best + "?"
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// InLayouts is h rendering in ls, the layouts of its route's chain,
// outermost first: what a page's tag renders when its route names a
// chain (App does it for its routes; NewApp's callers building tags
// themselves use App.Tag). h is returned.
func (h *HostComponent) InLayouts(ls ...*Layout) *HostComponent {
	h.layouts = slices.Clone(ls)
	return h
}

// wrapLayouts renders page in ls, innermost first: each layout's tree,
// its slot the tree inside it; got is the render's variables read so far.
func wrapLayouts(ctx context.Context, ls []*Layout, page *ui.Tree, state map[string]any, id string, got map[string]any, fail *error, bridge HostBridge) (*ui.Tree, error) {
	t := page
	for i := len(ls) - 1; i >= 0; i-- {
		r := &renderer{id: id, state: state, page: t, ctx: ctx, cvars: ls[i].vars, got: got, fail: fail, bridge: bridge}
		out, err := r.tree(ls[i].IR)
		if err != nil {
			return nil, fmt.Errorf("layout %s: %w", ls[i].Name, err)
		}
		t = out
	}
	return t, nil
}

// LayoutsOf is the layouts of the chain of the route whose path is
// routePath, outermost first; nil for a route without one, or no route.
func (a *App) LayoutsOf(routePath string) []*Layout {
	r := a.route(routePath)
	if r == nil {
		return nil
	}
	return r.layouts
}

// Tag is a new tag of the component of the route whose path is
// routePath, in its layouts: what a serving engine's page renders for
// the route (a ui.ComponentNode's Props). Nil for no such route.
func (a *App) Tag(routePath string) *HostComponent {
	r := a.route(routePath)
	if r == nil {
		return nil
	}
	return a.tag(a.comps[r.Component], r.layouts)
}

// layoutsOf is r's chain, its layouts by name.
func (m *Manifest) layoutsOf(r Route) ([]*Layout, error) {
	var out []*Layout
	for _, name := range r.Layouts {
		i := slices.IndexFunc(m.Layouts, func(l *Layout) bool { return l != nil && l.Name == name })
		if i < 0 {
			return nil, fmt.Errorf("host: NewApp: route %s names layout %q, which the manifest doesn't declare", r.Path, name)
		}
		if m.Layouts[i].IR == nil || m.Layouts[i].IR.key == 0 {
			return nil, fmt.Errorf("host: NewApp: the manifest isn't checked: decode it with DecodeManifest, or call its Check")
		}
		out = append(out, m.Layouts[i])
	}
	return out, nil
}

// route is the app's route whose path is p; nil when it has none.
func (a *App) route(p string) *appRoute {
	for i := range a.routes {
		if a.routes[i].Path == p {
			return &a.routes[i]
		}
	}
	return nil
}
