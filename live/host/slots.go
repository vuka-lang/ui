package host

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/vuka-lang/ui/v2"
)

// Slots (vuka-lang/vuka docs/design/host-engine.md, "Slots"): markup a
// caller writes between a component's tags, handed to the component as a
// value. A call's argument that is a slot is an expression
//
//	{"slot": {"tree": <tree>, "let": ["t", "i"]}}
//
// which evaluates to the markup with the scope it is written in: the
// component renders it with the values its let names take, and the caller's
// state, loops and events stay the caller's. A repeated slot is a list of
// objects holding the elements' props and slots. In the component's
// markup a slot is a cslot node:
//
//	{"t":"cslot", "p":["Row"], "args":[<operand>…], "fallback":<tree-or-null>}
//
// which renders the value its path reads with args bound to the let names,
// or the fallback when the caller left the slot out (null); the operation
// "has" tells whether it did.

func init() {
	nodeFields[TCSlot] = struct{ required, optional []string }{[]string{"t", "p"}, []string{"args", "fallback"}}
}

// SlotArg is a slot's markup and the names its content gives the values a
// component passes.
type SlotArg struct {
	Tree *Tree
	Let  []string
	// Act: the tree is one event binding, which a component's act node
	// renders as the attribute of the DOM event it names (act.go).
	Act bool
}

func (s *SlotArg) marshal() ([]byte, error) {
	return json.Marshal(struct {
		Slot struct {
			Tree *Tree    `json:"tree"`
			Let  []string `json:"let,omitempty"`
			Act  bool     `json:"act,omitempty"`
		} `json:"slot"`
	}{struct {
		Tree *Tree    `json:"tree"`
		Let  []string `json:"let,omitempty"`
		Act  bool     `json:"act,omitempty"`
	}{s.Tree, s.Let, s.Act}})
}

func decodeSlotArg(raw json.RawMessage, at string) (*SlotArg, error) {
	m, err := fields(raw, at, "tree", "let", "act")
	if err != nil {
		return nil, err
	}
	if m["tree"] == nil {
		return nil, fmt.Errorf("%s: a slot has a tree", at)
	}
	s := &SlotArg{}
	if s.Tree, err = decodeTree(m["tree"], at+".tree"); err != nil {
		return nil, err
	}
	if a, ok := m["act"]; ok {
		if err := json.Unmarshal(a, &s.Act); err != nil {
			return nil, fmt.Errorf("%s.act: want a bool", at)
		}
	}
	if l, ok := m["let"]; ok && !isNull(l) {
		if err := json.Unmarshal(l, &s.Let); err != nil {
			return nil, fmt.Errorf("%s.let: want a list of names", at)
		}
		for _, n := range s.Let {
			if !isIdent(n) || n == CtxName {
				return nil, fmt.Errorf("%s.let: %q isn't a name a slot's content may take", at, n)
			}
		}
	}
	return s, nil
}

// slotVal is a slot as a component holds it: the content, and the
// renderer it renders in, the caller's as of the call.
type slotVal struct {
	tree *Tree
	let  []string
	r    *renderer
	act  bool
	// self is the name a markup func bound by an assignment calls itself
	// by: its content sees the name bound to the func (a recursive func)
	self string
}

// capture is a renderer of r's scope, for content rendered later.
func (r *renderer) capture() *renderer {
	return &renderer{fwd: r.fwd, child: r.child, id: r.id, state: r.state, vars: slices.Clone(r.vars), depth: r.depth, slot: r.slot, page: r.page, sigs: r.sigs, links: r.links, ctx: r.ctx, events: r.events, cvars: r.cvars, got: r.got, fail: r.fail, of: r.of, def: r.def, host: r.host, bridge: r.bridge, streams: r.streams, uploads: r.uploads}
}

func (r *renderer) slotValue(s *SlotArg) *slotVal {
	return &slotVal{tree: s.Tree, let: s.Let, r: r.capture(), act: s.Act}
}

// slotOperand is the slot an expression names: the value of a path, as it
// is.
func (r *renderer) slotOperand(x *Expr) any {
	if x.P != nil {
		return r.path(x.P)
	}
	return nil
}

func hasSlot(v any) bool {
	s, ok := v.(*slotVal)
	return ok && s != nil
}

