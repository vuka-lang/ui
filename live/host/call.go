package host

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// A call expression runs a function of the host's code where a template
// renders: {"call":"app/money.Format","args":[<expr>…]} is the function's
// result as data, and "then" steps into it, a method called or a field read
// on the value the function returned:
//
//	{"call":"app/money.New","args":[{"p":["fee"]}],"then":[{"method":"Format","args":[{"lit":"TZS"}]}]}
//
// What the names mean is the host's (a Go app names its imported
// packages' functions by import path and name). The engine asks once per
// name, arguments and steps in a render, and a host taking no call fails
// the render naming the function. A result is data: what encoding/json
// makes of the value, read back as JSON.

// CallBridge is a bridge whose host runs functions by name.
type CallBridge interface {
	HostBridge
	// Call runs the function Name with Args and the steps over its
	// result, returning the final value as data.
	Call(ctx context.Context, req CallRequest) (CallResult, error)
}

// CallRequest is call's params.
type CallRequest struct {
	// Self marks a method of the component whose template makes the call:
	// Name is the method, Component the component and State its state (a
	// stateless component's: its props), which the host reads the
	// receiver from.
	Self      bool           `json:"self,omitempty"`
	Component string         `json:"component,omitempty"`
	State     map[string]any `json:"state,omitempty"`
	Name      string         `json:"name"`
	Args      []any          `json:"args,omitempty"`
	Then      []CallStep     `json:"then,omitempty"`
	Visitor   *Visitor       `json:"visitor,omitempty"`
}

// CallStep is one step over a call's result: a method called with Args, or,
// with Field set, a field read.
type CallStep struct {
	Name  string `json:"name"`
	Field bool   `json:"field,omitempty"`
	Args  []any  `json:"args,omitempty"`
}

// CallResult is call's result.
type CallResult struct {
	Value any `json:"value"`
}

// CallExpr is a call expression.
type CallExpr struct {
	// Self is a method of the template's own component, On the component
	// that declares it ("": the one rendering).
	Self bool
	On   string
	Name string
	Args []Expr
	Then []CallExprStep
}

// CallExprStep is a step of a call expression, its arguments expressions.
type CallExprStep struct {
	Name  string
	Field bool
	Args  []Expr
}

func (c *CallExpr) marshal() ([]byte, error) {
	type step struct {
		Method string `json:"method,omitempty"`
		Field  string `json:"field,omitempty"`
		Args   []Expr `json:"args,omitempty"`
	}
	v := struct {
		Call string `json:"call"`
		Self bool   `json:"self,omitempty"`
		On   string `json:"on,omitempty"`
		Args []Expr `json:"args"`
		Then []step `json:"then,omitempty"`
	}{Call: c.Name, Self: c.Self, On: c.On, Args: c.Args}
	if v.Args == nil {
		v.Args = []Expr{}
	}
	for _, s := range c.Then {
		st := step{Args: s.Args}
		if s.Field {
			st.Field = s.Name
		} else {
			st.Method = s.Name
		}
		v.Then = append(v.Then, st)
	}
	return json.Marshal(v)
}

func decodeExprList(raw json.RawMessage, at string) ([]Expr, error) {
	if len(raw) == 0 || isNull(raw) {
		return nil, nil
	}
	var args []json.RawMessage
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, fmt.Errorf("%s: want a list of expressions", at)
	}
	var out []Expr
	for i, a := range args {
		x, err := decodeExpr(a, fmt.Sprintf("%s[%d]", at, i))
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, nil
}

