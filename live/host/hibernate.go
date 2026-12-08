package host

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/vuka-lang/ui/v2/live"
)

var _ live.Hibernator = (*HostComponent)(nil)

// hibernated is what a host component writes when its page is put to sleep
// (live.Hibernator): its state is JSON already, the host holding none.
type hibernated struct {
	Session string            `json:"s"`
	State   map[string]any    `json:"v"`
	Seen    map[string]string `json:"u"`
	Path    []string          `json:"p"`
	Topics  []string          `json:"t,omitempty"`
	Live    []string          `json:"l,omitempty"`
}

// keepsEngineState reports whether the component holds state the engine owns,
// beyond the JSON a host returned: stream rows, presence, upload files, a
// form's fields. Such a page stays awake.
func (h *HostComponent) keepsEngineState() bool {
	if h.def == nil || !h.mounted || h.urlErr != nil || h.fillErr != nil {
		return true
	}
	for _, f := range h.def.State {
		switch f.Kind {
		case KindStream, KindPresence, KindUpload, KindForm:
			return true
		}
	}
	return len(h.forms) > 0 || h.fb != nil || len(h.hforms) > 0 || len(h.tracks) > 0 || h.pushed != nil || h.newTopics
}

// HibernateState writes the component's state, false when the engine holds
// some of it. The host stays told the instance exists; if its page ends asleep
// the end it returns tells the host the instance is gone, as Unmount does.
func (h *HostComponent) HibernateState() ([]byte, func(), bool) {
	if h.keepsEngineState() {
		return nil, nil, false
	}
	rec := hibernated{Session: h.session, State: h.state, Seen: h.seen, Topics: h.topics, Live: h.live}
	if h.path != nil {
		rec.Path = []string{}
	}
	for f := range h.path {
		rec.Path = append(rec.Path, f)
	}
	slices.Sort(rec.Path)
	b, err := json.Marshal(rec)
	bridge, req := h.bridge, UnmountRequest{Component: h.def.Name, Session: h.session}
	return b, func() { bridge.Unmount(context.Background(), req) }, err == nil
}

// WakeState gives a copy of the component, made from its tag's props, the
// state HibernateState wrote.
func (h *HostComponent) WakeState(state []byte) error {
	var rec hibernated
	if err := json.Unmarshal(state, &rec); err != nil {
		return err
	}
	h.session, h.state, h.seen = rec.Session, rec.State, rec.Seen
	h.topics, h.live = rec.Topics, rec.Live
	h.path = nil
	if rec.Path != nil {
		h.path = make(map[string]bool, len(rec.Path))
		for _, f := range rec.Path {
			h.path[f] = true
		}
	}
	h.mounted = true
	h.newStreams()
	return nil
}
