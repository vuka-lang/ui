package host

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/vuka-lang/ui/v2/live"
)

var _ live.Hibernator = (*HostComponent)(nil)

// SleepBridge is a bridge that keeps something for an instance between its
// calls (an instance cache): it is told the page went to sleep, which keeps
// its state in bytes, and lets it go. Unmount is not called: the instance
// still exists, and its page wakes with the state the engine wrote.
type SleepBridge interface {
	HostBridge
	Sleep(req UnmountRequest)
}

// hibernated is what a host component writes when its page is put to sleep
// (live.Hibernator): its state is JSON already, the host holding none.
type hibernated struct {
	Session string            `json:"s"`
	State   map[string]any    `json:"v"`
	Seen    map[string]string `json:"u"`
	Path    []string          `json:"p"`
	Topics  []string          `json:"t,omitempty"`
	Live    []string          `json:"l,omitempty"`
	Signals map[string]sigRec `json:"g,omitempty"` // the replicas of its synced signals (signalsync.go)
}

// sigRec is a signal's replica as it sleeps.
type sigRec struct {
	Cur   any    `json:"c"`
	Ver   uint64 `json:"v"`
	Srv   bool   `json:"s,omitempty"`
	LastN uint64 `json:"n,omitempty"`
}

// keepsEngineState reports whether the component holds state the engine owns,
// beyond the JSON a host returned: stream rows, presence, upload files, a
// form's fields. Such a page stays awake.
func (h *HostComponent) keepsEngineState() bool {
	if h.def == nil || !h.mounted || h.rr().urlErr != nil || h.rr().fillErr != nil {
		return true
	}
	for _, f := range h.def.State {
		switch f.Kind {
		case KindStream, KindPresence, KindUpload, KindForm:
			return true
		}
	}
	return len(h.rr().forms) > 0 || h.rr().fb != nil || len(h.rr().hforms) > 0 || len(h.rr().tracks) > 0 || h.rr().pushed != nil || h.rr().newTopics
}

// HibernateState writes the component's state, false when the engine holds
// some of it. The host stays told the instance exists; if its page ends asleep
// the end it returns tells the host the instance is gone, as Unmount does.
func (h *HostComponent) HibernateState() ([]byte, func(), bool) {
	if h.keepsEngineState() {
		return nil, nil, false
	}
	rec := hibernated{Session: h.session, State: h.state, Seen: h.rr().seen, Topics: h.rr().topics, Live: h.rr().live}
	for name, c := range h.rr().sig {
		if !c.has {
			continue
		}
		if rec.Signals == nil {
			rec.Signals = map[string]sigRec{}
		}
		rec.Signals[name] = sigRec{Cur: c.cur, Ver: c.ver, Srv: c.srv, LastN: c.lastN}
	}
	if h.rr().path != nil {
		rec.Path = []string{}
	}
	for f := range h.rr().path {
		rec.Path = append(rec.Path, f)
	}
	slices.Sort(rec.Path)
	b, err := json.Marshal(rec)
	bridge, req := h.bridge, UnmountRequest{Component: h.def.Name, Session: h.session}
	if err == nil {
		// what the process holds for the page beside its bytes goes: the
		// values it holds in the state table, and the host's kept instance
		h.releaseState()
		if sl, ok := bridge.(SleepBridge); ok {
			sl.Sleep(req)
		}
	}
	return b, func() { bridge.Unmount(context.Background(), req) }, err == nil
}

// WakeState gives a copy of the component, made from its tag's props, the
// state HibernateState wrote.
func (h *HostComponent) WakeState(state []byte) error {
	var rec hibernated
	if err := json.Unmarshal(state, &rec); err != nil {
		return err
	}
	h.session, h.rw().seen = rec.Session, rec.Seen
	h.setState(rec.State, false) // held in the table again, as a mount's is
	h.rev = 0                    // the host's kept instance went to sleep with the page
	if rec.Topics != nil || rec.Live != nil {
		rw := h.rw()
		rw.topics, rw.live = rec.Topics, rec.Live
	}
	h.rw().sig = nil
	for name, r := range rec.Signals {
		c := h.cell(name)
		c.cur, c.has, c.ver, c.srv, c.lastN = r.Cur, true, r.Ver, r.Srv, r.LastN
	}
	h.rw().path = nil
	if rec.Path != nil {
		h.rw().path = make(map[string]bool, len(rec.Path))
		for _, f := range rec.Path {
			h.rr().path[f] = true
		}
	}
	h.mounted = true
	h.newStreams()
	return nil
}
