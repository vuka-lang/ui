package host

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Streams (vuka-lang/ui#151): a state field of kind "stream" is a
// ui.Stream the engine holds for the instance, as a Go component holds its
// ui.Stream field. Its rows are never in the state: a host result carries
// operations on it, which the next reply sends and the engine then
// forgets, the browser keeping the rows —
//
//	"streams": {"messages": [
//	  {"op": "insert", "rows": [{"id": 7, "text": "hi"}]},
//	  {"op": "delete", "keys": [3]}
//	]}
//
// — the ops of ui.Stream, in order: insert (Insert, at the end), prepend
// (Prepend), insert_at (InsertAt, "at" the position), delete (Delete, by
// key), reset (Reset, with the rows that replace the browser's) and limit
// (Limit, "limit" the count, "trim" the end it trims). The field's
// manifest entry gives the path of a row's key in the row and the limit
// the stream starts with:
//
//	"messages": {"kind": "stream", "key": ["id"], "limit": 200}
//
// Its markup is its container, as a Go template's loop over Rows() is:
// the stream node between the container's attributes, then the rows node,
// the container's only content, rendering a row's tree for each row the
// batch inserts, the row one element whose start tag renders the row's
// key in data-vk-row:
//
//	stream  {"t":"stream", "p":["messages"]}
//	rows    {"t":"rows", "over":["messages"], "as":"m", "key":["id"], "tree":<tree>}
//
//	{"s": ["<ul class=\"log\"", ">", "</ul>"], …} with the rows' tree
//	{"s": ["<li data-vk-row=\"", "\">", "</li>"], "d": [{"t":"v","p":["m","id"],"esc":"attr"}, {"t":"v","p":["m","text"],"esc":"text"}]}

// Stream node types (Dyn.T).
const (
	// TStream is a stream's container attributes: between its start tag's
	// attributes, last.
	TStream = "stream"
	// TRows is a stream's rows: its container's only content.
	TRows = "rows"
)

// Trim ends of a stream's limit (StateField.Trim, a limit op's trim).
const (
	TrimStart = "start"
	TrimEnd   = "end"
)

func init() {
	nodeFields[TStream] = struct{ required, optional []string }{[]string{"t", "p"}, nil}
	nodeFields[TRows] = struct{ required, optional []string }{[]string{"t", "over", "as", "key", "tree"}, nil}
}

// StreamOp is an operation on a stream, as a host's result carries it.
type StreamOp struct {
	Op    string `json:"op"`
	Rows  []any  `json:"rows,omitempty"`
	Keys  []any  `json:"keys,omitempty"`
	At    int    `json:"at,omitempty"`
	Limit int    `json:"limit,omitempty"`
	Trim  string `json:"trim,omitempty"`
}

// Stream operations (StreamOp.Op).
const (
	OpInsert   = "insert"
	OpPrepend  = "prepend"
	OpInsertAt = "insert_at"
	OpDelete   = "delete"
	OpReset    = "reset"
	OpLimit    = "limit"
)

// checkField checks a field's settings against its kind: a stream's key,
// limit and trim, a presence list's topic, and nothing of either on
// another kind.
func (c *Component) checkField(at string, f StateField) error {
	if f.Kind != KindSignal && (f.Sync || f.Keep != "" || f.Shared || f.Scope != "" || f.Notify != nil || len(f.From) > 0) {
		return fmt.Errorf("%s: sync, keep, shared, scope, notify and from are a signal's (kind \"signal\")", at)
	}
	if f.Kind != KindStream && (f.Key != nil || f.Limit != 0 || f.Trim != "") {
		return fmt.Errorf("%s: key, limit and trim are a stream's (kind \"stream\")", at)
	}
	if f.Kind != KindPresence && f.Topic != nil {
		return fmt.Errorf("%s: topic is a presence list's (kind \"presence\")", at)
	}
	if (f.Kind == KindStream || f.Kind == KindPresence) && f.URL != "" {
		return fmt.Errorf("%s: a %s isn't bound from the URL", at, f.Kind)
	}
	switch f.Kind {
	case KindStream:
		if len(f.Key) == 0 {
			return fmt.Errorf("%s: a stream names the path of its rows' key: \"key\": [\"id\"]", at)
		}
		if slices.Contains(f.Key, "") {
			return fmt.Errorf("%s.key: a path's segment is empty", at)
		}
		if f.Limit < 0 {
			return fmt.Errorf("%s.limit: %d: a limit is 0 (none) or more", at, f.Limit)
		}
		if f.Trim != "" && f.Trim != TrimStart && f.Trim != TrimEnd {
			return fmt.Errorf("%s.trim: %q, not start or end", at, f.Trim)
		}
		if f.Trim != "" && f.Limit == 0 {
			return fmt.Errorf("%s.trim: a trim is a limit's: set limit", at)
		}
	case KindPresence:
		if f.Topic == nil || (f.Topic.Const == nil) == (f.Topic.Path == nil) {
			return fmt.Errorf("%s: a presence list names its topic: \"topic\": {\"const\": \"lobby\"} or {\"path\": [\"room\"]}", at)
		}
		if f.Topic.Path != nil {
			if slices.Contains(f.Topic.Path, "") {
				return fmt.Errorf("%s.topic.path: a path's segment is empty", at)
			}
			if k, ok := c.State[f.Topic.Path[0]]; !ok || engineField(k) || k.Kind == KindUpload {
				return fmt.Errorf("%s.topic.path: the state declares no field %q to read the topic from", at, f.Topic.Path[0])
			}
		}
	}
	return nil
}

// engineField reports whether a field is the engine's to fill, never the
// host's state: a stream or a presence list.
func engineField(f StateField) bool { return f.Kind == KindStream || f.Kind == KindPresence }

// decodeStream reads a stream or rows node's members, m, into d.
func (d *Dyn) decodeStream(m map[string]json.RawMessage, at string) error {
	var err error
	if d.T == TStream {
		d.P, err = decodePath(m["p"], at+".p")
		return err
	}
	if d.Over, err = decodePath(m["over"], at+".over"); err != nil {
		return err
	}
	if err := json.Unmarshal(m["as"], &d.As); err != nil {
		return fmt.Errorf("%s.as: want a string: %v", at, err)
	}
	if !isIdent(d.As) {
		return fmt.Errorf("%s.as: %q isn't a name", at, d.As)
	}
	if d.Key, err = decodePath(m["key"], at+".key"); err != nil {
		return err
	}
	d.Tree, err = decodeTree(m["tree"], at+".tree")
	return err
}

// streamField is the stream field a stream or rows node names: one segment,
// a field of kind stream of the component's own state.
func (d *Dyn) streamField(at string, p Path, sc *scope) (StateField, error) {
	if sc == nil || sc.fields == nil || sc.tpl != nil || sc.slots != nil {
		return StateField{}, fmt.Errorf("%s: a stream renders in its component's own tree, not a template's or a layout's", at)
	}
	f, ok := sc.fields[p[0]]
	switch {
	case !ok:
		return f, fmt.Errorf("%s: the component's state declares no field %q", at, p[0])
	case f.Kind != KindStream:
		return f, fmt.Errorf("%s: %s is %s, not a stream (kind \"stream\")", at, p[0], kindName(f.Kind))
	case len(p) != 1:
		return f, fmt.Errorf("%s: %s is a stream, and a stream's node names it alone: [%q]", at, strings.Join(p, "."), p[0])
	case len(sc.loops) > 0:
		return f, fmt.Errorf("%s: the container of stream %s is inside a loop: the browser keeps one container's rows", at, p[0])
	}
	return f, nil
}

// checkStream checks a stream or rows node where it stands.
func (d *Dyn) checkStream(at string, tk *tokenizer, sc *scope) error {
	if d.T == TStream {
		if d.hc.kind != stInTag {
			return fmt.Errorf("%s: a stream's attributes render between its container's start tag's attributes, not %s", at, tk.where())
		}
		f, err := d.streamField(at, d.P, sc)
		if err != nil {
			return err
		}
		if sc.streams == nil {
			sc.streams = map[string]bool{}
		}
		if sc.streams[d.P[0]] {
			return fmt.Errorf("%s: a second container of stream %s: a stream has one container", at, d.P[0])
		}
		sc.streams[d.P[0]] = true
		d.skey = f.Key
		return nil
	}
	if d.hc.kind != stText {
		return fmt.Errorf("%s: a stream's rows render as its container's content, not %s", at, tk.where())
	}
	f, err := d.streamField(at, d.Over, sc)
	if err != nil {
		return err
	}
	if !slices.Equal(d.Key, f.Key) {
		return fmt.Errorf("%s.key: %s, and the manifest's stream %s keys its rows by %s", at, strings.Join(d.Key, "."), d.Over[0], strings.Join(f.Key, "."))
	}
	in := *sc
	in.loops, in.inArm = append(slices.Clip(sc.loops), d.As), true
	if err := armBalanced(d.Tree, at+".tree", *tk, &in); err != nil {
		return err
	}
	return d.checkRow(at + ".tree")
}

// checkRow checks a rows node's tree is one element whose start tag
// renders the row's key in data-vk-row, as a Go stream row's key attribute
// renders.
func (d *Dyn) checkRow(at string) error {
	if rootTag(d.Tree) == 0 {
		return fmt.Errorf("%s: a stream row is one element with a key, and this is other markup", at)
	}
	key := append(Path{d.As}, d.Key...)
	for _, x := range d.Tree.D {
		if x.T == TValue && x.hc.kind == stAttrValue && x.hc.attr == "data-vk-row" && slices.Equal(x.P, key) {
			return nil
		}
	}
	return fmt.Errorf("%s: a stream row's element renders its key in data-vk-row: <li data-vk-row=\"{%s}\">", at, strings.Join(key, "."))
}

// checkStreams checks each rows node of t is its container's only content,
// right after the container's stream node: ">" between them, its end tag
// after.
func (t *Tree) checkStreams(at string) error {
	for i, d := range t.D {
		if d.T != TRows {
			continue
		}
		dat := fmt.Sprintf("%s.d[%d] (rows)", at, i)
		if i == 0 || t.D[i-1].T != TStream || t.D[i-1].P[0] != d.Over[0] || t.S[i] != ">" || !strings.HasPrefix(t.S[i+1], "</") {
			return fmt.Errorf("%s: the rows of stream %s are the only content of their container, whose start tag ends with its stream node: <ul …{stream}>{rows}</ul>", dat, d.Over[0])
		}
	}
	for i, d := range t.D {
		if d.T == TStream && (i+1 >= len(t.D) || t.D[i+1].T != TRows) {
			return fmt.Errorf("%s.d[%d] (stream): the container of stream %s holds its rows node alone", at, i, d.P[0])
		}
	}
	return nil
}

// parseStreams is a result's stream operations, checked against the
// component's streams: each a known op, its rows with keys.
func (c *Component) parseStreams(ops map[string][]StreamOp) (map[string][]StreamOp, error) {
	if len(ops) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(ops))
	for n := range ops {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make(map[string][]StreamOp, len(ops))
	for _, name := range names {
		f, ok := c.State[name]
		if !ok || f.Kind != KindStream {
			return nil, fmt.Errorf("host: %s's result has operations on %q, which its manifest doesn't declare a stream", c.Name, name)
		}
		for i, op := range ops[name] {
			at := fmt.Sprintf("host: %s's stream %s, operation %d (%s)", c.Name, name, i, op.Op)
			switch op.Op {
			case OpInsert, OpPrepend, OpInsertAt, OpReset:
				rows, err := Canon(op.Rows)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", at, err)
				}
				l, _ := rows.([]any)
				for j, r := range l {
					if lookup(r, f.Key) == nil {
						return nil, fmt.Errorf("%s: row %d has no key at %s", at, j, strings.Join(f.Key, "."))
					}
				}
				op.Rows = l
			case OpDelete:
				keys := make([]any, len(op.Keys))
				for j, k := range op.Keys {
					s, err := text(k)
					if err != nil || k == nil {
						return nil, fmt.Errorf("%s: key %d isn't a key", at, j)
					}
					keys[j] = s
				}
				op.Keys = keys
			case OpLimit:
				if op.Limit < 0 {
					return nil, fmt.Errorf("%s: %d: a limit is 0 (none) or more", at, op.Limit)
				}
				if op.Trim != "" && op.Trim != TrimStart && op.Trim != TrimEnd {
					return nil, fmt.Errorf("%s: trim %q, not start or end", at, op.Trim)
				}
			default:
				return nil, fmt.Errorf("%s: no operation %q (insert, prepend, insert_at, delete, reset, limit)", at, op.Op)
			}
			out[name] = append(out[name], op)
		}
	}
	return out, nil
}

