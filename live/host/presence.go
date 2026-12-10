package host

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Presence (vuka-lang/ui#152): which instances are on a topic, under what
// key. A host result tracks the instance on a topic, or stops —
//
//	"track":   [{"topic": "room:lobby", "key": "ada", "meta": {"name": "Ada"}}]
//	"untrack": ["room:lobby"]
//
// — one membership per instance and topic, tracking again replacing it,
// and the instance's memberships end when it unmounts (its page closed or
// navigated away). A state field of kind "presence" is the list of a
// topic's members, which the engine puts in the state it renders, never
// in the host's:
//
//	"online": {"kind": "presence", "topic": {"const": "room:lobby"}}
//	[{"key": "ada", "metas": [{"name": "Ada"}, …]}, …]   (by key; a meta per instance)
//
// Each change publishes a diff, {"joins": {key: {"metas": […]}}, "leaves":
// {…}}, on the topic's presence topic (PresenceTopic), through the app's
// Publish — a serving engine's broadcast, and so its relay, across
// replicas. An instance showing a topic's list or tracking on it renders
// again on each diff; one whose host subscribes to the topic also gets the
// diff as an info call (InfoRequest.Presence) first. A list is the engine
// process's members, then the ones other processes' instances track when
// it is given them (SetOthers): a serving engine's replicas share theirs
// over its relay (vuka-lang/web#186).

// Track is a result's membership of the instance on a topic, under a key,
// with the host's meta (any JSON value).
type Track struct {
	Topic string `json:"topic"`
	Key   string `json:"key"`
	Meta  any    `json:"meta,omitempty"`
}

// PresenceDiff is what changed on a topic: the members that joined and
// left, by key, each with the metas of the memberships that came or went.
type PresenceDiff struct {
	Joins  map[string]PresenceMetas `json:"joins"`
	Leaves map[string]PresenceMetas `json:"leaves"`
}

// PresenceMetas is the metas of a key's memberships.
type PresenceMetas struct {
	Metas []any `json:"metas"`
}

// PresenceEntry is a member of a topic's list: its key and the metas of
// its memberships, in the order they joined.
type PresenceEntry struct {
	Key   string `json:"key"`
	Metas []any  `json:"metas"`
}

// PresenceTopic is the topic a topic's presence diffs are published on.
func PresenceTopic(topic string) string { return presencePrefix + topic }

const presencePrefix = "\x00presence:"

// Presence is an app's memberships, by topic: what its instances track.
type Presence struct {
	app *App

	mu     sync.Mutex
	topics map[string]map[string][]member // topic → key → its memberships, in join order
	others func(topic string) []PresenceEntry
	lists  map[string][]any // list's result by topic, until the topic changes; none with others
	gen    uint64           // the changes made, so a list built across one isn't kept
}

type member struct {
	ref  string // the instance's session
	meta any
}

// List is the members of topic, by key: this process's, and the other
// processes' (SetOthers) after them.
func (p *Presence) List(topic string) []PresenceEntry {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	out := p.local(topic)
	others := p.others
	p.mu.Unlock()
	if others == nil {
		return out
	}
	return mergePresence(out, others(topic))
}

// local is this process's members of topic, by key; p.mu held.
func (p *Presence) local(topic string) []PresenceEntry {
	byKey := p.topics[topic]
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]PresenceEntry, len(keys))
	for i, k := range keys {
		e := PresenceEntry{Key: k, Metas: make([]any, len(byKey[k]))}
		for j, m := range byKey[k] {
			e.Metas[j] = m.meta
		}
		out[i] = e
	}
	return out
}

// Local is this process's members of every topic it has any on, by topic:
// what a replica of a serving engine states to the others (vuka-lang/web#186).
func (p *Presence) Local() map[string][]PresenceEntry {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string][]PresenceEntry, len(p.topics))
	for topic := range p.topics {
		out[topic] = p.local(topic)
	}
	return out
}

