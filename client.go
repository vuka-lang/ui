package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Client marks a .vuka.html component client-rendered (vuka's
// docs/rfc/client-components.md): its markup reads only its props (its
// exported fields), its states and registered helpers, and the browser
// renders what reads them again when one changes, with no round trip.
//
//	@ui.Client
//	type Totals struct {
//		Count int
//		Price int
//		open  ui.State[bool]
//	}
//	<p title={Name + "!"}>{Count * Price}</p>
//
// The compiler lowers the markup twice: the Go render, which paints the
// page first, and a program — an expression over the props, states and
// helpers for each of the markup's spots, as data the runtime evaluates,
// never JavaScript. The page loads the program by its hash from
// /_vuka/p/, as it loads the runtime's other files. The compiler refuses a
// spot reading anything else (a method, a function that isn't a helper, a
// local), naming the ladder: register a helper, move it behind a prop or a
// push, or drop @ui.Client.
type Client struct{}

// Helper is a registered helper: a pure function a client component's
// markup calls, its Go body the server render's and its twin in
// JavaScript the browser's.
type Helper struct{ name string }

// Name is the helper's name, the function's as the runtime spells it
// (example.com/app/money.Format): how a program calls it.
func (h Helper) Name() string { return h.name }

// RegisterHelper registers fn, a package-level function, as a helper a
// client component's markup may call; js is its twin, a JavaScript
// function expression taking the arguments as JSON gives them and
// returning what fn returns as JSON writes it. A twin keeps to plain
// JavaScript and computes what fn does for every input — the tests run
// both and compare.
//
//	func Money(cents int) string { return fmt.Sprintf("$%d.%02d", cents/100, cents%100) }
//
//	var _ = ui.RegisterHelper(Money, `(c) => "$" + Math.trunc(c / 100) + "." + String(c % 100).padStart(2, "0")`)
//
// The compiler finds the registration in fn's package, so a client
// component may call fn; elsewhere fn is plain Go. The browser loads the
// twins from /_vuka/h/.
func RegisterHelper(fn any, js string) Helper {
	v := reflect.ValueOf(fn)
	if v.Kind() != reflect.Func || v.IsNil() {
		panic(fmt.Sprintf("ui: RegisterHelper takes a function, not %T", fn))
	}
	if v.Type().NumOut() != 1 {
		panic("ui: RegisterHelper: a helper returns one value")
	}
	name := runtime.FuncForPC(v.Pointer()).Name()
	if last := name[strings.LastIndexByte(name, '/')+1:]; strings.Contains(last, ".func") || strings.HasSuffix(name, "-fm") || strings.Count(last, ".") != 1 {
		panic("ui: RegisterHelper takes a package-level function, not " + name)
	}
	if strings.TrimSpace(js) == "" {
		panic("ui: RegisterHelper: " + name + " has no JavaScript twin")
	}
	helpersMu.Lock()
	defer helpersMu.Unlock()
	if old, ok := helpers[name]; ok && old != js {
		panic("ui: RegisterHelper: " + name + " is registered twice, with different twins")
	}
	helpers[name] = js
	helperJS, helperTag = nil, ""
	return Helper{name}
}

var (
	helpersMu sync.Mutex
	helpers   = map[string]string{} // name → twin
	helperJS  []byte                // the twins' script, built on first ask
	helperTag string
)

// ClientHelpers is the script registering every helper's twin, served at
// /_vuka/h/<tag>.js, and its tag: package web serves it.
func ClientHelpers() (tag string, js []byte) {
	helpersMu.Lock()
	defer helpersMu.Unlock()
	if helperJS == nil {
		names := make([]string, 0, len(helpers))
		for n := range helpers {
			names = append(names, n)
		}
		sort.Strings(names)
		var b bytes.Buffer
		for _, n := range names {
			q, _ := json.Marshal(n)
			fmt.Fprintf(&b, "vuka.helper(%s, %s);\n", q, strings.TrimSpace(helpers[n]))
		}
		helperJS = b.Bytes()
		sum := sha256.Sum256(helperJS)
		helperTag = base64.RawURLEncoding.EncodeToString(sum[:6])
	}
	return helperTag, helperJS
}

// clientProgram is a client component's program, as the compiler wrote it:
// its text, served by its hash, and the inputs a mount gives it — the props
// by their JSON names, the states by name, in the order the mount's values
// come.
type clientProgram struct {
	src     []byte
	hash    string
	props   []string
	states  []string
	helpers bool
	kctx    []clientSlotCtx // where each of the mount's server values goes (clientframe.go)
}

// clientDoc is a program's text as it is read here; its slots (s) and
// their expressions are the browser's.
type clientDoc struct {
	V  int               `json:"v"`
	P  []string          `json:"p"`
	St []string          `json:"st"`
	H  []string          `json:"h"`
	S  []json.RawMessage `json:"s"`
}

// ClientVersion is the program encoding the compiler writes and the runtime
// reads.
const ClientVersion = 1

var (
	programsMu sync.RWMutex
	programs   = map[string]*clientProgram{}
)

// registerProgram registers a program the compiler wrote, served at
// /_vuka/p/<hash>.json: its frames' templates (clientframe.go) compiled
// from the sources of their markup, tmpls.
func registerProgram(src string, tmpls []string) *clientProgram {
	var d clientDoc
	if err := json.Unmarshal([]byte(src), &d); err != nil {
		panic("ui: a client program the compiler wrote doesn't parse: " + err.Error())
	}
	if d.V != ClientVersion {
		panic(fmt.Sprintf("ui: a client program of version %d; this ui reads version %d: build with the vuka of this ui's set", d.V, ClientVersion))
	}
	p := &clientProgram{props: d.P, states: d.St, helpers: len(d.H) > 0}
	served := []byte(src)
	if len(tmpls) > 0 {
		s, err := p.compileFrames(d.S, tmpls)
		if err != nil {
			panic("ui: a client program's frame: " + err.Error())
		}
		d.S = s
		if served, err = json.Marshal(d); err != nil {
			panic("ui: a client program: " + err.Error())
		}
	}
	sum := sha256.Sum256(served)
	p.src, p.hash = served, base64.RawURLEncoding.EncodeToString(sum[:9])
	programsMu.Lock()
	defer programsMu.Unlock()
	if old := programs[p.hash]; old != nil {
		return old
	}
	programs[p.hash] = p
	return p
}

// ClientProgram is the program registered under hash, as served at
// /_vuka/p/<hash>.json: package web serves it.
func ClientProgram(hash string) ([]byte, bool) {
	programsMu.RLock()
	defer programsMu.RUnlock()
	p := programs[hash]
	if p == nil {
		return nil, false
	}
	return p.src, true
}

// clientMount is a client component's mount attribute, data-vk-c on its
// root: the program's hash, the helpers' tag when it calls any, and its
// inputs — each prop's value, each state's reference.
type clientMount struct {
	p    *clientProgram
	vals []any
}

func (m clientMount) Render(ctx context.Context, w io.Writer) error {
	p := m.p
	if len(m.vals) != len(p.props)+len(p.states)+len(p.kctx) {
		return fmt.Errorf("ui: a client program takes %d props, %d states and %d server values; its mount gave %d values", len(p.props), len(p.states), len(p.kctx), len(m.vals))
	}
	if pr, ok := liveHost(ctx).(*pageProbe); ok {
		pr.info.JS = true
	}
	out := map[string]any{"c": p.hash}
	if p.helpers {
		out["h"], _ = ClientHelpers()
	}
	if len(p.props) > 0 {
		props := make(map[string]any, len(p.props))
		for i, k := range p.props {
			props[k] = propValue(reflect.ValueOf(m.vals[i]), false)
		}
		out["p"] = props
	}
	if len(p.states) > 0 {
		sts := make(map[string]any, len(p.states))
		for i, k := range p.states {
			s, ok := m.vals[len(p.props)+i].(AnyState)
			if !ok {
				return fmt.Errorf("ui: a client program's state %s is a %T", k, m.vals[len(p.props)+i])
			}
			r, err := s.stateOf().ref(ctx, nil)
			if err != nil {
				return err
			}
			sts[k] = r
		}
		out["st"] = sts
	}
	if len(p.kctx) > 0 {
		ks := make([]string, len(p.kctx))
		for i := range ks {
			k, err := p.mountValue(ctx, i, m.vals[len(p.props)+len(p.states)+i])
			if err != nil {
				return err
			}
			ks[i] = k
		}
		out["k"] = ks
	}
	b, err := marshal(out)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// spotExprs are the expressions of a client component's spots: slot i's
// binding names slot i of its mount's program.
var spotExprs sync.Map // int → string

func spotExpr(slot int) string {
	if x, ok := spotExprs.Load(slot); ok {
		return x.(string)
	}
	x, _ := spotExprs.LoadOrStore(slot, `{"c":`+strconv.Itoa(slot)+`}`)
	return x.(string)
}

// spot is v as slot slot of a client component's program: rendered as v,
// and evaluated by the browser as the slot's expression.
func (State[T]) spot(slot int, v any) any {
	x, _ := v.(T)
	return newDerived(x, spotExpr(slot))
}
