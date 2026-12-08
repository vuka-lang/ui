package live_test

import (
	"context"
	"regexp"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/uigen"
)

// toggler declares a state as a field, as a .vuka file's struct does.
type toggler struct {
	ui.Live
	open ui.State[bool]
	n    int
}

func (m *toggler) Bump() { m.n++ }

func (m *toggler) Flip() { uigen.SrvSet(m.open, !m.open.Get()) }

func (m *toggler) Render() ui.Node {
	return ui.El("div", nil,
		ui.El("button", []ui.Attr{{Name: "onClick", Value: ui.On(uigen.Toggle(ui.JS, m.open))}, {Name: "aria-expanded", Value: ui.BindExpr(m.open.Get(), `{"$":0}`, m.open)}}),
		ui.El("button", []ui.Attr{{Name: "onClick", Value: ui.On(m.Bump)}}, ui.Child(m.n)),
		ui.El("button", []ui.Attr{{Name: "onClick", Value: ui.On(m.Flip)}}))
}

var verRe = regexp.MustCompile(`,&#34;ver&#34;:\d+`)

func TestHibernateStateField(t *testing.T) {
	join := func() *live.Session {
		s := live.NewSession(context.Background(), func(context.Context) ui.Node { return ui.Component("t", nil, &toggler{}) })
		if out := s.HandleJSON([]byte(`{"type":"join","v":2}`)); len(out) < 20 {
			t.Fatalf("join: %s", out)
		}
		return s
	}
	plain, slept := join(), join()
	defer plain.Close()
	for i := 0; i < 4; i++ {
		slept = sleep(t, slept)
		target := []string{"c1:0", "c1:1", "c1:1", "c1:0"}[i]
		msg := []byte(`{"type":"event","ref":` + string(rune('1'+i)) + `,"target":"` + target + `","event":"click"}`)
		a, b := plain.HandleJSON(msg), slept.HandleJSON(msg)
		a, b = verRe.ReplaceAll(a, nil), verRe.ReplaceAll(b, nil) // versions come from one counter both pages draw on
		if string(a) != string(b) {
			t.Fatalf("event %d:\nawake: %s\nslept: %s", i, a, b)
		}
	}
	slept.Close()
}