// newStreams starts the instance's streams, as a mount starts a Go
// component's: a new generation each, at the manifest's limit.
func (h *HostComponent) newStreams() {
	if h.rr().streams != nil {
		h.rw().streams = nil
	}
	for name, f := range h.def.State {
		if f.Kind != KindStream {
			continue
		}
		if h.rr().streams == nil {
			h.rw().streams = map[string]*ui.Stream[any]{}
		}
		s := ui.NewStream[any](name)
		if f.Limit > 0 {
			limit(s, f.Limit, f.Trim)
		}
		h.rr().streams[name] = s
	}
}

func limit(s *ui.Stream[any], n int, trim string) {
	l := s.Limit(n)
	switch trim {
	case TrimStart:
		l.TrimStart()
	case TrimEnd:
		l.TrimEnd()
	}
}

// applyStreams queues ops, parsed (parseStreams), on the instance's
// streams.
func (h *HostComponent) applyStreams(ops map[string][]StreamOp) {
	for name, l := range ops {
		s := h.rr().streams[name]
		for _, op := range l {
			switch op.Op {
			case OpInsert:
				s.Insert(op.Rows...)
			case OpPrepend:
				s.Prepend(op.Rows...)
			case OpInsertAt:
				s.InsertAt(op.At, op.Rows...)
			case OpReset:
				s.Reset(op.Rows...)
			case OpDelete:
				s.Delete(op.Keys...)
			case OpLimit:
				limit(s, op.Limit, op.Trim)
			}
		}
	}
}