// decodeCall decodes a call expression, m its members.
func decodeCall(m map[string]json.RawMessage, at string) (*CallExpr, error) {
	for k := range m {
		if k != "call" && k != "args" && k != "then" && k != "self" && k != "on" {
			return nil, fmt.Errorf("%s: a call is {\"call\", \"self\", \"on\", \"args\", \"then\"}, not %q", at, k)
		}
	}
	c := &CallExpr{}
	if err := json.Unmarshal(m["call"], &c.Name); err != nil || strings.TrimSpace(c.Name) == "" {
		return nil, fmt.Errorf("%s.call: a function's name, not %s", at, short(m["call"]))
	}
	var err error
	if raw, ok := m["self"]; ok {
		if err := json.Unmarshal(raw, &c.Self); err != nil {
			return nil, fmt.Errorf("%s.self: want a bool", at)
		}
	}
	if raw, ok := m["on"]; ok {
		if !c.Self || json.Unmarshal(raw, &c.On) != nil {
			return nil, fmt.Errorf("%s.on: the component of a method call, with self", at)
		}
	}
	if c.Args, err = decodeExprList(m["args"], at+".args"); err != nil {
		return nil, err
	}
	if raw, ok := m["then"]; ok && !isNull(raw) {
		var steps []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &steps); err != nil {
			return nil, fmt.Errorf("%s.then: want a list of steps", at)
		}
		for i, sm := range steps {
			sat := fmt.Sprintf("%s.then[%d]", at, i)
			var s CallExprStep
			for k := range sm {
				if k != "method" && k != "field" && k != "args" {
					return nil, fmt.Errorf("%s: a step is {\"method\"|\"field\", \"args\"}, not %q", sat, k)
				}
			}
			switch {
			case sm["method"] != nil && sm["field"] == nil:
				err = json.Unmarshal(sm["method"], &s.Name)
			case sm["field"] != nil && sm["method"] == nil:
				s.Field = true
				err = json.Unmarshal(sm["field"], &s.Name)
				if sm["args"] != nil {
					return nil, fmt.Errorf("%s: a field takes no args", sat)
				}
			default:
				return nil, fmt.Errorf("%s: a step has a method or a field", sat)
			}
			if err != nil || s.Name == "" {
				return nil, fmt.Errorf("%s: a name, a string", sat)
			}
			if s.Args, err = decodeExprList(sm["args"], sat+".args"); err != nil {
				return nil, err
			}
			c.Then = append(c.Then, s)
		}
	}
	return c, nil
}

// checkCall checks a call's expressions, all the server's.
func checkCall(c *CallExpr, at string, sc *scope) error {
	for i := range c.Args {
		if err := checkServerExpr(&c.Args[i], fmt.Sprintf("%s.args[%d]", at, i), sc); err != nil {
			return err
		}
	}
	for i, s := range c.Then {
		for j := range s.Args {
			if err := checkServerExpr(&s.Args[j], fmt.Sprintf("%s.then[%d].args[%d]", at, i, j), sc); err != nil {
				return err
			}
		}
	}
	return nil
}

// call is a call expression's value for the render: the host's answer, kept
// for the render. A cached page rendering one is kept per visitor: the
// function is the host's, and may read anything.
func (r *renderer) hostCall(c *CallExpr) (any, error) {
	req := CallRequest{Name: c.Name}
	if c.Self {
		req.Self, req.Component, req.State = true, c.On, r.state
		if req.Component == "" && r.def != nil {
			req.Component = r.def.Name
		}
		if req.Component == "" {
			return nil, &EvalError{c.Name, "a method of the component rendering, and no component is"}
		}
	}
	var err error
	if req.Args, err = r.values(c.Args); err != nil {
		return nil, err
	}
	for _, s := range c.Then {
		st := CallStep{Name: s.Name, Field: s.Field}
		if st.Args, err = r.values(s.Args); err != nil {
			return nil, err
		}
		req.Then = append(req.Then, st)
	}
	if r.ctx == nil {
		return nil, &EvalError{c.Name, "a call runs in a render of a request"}
	}
	cb, ok := r.bridge.(CallBridge)
	if !ok {
		return nil, &EvalError{c.Name, "the host takes no call: its functions are the host's own"}
	}
	enc, err := json.Marshal(req)
	if err != nil {
		return nil, &EvalError{c.Name, "the arguments don't encode: " + err.Error()}
	}
	key := "call\x00" + string(enc)
	if got, ok := r.got[key]; ok {
		return got, nil
	}
	ui.ReadPersonal(r.ctx)
	res, err := cb.Call(r.ctx, req)
	if err != nil {
		return nil, &EvalError{c.Name, err.Error()}
	}
	v, err := Canon(res.Value)
	if err != nil {
		return nil, &EvalError{c.Name, "the result isn't data: " + err.Error()}
	}
	if r.got == nil {
		r.got = map[string]any{}
	}
	r.got[key] = v
	return v, nil
}

func (r *renderer) values(xs []Expr) ([]any, error) {
	out := make([]any, len(xs))
	for i := range xs {
		v, err := r.value(&xs[i])
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}