// render is the slot's content with its let names taking args.
func (s *slotVal) render(args []any, depth int) (*ui.Tree, error) {
	if depth > MaxCallDepth {
		return nil, &RenderError{"slot", fmt.Errorf("slots nest deeper than %d: a markup func calls itself without end at these values", MaxCallDepth)}
	}
	r := s.r.capture()
	r.depth = max(r.depth, depth)
	if s.self != "" {
		r.vars = append(r.vars, loopVar{name: s.self, item: s})
	}
	for i, n := range s.let {
		var v any
		if i < len(args) {
			v = args[i]
		}
		r.vars = append(r.vars, loopVar{name: n, item: v})
	}
	return r.tree(s.tree)
}

// cslot renders a slot of the component: what its path holds, else its
// fallback.
func (r *renderer) cslot(d *Dyn) (any, error) {
	label := "slot " + strings.Join(d.P, ".")
	if sv, ok := r.path(d.P).(*slotVal); ok && sv != nil {
		args := make([]any, len(d.Args))
		for i, o := range d.Args {
			v, err := r.operandValue(o)
			if err != nil {
				return nil, &RenderError{label, err}
			}
			args[i] = v
		}
		t, err := sv.render(args, r.depth+1)
		if err != nil {
			return nil, err
		}
		return &ui.TreeList{Items: []*ui.Tree{t}}, nil
	}
	if d.Fallback == nil {
		return &ui.TreeList{}, nil
	}
	t, err := r.tree(d.Fallback)
	if err != nil {
		return nil, err
	}
	return &ui.TreeList{Items: []*ui.Tree{t}}, nil
}

func (d *Dyn) decodeCSlot(m map[string]json.RawMessage, at string) error {
	var err error
	if d.P, err = decodePath(m["p"], at+".p"); err != nil {
		return err
	}
	if a, ok := m["args"]; ok && !isNull(a) {
		if d.Args, err = decodeOperands(a, at+".args"); err != nil {
			return err
		}
	}
	if f, ok := m["fallback"]; ok && !isNull(f) {
		if d.Fallback, err = decodeTree(f, at+".fallback"); err != nil {
			return err
		}
	}
	return nil
}

func (d *Dyn) checkCSlot(at string, tk *tokenizer, sc *scope) error {
	if d.hc.kind != stText {
		return fmt.Errorf("%s: a slot renders in text, not %s", at, tk.where())
	}
	if err := sc.check(d.P, at+".p"); err != nil {
		return err
	}
	for i, o := range d.Args {
		if err := checkOperand(o, fmt.Sprintf("%s.args[%d]", at, i), sc); err != nil {
			return err
		}
	}
	if d.Fallback != nil {
		return armBalanced(d.Fallback, at+".fallback", *tk, sc)
	}
	return nil
}

// checkSlotArgs checks the markup of the slots an argument expression
// holds, from where the call is, each with the names it takes in scope.
func checkSlotArgs(x *Expr, at string, tk tokenizer, sc *scope) error {
	if x.Slot != nil {
		if x.Slot.Act {
			var in tokenizer
			if err := in.feed("<x "); err != nil {
				return err
			}
			return armBalanced(x.Slot.Tree, at+".slot.tree", in, sc)
		}
		inner := sc
		if sc != nil && len(x.Slot.Let) > 0 {
			in := *sc
			in.loops = append(slices.Clip(sc.loops), x.Slot.Let...)
			inner = &in
		}
		return armBalanced(x.Slot.Tree, at+".slot.tree", tk, inner)
	}
	for i := range x.Args {
		if err := checkSlotArgs(&x.Args[i], fmt.Sprintf("%s.args[%d]", at, i), tk, sc); err != nil {
			return err
		}
	}
	return nil
}

// slotTrees are the trees of the slots a node's arguments hold.
func (d *Dyn) slotTrees() []*Tree {
	var out []*Tree
	var walkX func(x *Expr)
	walkX = func(x *Expr) {
		if x == nil {
			return
		}
		if x.Slot != nil {
			out = append(out, x.Slot.Tree)
		}
		for i := range x.Args {
			walkX(&x.Args[i])
		}
	}
	for _, o := range d.Bind {
		walkX(o.X)
	}
	if d.T == TLet {
		walkX(d.X)
	}
	return out
}
