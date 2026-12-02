// Package livetest is a reference client of the live protocol, in Go: it
// keeps what a browser runtime keeps — the page's HTML for v1, each
// instance's render tree for v2 — and applies the server's messages the way
// a runtime must, so tests can check that what a client ends up with is what
// the server rendered. It is also the executable form of components.md's
// "Protocol v2" section, for runtimes to port.
//
// It runs JS commands too (commands.go) — Click, Fire, and the commands
// server messages carry — on a model of the page, so component tests check
// what a user's clicks do without a browser: Attr, HasClass, Visible, Text.
// Clicking a ui.Link, or Navigate and Patch, moves the page over the
// connection (navigate.go), through the session's router.
package livetest

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math/rand/v2"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
)

// Client is one connected page.
type Client struct {
	V int // the protocol version it joins with: 1 or 2
	// Ext is the v2 extensions it joins with: live.Extensions, unless
	// JoinExt named others.
	Ext   []string
	S     *live.Session
	Bytes int // the JSON bytes of every server message received

	html    string           // the page
	statics map[int][]string // v2: statics by id
	strs    map[int]string   // v2: kept markup by id
	trees   map[string]any   // v2: each instance's *frame, or its HTML (a string)
	ref     int

	// Clipboard is what copy commands copied last.
	Clipboard string
	// Confirm answers confirm commands; nil confirms every one.
	Confirm func(msg string) bool

	// Errors is what failed calls reported, in order (see RegisterFunc).
	Errors []string

	dom     *node                           // the page parsed, for commands
	domOf   string                          // the HTML dom is of
	over    map[string]map[string]*override // what commands changed, by element and attribute
	removed []*removal                      // the elements remove commands took off the page
	queue   []sending                       // events to send
	acc     *[]change                       // the running segment's changes, nil outside one
	pending []*pending                      // optimistic pushes sent or waiting, not yet replied to
	going   *bool                           // set when a Before chain reaches its push
	sent    *pending                        // the push a Before chain's push sent
	loadErr *string                         // the failed push's message, while its hooks run (ui.LoadError)
	now     time.Duration                   // the virtual clock timeouts run on
	held    bool                            // events wait for Deliver
	url     string                          // the page's URL, once it moved
	history []string                        // its history entries (SetURL, moves)
	entry   int                             // the current entry's
	funcs   map[string]Func
	busy    []*busyState            // what Busy commands marked, not yet undone
	streams map[string]*streamState // each stream container's rows, by instance and name (stream.go)
	frames  []*openFrame            // the components Calls opened, still open (call.go)
	result  json.RawMessage         // the settled push's result, while its hooks run (ui.Result)
	calls   int                     // the Calls opened so far, naming them
	states  map[string]any          // the client states the page keeps, by key (states.go)
}

type frame struct {
	t int
	d []any // string, *frame, *list, ref
}

type list struct{ c []*frame }

type ref string

// Join connects a client speaking version v to s, with every v2
// extension the session speaks (live.Extensions).
func Join(s *live.Session, v int) (*Client, error) {
	return JoinExt(s, v, live.Extensions...)
}

// JoinExt connects a client speaking version v with the v2 extensions ext
// to s: none, for the forms a client predating them gets.
func JoinExt(s *live.Session, v int, ext ...string) (*Client, error) {
	c := &Client{V: v, S: s, Ext: ext}
	m, err := c.Send(live.ClientMessage{Type: live.Join, V: v, Ext: ext})
	if err != nil {
		return nil, err
	}
	if m.Type != live.Render {
		return nil, fmt.Errorf("join: %s %s", m.Type, m.Error)
	}
	return c, nil
}

// Send sends m through the session's JSON interface and applies the reply.
func (c *Client) Send(m live.ClientMessage) (live.ServerMessage, error) {
	reply, err := c.send(m, nil)
	if err != nil {
		return reply, err
	}
	return reply, c.flush()
}