// SetOthers gives the members other processes' instances track on a
// topic — a serving engine's other replicas', which its relay keeps
// (vuka-lang/web#186) — for List to merge after this process's: a key's
// metas from both, this process's first. Set it before serving.
func (p *Presence) SetOthers(others func(topic string) []PresenceEntry) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.others = others
	p.lists = nil
	p.gen++
	p.mu.Unlock()
}

// mergePresence is two lists of a topic as one, by key: a key's metas
// from a, then from b.
func mergePresence(a, b []PresenceEntry) []PresenceEntry {
	if len(b) == 0 {
		return a
	}
	byKey := make(map[string]int, len(a)+len(b))
	out := make([]PresenceEntry, 0, len(a)+len(b))
	for _, l := range [][]PresenceEntry{a, b} {
		for _, e := range l {
			if len(e.Metas) == 0 {
				continue
			}
			if i, ok := byKey[e.Key]; ok {
				out[i].Metas = append(out[i].Metas, e.Metas...)
				continue
			}
			byKey[e.Key] = len(out)
			out = append(out, PresenceEntry{Key: e.Key, Metas: slices.Clone(e.Metas)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// list is List as JSON values, what a presence field holds: built once per
// change of the topic and shared by every render of it, which only reads
// it. With other processes' members it is built for each render, as they
// change apart from this process.
func (p *Presence) list(topic string) []any {
	p.mu.Lock()
	if out, ok := p.lists[topic]; ok {
		p.mu.Unlock()
		return out
	}
	cache, gen := p.others == nil, p.gen
	p.mu.Unlock()
	l := p.List(topic)
	out := make([]any, len(l))
	for i, e := range l {
		out[i] = map[string]any{"key": e.Key, "metas": e.Metas}
	}
	if cache {
		p.mu.Lock()
		if p.others == nil && p.gen == gen {
			if p.lists == nil {
				p.lists = map[string][]any{}
			}
			p.lists[topic] = out
		}
		p.mu.Unlock()
	}
	return out
}

// set makes ref's membership of topic t (nil: none), publishing the diff.
func (p *Presence) set(ctx context.Context, topic, ref string, t *Track) {
	if p == nil {
		return
	}
	diff := PresenceDiff{Joins: map[string]PresenceMetas{}, Leaves: map[string]PresenceMetas{}}
	p.mu.Lock()
	delete(p.lists, topic)
	p.gen++
	byKey := p.topics[topic]
	for k, ms := range byKey {
		i := slices.IndexFunc(ms, func(m member) bool { return m.ref == ref })
		if i < 0 {
			continue
		}
		if t != nil && k == t.Key && jsonSame(ms[i].meta, t.Meta) {
			p.mu.Unlock()
			return // no change
		}
		diff.Leaves[k] = PresenceMetas{Metas: []any{ms[i].meta}}
		ms = slices.Delete(ms, i, i+1)
		if len(ms) == 0 {
			delete(byKey, k)
		} else {
			byKey[k] = ms
		}
	}
	if t != nil {
		if p.topics == nil {
			p.topics = map[string]map[string][]member{}
		}
		if byKey == nil {
			byKey = map[string][]member{}
			p.topics[topic] = byKey
		}
		byKey[t.Key] = append(byKey[t.Key], member{ref: ref, meta: t.Meta})
		diff.Joins[t.Key] = PresenceMetas{Metas: []any{t.Meta}}
	}
	if len(byKey) == 0 {
		delete(p.topics, topic)
	}
	p.mu.Unlock()
	if len(diff.Joins) == 0 && len(diff.Leaves) == 0 {
		return
	}
	if pub := p.app.Publish; pub != nil {
		pub(ctx, PresenceTopic(topic), diff)
	}
}

func jsonSame(a, b any) bool {
	eq, err := jsonEqual(a, b)
	return err == nil && eq
}

// parseTracks is a result's tracks and untracks, checked.
func (c *Component) parseTracks(track []Track, untrack []string) ([]Track, error) {
	out := make([]Track, 0, len(track))
	for i, t := range track {
		if t.Topic == "" || t.Key == "" {
			return nil, fmt.Errorf("host: %s's result tracks %d without a topic or a key", c.Name, i)
		}
		m, err := Canon(t.Meta)
		if err != nil {
			return nil, fmt.Errorf("host: %s's result tracks %s: its meta: %w", c.Name, t.Topic, err)
		}
		t.Meta = m
		out = append(out, t)
	}
	for _, u := range untrack {
		if u == "" {
			return nil, fmt.Errorf("host: %s's result untracks an empty topic", c.Name)
		}
	}
	return out, nil
}

// applyTracks changes the instance's memberships: the untracks, then the
// tracks.
func (h *HostComponent) applyTracks(ctx context.Context, track []Track, untrack []string) {
	for _, topic := range untrack {
		if _, ok := h.rr().tracks[topic]; ok {
			delete(h.rr().tracks, topic)
			h.pres.set(ctx, topic, h.session, nil)
		}
	}
	for _, t := range track {
		if h.rr().tracks == nil {
			h.rw().tracks = map[string]Track{}
		}
		h.rr().tracks[t.Topic] = t
		h.pres.set(ctx, t.Topic, h.session, &t)
	}
}

// untrackAll ends the instance's memberships.
func (h *HostComponent) untrackAll(ctx context.Context) {
	topics := make([]string, 0, len(h.rr().tracks))
	for t := range h.rr().tracks {
		topics = append(topics, t)
	}
	sort.Strings(topics)
	h.rw().tracks = nil
	for _, t := range topics {
		h.pres.set(ctx, t, h.session, nil)
	}
}

// presenceTopics are the topics whose lists the instance's presence fields
// show, by field.
func (h *HostComponent) presenceTopics() map[string]string {
	var out map[string]string
	for name, f := range h.def.State {
		if f.Kind != KindPresence {
			continue
		}
		topic := ""
		if f.Topic.Const != nil {
			topic = *f.Topic.Const
		} else if s, err := text(lookup(h.st(), f.Topic.Path)); err == nil {
			topic = s
		}
		if out == nil {
			out = map[string]string{}
		}
		out[name] = topic
	}
	return out
}

// withPresence is the state as the instance renders it: its presence
// fields holding their topics' lists.
func (h *HostComponent) withPresence(st map[string]any) map[string]any {
	topics := h.presenceTopics()
	if len(topics) == 0 {
		return st
	}
	out := make(map[string]any, len(st)+len(topics))
	for k, v := range st {
		out[k] = v
	}
	for name, topic := range topics {
		l := []any{}
		if topic != "" {
			l = h.pres.list(topic)
		}
		out[name] = l
	}
	return out
}

// liveTopics are the topics the session subscribes the instance to: its
// host's, and the presence topic of each topic it shows a list of or
// tracks on.
func (h *HostComponent) liveTopics() []string {
	out := slices.Clone(h.rr().topics)
	seen := map[string]bool{}
	add := func(t string) {
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, PresenceTopic(t))
		}
	}
	pt := h.presenceTopics()
	names := make([]string, 0, len(pt))
	for n := range pt {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		add(pt[n])
	}
	tracked := make([]string, 0, len(h.rr().tracks))
	for t := range h.rr().tracks {
		tracked = append(tracked, t)
	}
	sort.Strings(tracked)
	for _, t := range tracked {
		add(t)
	}
	return out
}

// presenceDiff is a delivery on a presence topic as the diff it carries.
func presenceDiff(msg any) (*PresenceDiff, error) {
	var b []byte
	switch m := msg.(type) {
	case PresenceDiff:
		return &m, nil
	case *PresenceDiff:
		return m, nil
	case json.RawMessage:
		b = m
	default:
		var err error
		if b, err = json.Marshal(msg); err != nil {
			return nil, err
		}
	}
	d := &PresenceDiff{}
	if err := json.Unmarshal(b, d); err != nil {
		return nil, err
	}
	return d, nil
}

// isPresenceTopic is the topic whose presence topic t is.
func isPresenceTopic(t string) (string, bool) { return strings.CutPrefix(t, presencePrefix) }
