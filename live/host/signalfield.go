package host

import (
	"fmt"
	"slices"
	"strings"
)

// Notify makes a signal call an event of the host with each value the
// browser writes, as a Go component's @ui.Notify does: on the event path a
// click takes, paced by Debounce or Throttle (milliseconds, at most one).
// The event takes the value as its one argument. A write the host makes
// calls nothing.
type Notify struct {
	Event    string `json:"event"`
	Debounce int64  `json:"debounce,omitempty"`
	Throttle int64  `json:"throttle,omitempty"`
}

// ScopePage is a signal's scope when every component of the page shares
// it by its field's name, as a package-level ui.State is: the browser's,
// never synced.
const ScopePage = "page"

// checkSignal checks a signal's settings and returns it, its From decoded.
func (c *Component) checkSignal(at, name string, f StateField) (StateField, error) {
	if f.Scope != "" && f.Scope != ScopePage {
		return f, fmt.Errorf("%s.scope: %q, not %q", at, f.Scope, ScopePage)
	}
	if strings.ContainsAny(f.Keep, "\x00") {
		return f, fmt.Errorf("%s.keep: not a key", at)
	}
	if f.Scope == ScopePage && (f.Sync || f.Notify != nil) {
		return f, fmt.Errorf("%s: a page-scoped signal is the browser's alone: it is never synced and calls no event", at)
	}
	if n := f.Notify; n != nil {
		if !isIdent(n.Event) {
			return f, fmt.Errorf("%s.notify.event: %q isn't an event's name", at, n.Event)
		}
		if !c.events[n.Event] {
			return f, fmt.Errorf("%s.notify.event: %q isn't one the component declares (events)", at, n.Event)
		}
		if n.Debounce < 0 || n.Throttle < 0 || n.Debounce > 0 && n.Throttle > 0 {
			return f, fmt.Errorf("%s.notify: debounce or throttle, one of them, in milliseconds", at)
		}
	}
	if len(f.From) == 0 {
		return f, nil
	}
	if f.Sync || f.Keep != "" || f.Shared || f.Notify != nil || f.Initial != nil || f.Scope != "" {
		return f, fmt.Errorf("%s: a derived signal (from) is computed by the browser: it takes no initial, sync, keep, shared, scope or notify", at)
	}
	x, err := decodeExpr(f.From, at+".from")
	if err != nil {
		return f, err
	}
	if err := checkDerivedExpr(x, at+".from"); err != nil {
		return f, err
	}
	f.from = x
	return f, nil
}

// checkDerivedExpr checks an expression a derived signal is: literals,
// signals and the runtime's operations, nothing of the server's.
func checkDerivedExpr(x *Expr, at string) error {
	switch {
	case x.Call != nil, x.Link != nil, x.P != nil:
		return fmt.Errorf("%s: a derived signal reads signals and literals: a state path, a link or a call is the server's", at)
	case x.Op == "can":
		return fmt.Errorf("%s: ctx.can is the server's: the browser holds no identity", at)
	case x.Op != "":
		for i := range x.Args {
			if err := checkDerivedExpr(&x.Args[i], fmt.Sprintf("%s.args[%d]", at, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// derivedReads is the signals a derived signal's expression reads.
func derivedReads(x *Expr, out *[]string) {
	if x.Sig != nil {
		*out = append(*out, x.Sig[0])
	}
	for i := range x.Args {
		derivedReads(&x.Args[i], out)
	}
}

// checkDerived checks that each derived signal reads signals the component
// declares, and none reads itself, however far round: a cycle is an error
// naming its path.
func (c *Component) checkDerived(at string) error {
	reads := map[string][]string{}
	for name, f := range c.signals {
		if f.from == nil {
			continue
		}
		var rs []string
		derivedReads(f.from, &rs)
		for _, r := range rs {
			if _, ok := c.signals[r]; !ok {
				return fmt.Errorf("%s.state.%s.from: %s isn't a signal the component declares", at, name, r)
			}
		}
		reads[name] = rs
	}
	const (
		visiting = 1
		done     = 2
	)
	mark := map[string]int{}
	var path []string
	var visit func(n string) error
	visit = func(n string) error {
		switch mark[n] {
		case done:
			return nil
		case visiting:
			i := slices.Index(path, n)
			return fmt.Errorf("%s.state.%s.from: derived signals read each other in a cycle: %s", at, n, strings.Join(append(slices.Clone(path[i:]), n), " -> "))
		}
		mark[n] = visiting
		path = append(path, n)
		for _, r := range reads[n] {
			if err := visit(r); err != nil {
				return err
			}
		}
		path = path[:len(path)-1]
		mark[n] = done
		return nil
	}
	for _, n := range slices.Sorted(mapKeys(reads)) {
		if err := visit(n); err != nil {
			return err
		}
	}
	return nil
}