// send sends m and applies the reply, settling p, the optimistic push m
// is the event of: the reply's markup, p's reverts when it failed, the
// commands the reply carries, then p's hook.
func (c *Client) send(m live.ClientMessage, p *pending) (live.ServerMessage, error) {
	c.ref++
	m.Ref = c.ref
	data, _ := json.Marshal(m)
	out := c.S.HandleJSON(data)
	c.Bytes += len(out)
	var reply live.ServerMessage
	if err := json.Unmarshal(out, &reply); err != nil {
		return reply, err
	}
	if reply.Ref != c.ref {
		return reply, fmt.Errorf("reply to %d, want %d", reply.Ref, c.ref)
	}
	if err := c.applyMarkup(out); err != nil {
		return reply, err
	}
	c.reconcile()
	failed := reply.Type == live.Error || reply.Error != ""
	if p != nil {
		c.pending = slices.DeleteFunc(c.pending, func(x *pending) bool { return x == p })
		if p.settled {
			p = nil // timed out: settled already
		} else if failed && !p.keep {
			c.revert(p.changes)
		}
	}
	if err := c.runPushed(reply.JS); err != nil {
		return reply, err
	}
	var err error
	if p != nil {
		if failed {
			p.msg = reply.Error
		}
		c.result = reply.Result
		err = c.settle(p, !failed)
		c.result = nil
	}
	return reply, errors.Join(err, c.closedGone())
}

// Event sends an event.
func (c *Client) Event(ev ui.Event) (live.ServerMessage, error) {
	return c.Send(live.ClientMessage{Type: live.EventMsg, Event: ev})
}

// HTML is the page as the client holds it.
func (c *Client) HTML() string { return c.html }

var handlerAttr = regexp.MustCompile(`data-vk-on-(\w+)="([^"]+)"`)

// Handlers is every event handler on the page: its event and target.
func (c *Client) Handlers() [][2]string {
	var out [][2]string
	for _, m := range handlerAttr.FindAllStringSubmatch(c.html, -1) {
		out = append(out, [2]string{m[1], m[2]})
	}
	return out
}

// RandomEvent is an event of a random handler on the page, with a random
// value and form; ok is false when the page has none.
func (c *Client) RandomEvent(r *rand.Rand, words []string) (ui.Event, bool) {
	hs := c.Handlers()
	if len(hs) == 0 {
		return ui.Event{}, false
	}
	h := hs[r.IntN(len(hs))]
	w := words[r.IntN(len(words))]
	return ui.Event{Target: h[1], Type: h[0], Value: w, Form: url.Values{"name": {w}}}, true
}