// EachStream calls each with the instance's streams, by name
// (ui.StreamOwner): the session flushes their batches once a reply
// carrying them is written.
func (h *HostComponent) EachStream(each func(name string, s ui.AnyStream)) {
	names := make([]string, 0, len(h.rr().streams))
	for n := range h.rr().streams {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		each(n, h.rr().streams[n])
	}
}

// streamAttrs renders a stream node: the batch of the stream's queued
// operations, as its container's attributes; the rows node after it draws
// the rows the batch inserts.
func (r *renderer) streamAttrs(d *Dyn) (any, error) {
	name := d.P[0]
	s := r.streams[name]
	if s == nil {
		s = ui.NewStream[any](name) // a render outside a mounted instance: no rows
	}
	rows := s.Rows()
	keys := make([]string, len(rows))
	for i, row := range rows {
		k, err := text(lookup(row, d.skey))
		if err != nil {
			return nil, &RenderError{"stream " + name, err}
		}
		keys[i] = k
	}
	b := s.KeyedBlock(keys)
	if err := b.Err(); err != nil {
		return nil, &RenderError{"stream " + name, err}
	}
	if r.blocks == nil {
		r.blocks, r.blockRows = map[string]*ui.StreamBlock{}, map[string][]any{}
	}
	r.blocks[name] = b
	r.blockRows[name] = rows
	return b.AttrHTML(), nil
}

// streamRows renders a rows node: the row tree for each row its stream's
// batch inserts, a stream's list, keyed as a Go stream's rows are.
func (r *renderer) streamRows(d *Dyn) (any, error) {
	name := d.Over[0]
	b := r.blocks[name]
	if b == nil {
		return nil, &RenderError{"rows " + name, fmt.Errorf("no stream node before it")}
	}
	rows := r.blockRows[name]
	l := &ui.TreeList{Stream: true}
	r.vars = append(r.vars, loopVar{name: d.As})
	defer func() { r.vars = r.vars[:len(r.vars)-1] }()
	for _, in := range b.Inserts() {
		r.vars[len(r.vars)-1].item = rows[in.Index]
		prev := r.ctx
		r.ctx = ui.WithStreamRow(r.context(), in.Key)
		t, err := r.tree(d.Tree)
		r.ctx = prev
		if err != nil {
			return nil, err
		}
		l.Items = append(l.Items, t)
		l.Keys = append(l.Keys, "row="+in.Key)
	}
	b.Shown()
	return l, nil
}

// KeepsStreams reports whether the instance has streams (ui.HasStreams).
func (h *HostComponent) KeepsStreams() bool { return len(h.rr().streams) > 0 }
