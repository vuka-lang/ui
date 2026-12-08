package live_test

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
)

// Contact is a plain form a page holds as a field.
var idemJSON = regexp.MustCompile(`_vk_idem\\" value=\\"[^\\]*`)

type Contact struct {
	ui.FormState
	Name string `validate:"required,max=12"`
}

type contactPage struct {
	ui.Live
	form  Contact
	count int
}

func (p *contactPage) Save(ctx context.Context, f Contact) error {
	p.count++
	return nil
}

func (p *contactPage) Render() ui.Node {
	return ui.El("main", nil,
		ui.Form{For: &p.form, OnSubmit: p.Save, SubmitLabel: "Send"},
		ui.El("p", nil, ui.Child(p.count)))
}

// A page holding a quiet form sleeps, and the form answers a submit, passing
// or failing, as the form of a page that never slept does.
func TestHibernateFormField(t *testing.T) {
	join := func() *live.Session {
		s := live.NewSession(context.Background(), func(context.Context) ui.Node { return ui.Component("p", nil, &contactPage{}) })
		if out := s.HandleJSON([]byte(`{"type":"join","v":2}`)); len(out) < 20 {
			t.Fatalf("join: %s", out)
		}
		return s
	}
	plain, slept := join(), join()
	defer plain.Close()
	for i, name := range []string{"", "Ada", "far too long a name", "Bob"} {
		slept = sleep(t, slept)
		msg, _ := json.Marshal(live.ClientMessage{Type: live.EventMsg, Ref: i + 1, Event: ui.Event{
			Target: "c1:0", Type: "submit", Form: url.Values{"name": {name}}}})
		a, b := plain.HandleJSON(msg), slept.HandleJSON(msg)
		if string(idemJSON.ReplaceAll(a, nil)) != string(idemJSON.ReplaceAll(b, nil)) {
			t.Fatalf("submit %d (%q):\nawake: %s\nslept: %s", i, name, a, b)
		}
	}
	slept.Close()
}