// Apply applies a server message's JSON: its markup, keeping what commands
// changed where the server renders it as before, then the commands it
// carries. Their pushes are sent by Send, or by the next Fire.
func (c *Client) Apply(data []byte) error {
	if err := c.applyMarkup(data); err != nil {
		return err
	}
	c.reconcile()
	var m struct {
		JS []live.JSPush `json:"js"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	return errors.Join(c.runPushed(m.JS), c.closedGone())
}

// Info delivers a broadcast to the session (Session.Info) and applies what
// it changed, as a transport would send it.
func (c *Client) Info(topic string, msg any) error {
	p, err := c.S.Info(topic, msg)
	if err != nil {
		return err
	}
	if err := c.Apply(live.Marshal(live.PatchMessage(0, p))); err != nil {
		return err
	}
	return c.flush()
}

func (c *Client) applyMarkup(data []byte) error {
	var m struct {
		Type    string        `json:"type"`
		V       int           `json:"v"`
		HTML    string        `json:"html"`
		Updates []live.Update `json:"updates"`
		Trees   []struct {
			ID   string `json:"id"`
			Full bool   `json:"full"`
			Tree any    `json:"tree"`
			HTML string `json:"html"`
		} `json:"trees"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	switch m.Type {
	case live.Render:
		if m.V < 2 {
			h, err := c.streamed(m.HTML, true)
			c.html = h
			return err
		}
		c.statics, c.strs, c.trees = map[int][]string{}, map[int]string{}, map[string]any{}
	case live.PatchMsg:
		if c.trees == nil {
			for _, u := range m.Updates {
				h, err := c.streamed(u.HTML, true)
				if err != nil {
					return err
				}
				if err := c.morph(u.ID, h); err != nil {
					return err
				}
			}
			return nil
		}
	default:
		return nil
	}
	// v2: apply every entry, then morph the updated instances outermost
	// first, as a browser does, and check the result against the page the
	// trees render.
	for _, e := range m.Trees {
		var err error
		switch {
		case e.Full:
			c.trees[e.ID], err = c.frame(e.Tree)
		case e.Tree == nil:
			c.trees[e.ID] = e.HTML
		default:
			f, ok := c.trees[e.ID].(*frame)
			ch, _ := e.Tree.(map[string]any)
			if !ok || ch["u"] == nil {
				return fmt.Errorf("a change for %s, which holds no tree", e.ID)
			}
			err = c.update(f, ch["u"])
		}
		if err != nil {
			return fmt.Errorf("%s: %w", e.ID, err)
		}
	}
	page, err := c.instHTML(live.RootID)
	if err == nil {
		page, err = c.streamed(page, true)
	}
	if err != nil {
		return err
	}
	if m.Type == live.PatchMsg {
		for _, e := range m.Trees {
			h, err := c.instHTML(e.ID)
			if err == nil {
				h, err = c.streamed(h, false)
			}
			if err != nil {
				return err
			}
			if err := c.morph(e.ID, h); err != nil {
				return err
			}
		}
		if c.html != page {
			return fmt.Errorf("the page morphed instance by instance:\n%s\nisn't the page the trees render:\n%s", c.html, page)
		}
	}
	c.html = page
	return nil
}

// morph replaces the element whose data-vk-id is id with html (the page's
// content for the root); an element no longer on the page is skipped.
func (c *Client) morph(id, html string) error {
	if id == live.RootID {
		c.html = html
		return nil
	}
	at := strings.Index(c.html, `data-vk-id="`+id+`"`)
	if at < 0 {
		return nil
	}
	start := strings.LastIndexByte(c.html[:at], '<')
	tag := c.html[start+1 : start+1+strings.IndexAny(c.html[start+1:], " >")]
	end := elementEnd(c.html, start, tag)
	if end < 0 {
		return fmt.Errorf("no end of <%s> for %s", tag, id)
	}
	c.html = c.html[:start] + html + c.html[end:]
	return nil
}

func elementEnd(s string, start int, tag string) int {
	if ui.Void(tag) {
		return start + strings.IndexByte(s[start:], '>') + 1
	}
	depth, i := 0, start
	for {
		o := indexTag(s[i:], "<"+tag)
		cl := strings.Index(s[i:], "</"+tag+">")
		if cl < 0 {
			return -1
		}
		if o >= 0 && o < cl {
			depth++
			i += o + 1
			continue
		}
		depth--
		i += cl + len(tag) + 3
		if depth == 0 {
			return i
		}
	}
}

// indexTag finds an opening tag named exactly so (<li, not <link).
func indexTag(s, open string) int {
	for off := 0; ; {
		j := strings.Index(s[off:], open)
		if j < 0 {
			return -1
		}
		k := off + j + len(open)
		if k < len(s) && (s[k] == ' ' || s[k] == '>' || s[k] == '/') {
			return off + j
		}
		off = k
	}
}

func (c *Client) frame(v any) (*frame, error) {
	o, ok := v.(map[string]any)
	if !ok || o["t"] == nil {
		return nil, fmt.Errorf("not a frame: %v", v)
	}
	f := &frame{t: int(o["t"].(float64))}
	if s, ok := o["s"].([]any); ok {
		st := make([]string, len(s))
		for i, x := range s {
			st[i] = x.(string)
		}
		c.statics[f.t] = st
	}
	ds, _ := o["d"].([]any)
	for _, d := range ds {
		x, err := c.dyn(d)
		if err != nil {
			return nil, err
		}
		f.d = append(f.d, x)
	}
	if st, ok := c.statics[f.t]; !ok || len(st) != len(f.d)+1 {
		return nil, fmt.Errorf("frame %d: %d dynamics for statics %q", f.t, len(f.d), st)
	}
	return f, nil
}

func (c *Client) dyn(v any) (any, error) {
	switch v := v.(type) {
	case string:
		return v, nil
	case map[string]any:
		switch {
		case v["r"] != nil:
			id := int(v["r"].(float64))
			if s, ok := v["v"].(string); ok {
				c.strs[id] = s
			}
			s, ok := c.strs[id]
			if !ok {
				return nil, fmt.Errorf("no string %d", id)
			}
			return s, nil
		case v["c"] != nil:
			l := &list{}
			for _, it := range v["c"].([]any) {
				f, err := c.frame(it)
				if err != nil {
					return nil, err
				}
				l.c = append(l.c, f)
			}
			return l, nil
		case v["id"] != nil:
			return ref(v["id"].(string)), nil
		case v["st"] != nil:
			return streamAttrs(v["st"])
		}
		return c.frame(v)
	}
	return nil, fmt.Errorf("not a dynamic: %v", v)
}

// update applies a frame change's map, {"i": change, …}.
func (c *Client) update(f *frame, u any) error {
	m, ok := u.(map[string]any)
	if !ok {
		return fmt.Errorf("not a change: %v", u)
	}
	// In index order, as the browser applies them: a string sent by
	// reference is defined where it first appears.
	idx := make([]int, 0, len(m))
	for k := range m {
		i, err := strconv.Atoi(k)
		if err != nil || i < 0 || i >= len(f.d) {
			return fmt.Errorf("no dynamic %s", k)
		}
		idx = append(idx, i)
	}
	slices.Sort(idx)
	for _, i := range idx {
		var err error
		if f.d[i], err = c.change(f.d[i], m[strconv.Itoa(i)]); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) change(old, ch any) (any, error) {
	o, ok := ch.(map[string]any)
	if !ok {
		return c.dyn(ch)
	}
	switch {
	case o["u"] != nil:
		f, ok := old.(*frame)
		if !ok {
			return nil, fmt.Errorf("an update of a non-frame")
		}
		return f, c.update(f, o["u"])
	case o["k"] != nil:
		l, ok := old.(*list)
		if !ok {
			return nil, fmt.Errorf("item steps on a non-loop")
		}
		out := &list{}
		i := 0
		for _, st := range o["k"].([]any) {
			switch st := st.(type) {
			case float64:
				n := int(st)
				if n < 0 {
					i -= n
					continue
				}
				if i+n > len(l.c) {
					return nil, fmt.Errorf("past the items")
				}
				out.c = append(out.c, l.c[i:i+n]...)
				i += n
			case map[string]any:
				switch {
				case st["m"] != nil:
					j := int(st["m"].(float64))
					if j < 0 || j >= len(l.c) {
						return nil, fmt.Errorf("no item %d to move", j)
					}
					if st["u"] != nil {
						if err := c.update(l.c[j], st["u"]); err != nil {
							return nil, err
						}
					}
					out.c = append(out.c, l.c[j])
				case st["u"] != nil:
					if i >= len(l.c) {
						return nil, fmt.Errorf("past the items")
					}
					if err := c.update(l.c[i], st["u"]); err != nil {
						return nil, err
					}
					out.c = append(out.c, l.c[i])
					i++
				default:
					f, err := c.frame(st)
					if err != nil {
						return nil, err
					}
					out.c = append(out.c, f)
				}
			}
		}
		return out, nil
	case o["p"] != nil:
		s, ok := old.(string)
		if !ok {
			return nil, fmt.Errorf("a token patch of a non-string")
		}
		return tokenPatch(s, o["p"].([]any))
	case o["cp"] != nil:
		s, ok := old.(string)
		if !ok || !ui.IsClientMount(s) {
			return nil, fmt.Errorf("a client component's props patch of a non-mount")
		}
		return mountPatch(s, o["cp"])
	}
	return c.dyn(ch)
}

// mountPatch applies {"cp": …} to a client component's mount attribute:
// each prop's new value, or a keyed list prop's steps.
func mountPatch(attr string, cp any) (string, error) {
	const pre = ` data-vk-c="`
	v := strings.TrimSuffix(strings.TrimPrefix(attr, pre), `"`)
	d := json.NewDecoder(strings.NewReader(html.UnescapeString(v)))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		return "", fmt.Errorf("a client mount: %w", err)
	}
	props, _ := m["p"].(map[string]any)
	chs, ok := cp.(map[string]any)
	if !ok || props == nil {
		return "", fmt.Errorf("a props patch of a mount with no props")
	}
	for k, ch := range chs {
		ch, _ := ch.(map[string]any)
		if _, ok := props[k]; !ok || ch == nil {
			return "", fmt.Errorf("a props patch of prop %s", k)
		}
		if steps, ok := ch["k"].([]any); ok {
			items, _ := props[k].([]any)
			now, err := listSteps(items, steps)
			if err != nil {
				return "", fmt.Errorf("prop %s: %w", k, err)
			}
			props[k] = now
			continue
		}
		props[k] = ch["v"]
	}
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(m); err != nil {
		return "", err
	}
	return pre + html.EscapeString(strings.TrimSuffix(b.String(), "\n")) + `"`, nil
}

// listSteps applies a list prop's steps to its items.
func listSteps(items, steps []any) ([]any, error) {
	var out []any
	i := 0
	for _, st := range steps {
		switch st := st.(type) {
		case float64:
			n := int(st)
			if n < 0 {
				i -= n
				continue
			}
			if i+n > len(items) {
				return nil, fmt.Errorf("past the items")
			}
			out = append(out, items[i:i+n]...)
			i += n
		case map[string]any:
			u, changed := st["u"]
			switch m, moved := st["m"].(float64); {
			case moved:
				j := int(m)
				if j < 0 || j >= len(items) {
					return nil, fmt.Errorf("no item %d to move", j)
				}
				if !changed {
					u = items[j]
				}
				out = append(out, u)
			case changed:
				if i >= len(items) {
					return nil, fmt.Errorf("past the items")
				}
				out = append(out, u)
				i++
			default:
				out = append(out, st["n"])
			}
		default:
			return nil, fmt.Errorf("not a step: %v", st)
		}
	}
	return out, nil
}

func tokenPatch(old string, steps []any) (string, error) {
	toks := tokenize(old)
	var b strings.Builder
	i := 0
	for _, st := range steps {
		switch st := st.(type) {
		case string:
			b.WriteString(st)
		case float64:
			n := int(st)
			if n < 0 {
				i -= n
				continue
			}
			if i+n > len(toks) {
				return "", fmt.Errorf("token patch past the end")
			}
			b.WriteString(strings.Join(toks[i:i+n], ""))
			i += n
		case []any:
			if len(st) != 2 {
				return "", fmt.Errorf("a dictionary step in a tree's token patch")
			}
			p, n := int(st[0].(float64)), int(st[1].(float64))
			b.WriteString(strings.Join(toks[p:p+n], ""))
		}
	}
	return b.String(), nil
}

func tokenize(html string) []string {
	var out []string
	start := 0
	for i := 0; i < len(html); i++ {
		switch html[i] {
		case '<':
			if i > start {
				out = append(out, html[start:i])
				start = i
			}
		case '>', '"':
			out = append(out, html[start:i+1])
			start = i + 1
		case ';':
			if i >= 4 && html[i-4:i+1] == "&#34;" {
				out = append(out, html[start:i+1])
				start = i + 1
			}
		}
	}
	if start < len(html) {
		out = append(out, html[start:])
	}
	return out
}

// instHTML renders an instance from what the client holds.
func (c *Client) instHTML(id string) (string, error) {
	var b strings.Builder
	err := c.write(&b, id, 0)
	return b.String(), err
}

func (c *Client) write(b *strings.Builder, id string, depth int) error {
	if depth > 1000 {
		return fmt.Errorf("instances reference each other")
	}
	switch t := c.trees[id].(type) {
	case string:
		b.WriteString(t)
		return nil
	case *frame:
		return c.writeFrame(b, t, depth)
	}
	return fmt.Errorf("no instance %s", id)
}

func (c *Client) writeFrame(b *strings.Builder, f *frame, depth int) error {
	st := c.statics[f.t]
	b.WriteString(st[0])
	for i, d := range f.d {
		switch d := d.(type) {
		case string:
			b.WriteString(d)
		case *frame:
			if err := c.writeFrame(b, d, depth); err != nil {
				return err
			}
		case *list:
			for _, it := range d.c {
				if err := c.writeFrame(b, it, depth); err != nil {
					return err
				}
			}
		case ref:
			if err := c.write(b, string(d), depth+1); err != nil {
				return err
			}
		}
		b.WriteString(st[i+1])
	}
	return nil
}
