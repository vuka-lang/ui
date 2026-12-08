package host

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Page titles, breadcrumbs and the document's head (vuka-lang/vuka
// docs/design/host-engine.md, "Titles and the document head"): what a Go
// page's Title() and Crumbs() give, and what a Go app's root layout puts
// in <html> and <head>.
//
// A component's "title" is a text: {"lit":…}, {"p":[…]}, or {"cat":[…]},
// a concatenation of values-or-literals — what a host spells as a
// template, "Room {room}". Its "crumbs" are [{"label":<text>,
// "href":<text>}], href absent for the page itself. Both read the
// component's URL fields alone: a Go live page's Title and Crumbs run once
// its fields are bound and before its mount hook, and so do these, from
// the URL, never from what mount or an event set. The engine writes the
// title as the document's <title> on the page's load and with each
// navigation's reply, as it does a Go page's, and a layout reads both,
// ui.PageTitle(ctx) and ui.PageCrumbs(ctx) in its markup, compiled to the
// paths ["$page","title"] and ["$page","crumbs"] (each crumb {"Label",
// "Href"}, as ui.Crumb has them).

// A host whose language has the methods itself says so, "title_call" and
// "crumbs_call": its Title and Crumbs methods are called, as host calls on
// the instance's state, after its mount and after every call that changed
// its state, so a title follows what the page does. They take the place of
// the texts (a component declares one or the other).
//
// PageRoot is the first segment of a path reading the page's title and
// crumbs: ["$page","title"], ["$page","crumbs"].
const PageRoot = "$page"

// Text is a title's or a crumb's text: the concatenation of its parts,
// each a value-or-literal. A path reads a URL field of the component.
type Text struct {
	Parts []Operand
}

func (t Text) MarshalJSON() ([]byte, error) {
	if len(t.Parts) == 1 {
		return json.Marshal(t.Parts[0])
	}
	return json.Marshal(struct {
		Cat []Operand `json:"cat"`
	}{t.Parts})
}

func (t *Text) UnmarshalJSON(data []byte) error {
	d, err := decodeText(data, "text")
	if err != nil {
		return err
	}
	*t = *d
	return nil
}

// CrumbDef is a breadcrumb of a component: its label and the link to it,
// none for the page itself.
type CrumbDef struct {
	Label Text  `json:"label"`
	Href  *Text `json:"href,omitempty"`
}

func decodeText(raw json.RawMessage, at string) (*Text, error) {
	m, err := fields(raw, at, "p", "lit", "cat")
	if err != nil {
		return nil, fmt.Errorf("%s (a text is {\"lit\":…}, {\"p\":[…]} or {\"cat\":[…]})", err)
	}
	if c, ok := m["cat"]; ok {
		if len(m) != 1 {
			return nil, fmt.Errorf("%s: a text has cat, p or lit, one of them", at)
		}
		parts, err := decodeOperands(c, at+".cat")
		if err != nil {
			return nil, err
		}
		if len(parts) == 0 {
			return nil, fmt.Errorf("%s.cat: no parts", at)
		}
		return &Text{Parts: parts}, nil
	}
	o, err := decodeOperand(raw, at)
	if err != nil {
		return nil, err
	}
	return &Text{Parts: []Operand{o}}, nil
}

