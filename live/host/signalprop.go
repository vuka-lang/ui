package host

import (
	"fmt"
	"slices"
	"strings"
)

// Passing signals (docs/ui/state.md "Passing State to a Child"): a call's
// argument may be the caller's signal, `{"sig": ["open"]}`, to a template
// component's param of kind "signal" or a live component's prop of kind
// "signal", and an island's prop may be one. The child's field is that
// signal, not a copy of its value: it reads the caller's key, and its
// writes (a state op in its markup, a result's signals) are the caller's.

// sigLink is a signal the child holds by a name of its own: a function
// answering its references and values from the caller's, and, once it
// reaches a component instance, the instance and field whose replica holds
// it, for the host's reads and writes.
type sigLink struct {
	ref   func(rest Path) (map[string]any, error)
	value func(rest Path) any
	owner *HostComponent
	field string
	rest  Path // inside the owner's field: a link to a member (open.panel) isn't synced
}

// linkTo is the link to the signal at path in the scope r renders in.
func (r *renderer) linkTo(path Path) *sigLink {
	if l := r.links[path[0]]; l != nil {
		sub := path[1:]
		return &sigLink{
			ref:   func(rest Path) (map[string]any, error) { return l.ref(concat(sub, rest)) },
			value: func(rest Path) any { return l.value(concat(sub, rest)) },
			owner: l.owner, field: l.field, rest: concat(l.rest, sub),
		}
	}
	l := &sigLink{
		ref:   func(rest Path) (map[string]any, error) { return r.ref(concat(path, rest)) },
		value: func(rest Path) any { return r.sigValue(concat(path, rest)) },
		owner: r.host, field: path[0], rest: path[1:],
	}
	return l
}

func concat(a, b Path) Path { return append(slices.Clone(a), b...) }

// exprKey marks a link's reference that is an expression of the caller's
// signals, read only: its value is the expression itself.
const exprKey = "$expr"

// linkOf is the link an argument o is: the caller's signal, or an
// expression of its signals, which the child reads and never writes.
func (r *renderer) linkOf(o Operand) *sigLink {
	if p, ok := sigArg(o); ok {
		return r.linkTo(p)
	}
	x := o.X
	return &sigLink{
		ref: func(rest Path) (map[string]any, error) {
			if len(rest) > 0 {
				return nil, fmt.Errorf("a path into an expression of signals: %s", strings.Join(rest, "."))
			}
			j, err := r.exprJSON(x)
			if err != nil {
				return nil, err
			}
			return map[string]any{exprKey: j}, nil
		},
		value: func(rest Path) any { return lookup(r.eval(x), rest) },
	}
}

// sigArg is an argument or a prop that is a signal read: the path, and
// whether it is a whole signal, not an expression over some.
func sigArg(o Operand) (Path, bool) {
	if o.X != nil && o.X.Sig != nil && o.X.Op == "" {
		return o.X.Sig, true
	}
	return nil, false
}

// linkedValue is the value a link's owner holds, when it has been written.
func (l *sigLink) written() (any, bool) {
	if l.owner == nil || len(l.rest) != 0 {
		return nil, false
	}
	c := l.owner.rr().sig[l.field]
	if c == nil || !c.has {
		return nil, false
	}
	return c.cur, true
}

// checkSignalArg checks the argument o a call gives a signal param or a
// prop: the caller's signal, read where the caller stands.
func checkSignalArg(o Operand, at string, sc *scope) error {
	if p, ok := sigArg(o); ok {
		return sc.signal(p, at, "")
	}
	if o.X == nil || !exprSignals(o.X) {
		return fmt.Errorf("%s: a signal param takes the caller's signal, {\"sig\": [\"open\"]}, or an expression of signals: the browser keeps them, so they are passed on, never a value", at)
	}
	return checkExpr(o.X, at, sc)
}

// stateProp is a signal, or an expression of signals, as an island's prop:
// {"$vk":"state", …}, the signal's reference (the island reads its value,
// follows writes made elsewhere and writes back), or for an expression
// {"$vk":"state","x":<expr>}, read only.
func (r *renderer) stateProp(x *Expr) (any, error) {
	if x.Sig != nil && x.Op == "" {
		m, err := r.ref(x.Sig)
		if err != nil {
			return nil, err
		}
		if e, ok := m[exprKey]; ok {
			return map[string]any{"$vk": "state", "x": e}, nil
		}
		if _, derived := m["x"]; derived {
			return map[string]any{"$vk": "state", "x": m}, nil
		}
		m["$vk"] = "state"
		return m, nil
	}
	j, err := r.exprJSON(x)
	if err != nil {
		return nil, err
	}
	return map[string]any{"$vk": "state", "x": j}, nil
}
