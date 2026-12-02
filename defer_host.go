package ui

import (
	"context"
	"fmt"
)

// GroupLoader is a live component whose deferred groups aren't fields of
// its struct: a host component (package live/host), whose state is a JSON
// object and whose loaders run in another process. Its groups take part
// in a session as a Go component's @ui.Defer groups do — Loading and
// LoadErr read them, an Await shows them, the session starts them once the
// page joins (or when their fallbacks are seen, for a group loading when
// seen), a render's Wait holds for them — but what a load is, and what
// applying it does, is the component's.
type GroupLoader interface {
	Stateful
	// DeferGroups are its deferred groups, in order; read when it mounts.
	DeferGroups() []DeferGroup
	// StartGroup begins a load of the group: called where the component's
	// events run, it takes what the load reads (a copy of the state, as a
	// Go loader runs on a copy of its component) and returns run, which
	// loads on any goroutine. run returns apply, which gives the component
	// what it loaded and is called where its events run again; an error
	// from run or apply is the group's (LoadErr).
	StartGroup(group string) (run func(ctx context.Context) (apply func() error, err error))
}

// DeferGroup is a deferred group of a GroupLoader: its name, and whether
// it loads once its fallback is seen (ui.Defer("g").WhenSeen()) rather
// than as soon as the page joins.
type DeferGroup struct {
	Name     string
	WhenSeen bool
}

// mountHostLoads gives gl, mounting, the state of its deferred groups:
// none loaded.
func mountHostLoads(c Stateful, gl GroupLoader) error {
	groups := gl.DeferGroups()
	if len(groups) == 0 {
		return nil
	}
	l := liveLoads(c)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.owner, l.groups = fmt.Sprintf("%T", c), map[string]bool{}
	if o, ok := c.(interface{ DeferOwner() string }); ok {
		l.owner = o.DeferOwner()
	}
	for _, g := range groups {
		if !isIdent(g.Name) {
			return fmt.Errorf("ui: %s: deferred group %q isn't a name", l.owner, g.Name)
		}
		l.groups[groupName(g.Name)] = true
	}
	return nil
}

// startHostLoads starts the groups of gl that pick picks, not started yet.
func startHostLoads(c Stateful, gl GroupLoader, pick func(deferGroup) bool) []*DeferredLoad {
	groups := gl.DeferGroups()
	if len(groups) == 0 {
		return nil
	}
	l := liveLoads(c)
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []*DeferredLoad
	for _, hg := range groups {
		g := deferGroup{name: groupName(hg.Name), seen: hg.WhenSeen}
		if l.started[g.name] || !pick(g) {
			continue
		}
		l.started[g.name] = true
		out = append(out, &DeferredLoad{Group: g.name, l: l, g: g, owner: l.owner, run: gl.StartGroup(hg.Name), fin: make(chan struct{})})
	}
	return out
}