func decodeCrumbs(raw json.RawMessage, at string) ([]CrumbDef, error) {
	var rs []json.RawMessage
	if err := json.Unmarshal(raw, &rs); err != nil {
		return nil, fmt.Errorf("%s: want a list of crumbs: %v", at, err)
	}
	out := make([]CrumbDef, len(rs))
	for i, r := range rs {
		cat := fmt.Sprintf("%s[%d]", at, i)
		m, err := fields(r, cat, "label", "href")
		if err != nil {
			return nil, err
		}
		l, ok := m["label"]
		if !ok || isNull(l) {
			return nil, fmt.Errorf("%s: a crumb has a label", cat)
		}
		t, err := decodeText(l, cat+".label")
		if err != nil {
			return nil, err
		}
		out[i].Label = *t
		if h, ok := m["href"]; ok && !isNull(h) {
			if out[i].Href, err = decodeText(h, cat+".href"); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// checkText checks a text's parts: literals of a scalar, paths starting
// with a field the URL binds.
func (c *Component) checkText(t *Text, at string) error {
	for i, o := range t.Parts {
		pat := fmt.Sprintf("%s[%d]", at, i)
		if o.IsLit {
			switch o.Lit.(type) {
			case string, float64, bool:
			default:
				return fmt.Errorf("%s: a literal of a text is a string, a number or a boolean, not %s", pat, jsonType(o.Lit))
			}
			continue
		}
		f, ok := c.State[o.P[0]]
		if !ok {
			return fmt.Errorf("%s: path %s: the component's state declares no field %q", pat, strings.Join(o.P, "."), o.P[0])
		}
		if f.URL == "" {
			return fmt.Errorf("%s: path %s: field %q isn't bound from the URL: a page's title and crumbs are read from its URL fields before it mounts, as a Go page's Title() and Crumbs() are", pat, strings.Join(o.P, "."), o.P[0])
		}
		if len(o.P) > 1 {
			return fmt.Errorf("%s: path %s: a URL field is a string, a number or a boolean, with no members", pat, strings.Join(o.P, "."))
		}
	}
	return nil
}

// checkPage checks the component's title and crumbs.
func (c *Component) checkPage(at string) error {
	if c.TitleCall && c.Title != nil {
		return fmt.Errorf("%s: a title is the host's Title method (title_call) or a text (title), not both", at)
	}
	if c.CrumbsCall && len(c.Crumbs) > 0 {
		return fmt.Errorf("%s: crumbs are the host's Crumbs method (crumbs_call) or a list (crumbs), not both", at)
	}
	if (c.TitleCall || c.CrumbsCall) && c.Embedded {
		return fmt.Errorf("%s: an embedded component has no title or crumbs: only a routed page does", at)
	}
	if c.Title != nil {
		if len(c.Title.Parts) == 0 {
			return fmt.Errorf("%s.title: no parts", at)
		}
		if err := c.checkText(c.Title, at+".title"); err != nil {
			return err
		}
	}
	for i, cr := range c.Crumbs {
		cat := fmt.Sprintf("%s.crumbs[%d]", at, i)
		if len(cr.Label.Parts) == 0 {
			return fmt.Errorf("%s: a crumb has a label", cat)
		}
		if err := c.checkText(&cr.Label, cat+".label"); err != nil {
			return err
		}
		if cr.Href != nil {
			if err := c.checkText(cr.Href, cat+".href"); err != nil {
				return err
			}
		}
	}
	return nil
}

// eval is the text against state.
func (t *Text) eval(state map[string]any) string {
	var b strings.Builder
	for _, o := range t.Parts {
		v := o.Lit
		if !o.IsLit {
			v = lookup(state, o.P)
		}
		s, _ := text(v)
		b.WriteString(s)
	}
	return b.String()
}

// URLState is the component's URL fields as the URL binds them — ctx
// carrying the page's path parameters (ui.PageParam), q its query —
// each converted to its kind; a parameter the URL hasn't, or that
// doesn't convert, is left out.
func (c *Component) URLState(ctx context.Context, q url.Values) map[string]any {
	st := map[string]any{}
	for _, f := range c.urls {
		txt := ui.PageParam(ctx, f.param)
		if txt == "" {
			vs, ok := q[f.param]
			if !ok || len(vs) == 0 {
				continue
			}
			txt = vs[0]
		}
		if v, err := parseKind(f.kind, txt); err == nil {
			st[f.field] = v
		}
	}
	return st
}

// PageTitle is the component's title for the URL fields urlState (what
// URLState gives): "" when it declares none.
func (c *Component) PageTitle(urlState map[string]any) string {
	if c.Title == nil {
		return ""
	}
	return c.Title.eval(urlState)
}

// PageCrumbs are the component's breadcrumbs for the URL fields urlState;
// nil when it declares none.
func (c *Component) PageCrumbs(urlState map[string]any) []ui.Crumb {
	if len(c.Crumbs) == 0 {
		return nil
	}
	out := make([]ui.Crumb, len(c.Crumbs))
	for i, cr := range c.Crumbs {
		out[i].Label = cr.Label.eval(urlState)
		if cr.Href != nil {
			out[i].Href = cr.Href.eval(urlState)
		}
	}
	return out
}

// PageInfo is the component's title and crumbs for the page whose URL
// ctx carries (ui.PageURL, ui.PageParam): what a serving engine writes
// as the document's <title> and puts in the context of the page's render
// (ui.WithPageTitle, ui.WithPageCrumbs).
func (c *Component) PageInfo(ctx context.Context) (string, []ui.Crumb) {
	var q url.Values
	if u := ui.PageURL(ctx); u != nil {
		q = u.Query()
	}
	st := c.URLState(ctx, q)
	return c.PageTitle(st), c.PageCrumbs(st)
}

// PageInfoWith is PageInfo for a component whose Title and Crumbs may be the
// host's methods (title_call, crumbs_call): they are called, as a Go page's
// are, before the page mounts, with the URL's fields bound and the rest of
// the state at its zero — what a first <title> and a navigation's reply
// carry. After the mount the instance's own (refreshPage) follow its state.
// A call that fails gives no title, as a Go page's panicking Title would
// not stop the page.
func (c *Component) PageInfoWith(ctx context.Context, b HostBridge) (string, []ui.Crumb) {
	if !c.callsPage() {
		return c.PageInfo(ctx)
	}
	cb, ok := b.(CallBridge)
	if !ok {
		return "", nil
	}
	var q url.Values
	if u := ui.PageURL(ctx); u != nil {
		q = u.Query()
	}
	st := c.URLState(ctx, q)
	var title string
	var crumbs []ui.Crumb
	if c.TitleCall {
		if v, err := pageCall(ctx, cb, c, st, "Title"); err == nil {
			title, _ = v.(string)
		}
	} else if c.Title != nil {
		title = c.PageTitle(st)
	}
	if c.CrumbsCall {
		if v, err := pageCall(ctx, cb, c, st, "Crumbs"); err == nil {
			crumbs = crumbsOf(v)
		}
	} else if len(c.Crumbs) > 0 {
		crumbs = c.PageCrumbs(st)
	}
	return title, crumbs
}

func pageCall(ctx context.Context, cb CallBridge, c *Component, st map[string]any, name string) (any, error) {
	res, err := cb.Call(ctx, CallRequest{Self: true, Component: c.Name, State: st, Name: name})
	if err != nil {
		return nil, err
	}
	return Canon(res.Value)
}

// crumbsOf reads a Crumbs method's value, a list of {Label, Href}.
func crumbsOf(v any) []ui.Crumb {
	list, _ := v.([]any)
	var out []ui.Crumb
	for _, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		label, _ := m["Label"].(string)
		if label == "" {
			label, _ = m["label"].(string)
		}
		href, _ := m["Href"].(string)
		if href == "" {
			href, _ = m["href"].(string)
		}
		out = append(out, ui.Crumb{Label: label, Href: href})
	}
	return out
}

// pageValue is what ["$page", …] reads: the title, and the crumbs as
// objects {"Label", "Href"}.
func pageValue(title string, crumbs []ui.Crumb) map[string]any {
	cs := make([]any, len(crumbs))
	for i, c := range crumbs {
		cs[i] = map[string]any{"Label": c.Label, "Href": c.Href}
	}
	return map[string]any{"title": title, "crumbs": cs}
}

// checkPagePath checks a path reading the page's title or crumbs.
func checkPagePath(p Path, at string, sc *scope) error {
	if sc != nil && sc.tpl != nil {
		return fmt.Errorf("%s: path %s: a template component reads the page's title and crumbs from its params, which its caller passes", at, strings.Join(p, "."))
	}
	if len(p) < 2 || p[1] != "title" && p[1] != "crumbs" {
		return fmt.Errorf("%s: path %s: the page has a title and crumbs ($page.title, $page.crumbs)", at, strings.Join(p, "."))
	}
	if p[1] == "title" && len(p) > 2 {
		return fmt.Errorf("%s: path %s: the page's title is a string, with no members", at, strings.Join(p, "."))
	}
	return nil
}

// The document's head: the manifest's "head", a tree of markup with no
// dynamics that every page's <head> holds after the engine's own <meta>
// and <title>, and its "lang", the <html>'s lang attribute.

var langRe = regexp.MustCompile(`^[A-Za-z]{1,8}(-[A-Za-z0-9]{1,8})*$`)

// headTags are tags a head's markup may not hold: the document's own.
var headTags = []string{"<html", "<head", "</head", "<body", "<title"}

func (m *Manifest) checkHead() error {
	if m.Lang != "" && !langRe.MatchString(m.Lang) {
		return fmt.Errorf("\"lang\": %q isn't a language tag (en, sw, pt-BR)", m.Lang)
	}
	if m.Head == nil {
		return nil
	}
	if len(m.Head.D) > 0 {
		return fmt.Errorf("head: %d dynamics: the document's head is markup alone (its title is the page's: a component's title)", len(m.Head.D))
	}
	lower := strings.ToLower(strings.Join(m.Head.S, ""))
	for _, t := range headTags {
		if i := strings.Index(lower, t); i >= 0 && (i+len(t) == len(lower) || strings.ContainsRune(" \t\n\r\f/>", rune(lower[i+len(t)]))) {
			if t == "<title" {
				return fmt.Errorf("head: a <title>: the engine writes the document's title, the page's (a component's title), else the app's name")
			}
			return fmt.Errorf("head: a %s> tag: the head is what goes inside the document's <head>", strings.TrimPrefix(t, "<"))
		}
	}
	return m.Head.compile("head", nil)
}

// HeadNode is the head's markup as a node of the document a serving
// engine writes, after its <meta> tags and <title>; nil when the manifest
// has none.
func (m *Manifest) HeadNode() ui.Node {
	if m.Head == nil {
		return nil
	}
	return &node{t: m.Head, state: map[string]any{}}
}

// HeadHTML is the head's markup: what goes in the document's <head> after
// its <meta> tags and <title>; "" when the manifest has none.
func (m *Manifest) HeadHTML() string {
	if m.Head == nil {
		return ""
	}
	return strings.Join(m.Head.S, "")
}

// pageValue is what the instance's ["$page", …] reads: its title and
// crumbs from the URL its last fill saw (FillURL), else from its state's
// URL fields; a page with neither reads "" and no crumbs.
func (h *HostComponent) pageValue() any {
	if h.rr().page != nil {
		return h.rr().page
	}
	if h.def == nil {
		return nil
	}
	st := map[string]any{}
	for _, f := range h.def.urls {
		if v, ok := h.state[f.field]; ok {
			st[f.field] = v
		}
	}
	return pageValue(h.def.PageTitle(st), h.def.PageCrumbs(st))
}

// callsPage reports whether the component's title or crumbs are the host's
// methods.
func (c *Component) callsPage() bool { return c != nil && (c.TitleCall || c.CrumbsCall) }

// refreshPage asks the host for the title and crumbs the methods give, with
// the instance's state, and keeps them where ["$page", …] reads them. A host
// taking no call, or a method answering something else, is the page's error:
// the manifest said the host has them.
func (h *HostComponent) refreshPage(ctx context.Context) error {
	if !h.def.callsPage() {
		return nil
	}
	cb, ok := h.bridge.(CallBridge)
	if !ok {
		return fmt.Errorf("host: %s: the host takes no call, and the manifest says its Title and Crumbs are its methods", h.def.Name)
	}
	var title string
	var crumbs []ui.Crumb
	ask := func(name string) (any, error) {
		res, err := cb.Call(ctx, CallRequest{Self: true, Component: h.def.Name, State: h.state, Name: name})
		if err != nil {
			return nil, fmt.Errorf("host: %s.%s: %w", h.def.Name, name, err)
		}
		return Canon(res.Value)
	}
	if h.def.TitleCall {
		v, err := ask("Title")
		if err != nil {
			return err
		}
		s, ok := v.(string)
		if !ok && v != nil {
			return fmt.Errorf("host: %s.Title gave %s, a title is a string", h.def.Name, jsonType(v))
		}
		title = s
	} else if h.def.Title != nil {
		title = h.def.Title.eval(h.def.URLState(ctx, nil))
	}
	if h.def.CrumbsCall {
		v, err := ask("Crumbs")
		if err != nil {
			return err
		}
		list, _ := v.([]any)
		for i, e := range list {
			if _, ok := e.(map[string]any); !ok {
				return fmt.Errorf("host: %s.Crumbs[%d] is %s, a crumb is {Label, Href}", h.def.Name, i, jsonType(e))
			}
		}
		crumbs = crumbsOf(v)
	}
	h.rw().page = pageValue(title, crumbs)
	return nil
}
