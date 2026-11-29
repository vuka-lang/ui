package live_test

import (
	"context"
	"io"
	"regexp"
	"slices"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/livetest"
	"github.com/vuka-lang/ui/v2/uigen"
)

// liTag is a client component liRows' rows hold (client-components.md
// §11): its program carries its own markup.
type liTag struct {
	Name string `json:"name"`
	on   ui.State[bool]
}

const liTagSrc = `<span data-vk-c={uigen.ClientMount(liTagProgram, t.Name, t.on)} hidden={uigen.ClientSpot(1, t.on.Get())}>{uigen.ClientSpot(0, t.Name)}<button onClick={uigen.Toggle(ui.JS, t.on)}>x</button></span>`

var liTagProgram = uigen.ClientProgram(`{"v":1,"p":["name"],"st":["on"],"h":[],"s":[["x",["p","name"]],["x",["st","on"]]],"r":{"tpl":0,"h":[["m"],["x",1],["x",0],["k",0]]}}`, liTagSrc)

func (t *liTag) View() ui.Node {
	uigen.States(t)
	return ui.HTML(liTagSrc, uigen.ClientMount(liTagProgram, t.Name, t.on), uigen.ClientSpot(1, t.on.Get()), uigen.ClientSpot(0, t.Name), uigen.Toggle(ui.JS, t.on))
}

func (t *liTag) Render(ctx context.Context, w io.Writer) error { return t.View().Render(ctx, w) }

type liRows struct{ Tasks []clientTask }

const liRowSrc = `<li key={uigen.ClientHole(0, r.ID)} data-vk-key={uigen.ClientHole(1, r.ID)}>{uigen.ClientIn(vkScope, 1, &liTag{Name: r.Name}, r.ID)}</li>`

var liRowsProgram = uigen.ClientProgram(`{"v":1,"p":["Tasks"],"st":[],"h":[],"s":[["for",["p","Tasks"],null,"r#0",{"tpl":0,"h":[["h",[".",["l","r#0"],"id",0]],["h",[".",["l","r#0"],"id",0]],["c",1]]}],["comp",{"name":[".",["l","r#0"],"name",""]},[[".",["l","r#0"],"id",0]]]],"lk":{"Tasks":["id"]}}`, liRowSrc)

func (l *liRows) View() ui.Node {
	scope := uigen.ClientScope()
	var lis []ui.Node
	for _, r := range l.Tasks {
		lis = append(lis, ui.HTML(liRowSrc, uigen.ClientHole(0, r.ID), uigen.ClientHole(1, r.ID), uigen.ClientIn(scope, 1, &liTag{Name: r.Name}, r.ID)))
	}
	m := uigen.ClientMount(liRowsProgram, scope, l.Tasks, uigen.ClientProto(1, &liTag{}))
	return ui.HTML(`<ul data-vk-c={m}>{uigen.ClientFrame(0, lis)}</ul>`, m, uigen.ClientFrame(0, lis))
}

func (l *liRows) Render(ctx context.Context, w io.Writer) error { return l.View().Render(ctx, w) }

type liBoard struct {
	ui.Live
	tasks []clientTask
}

func (b *liBoard) Rotate() { b.tasks = append(slices.Clone(b.tasks[1:]), b.tasks[0]) }
func (b *liBoard) Add() {
	b.tasks = slices.Insert(slices.Clone(b.tasks), 1, clientTask{ID: 100 + len(b.tasks), Name: "new"})
}

func (b *liBoard) Render() ui.Node {
	return ui.HTML(`<main><button id="rotate" onClick={b.Rotate}>r</button><button id="add" onClick={b.Add}>a</button>{x}</main>`, b.Rotate, b.Add, &liRows{Tasks: b.tasks})
}

// A live page's rows holding client components: each instance's states
// are named by its row's key, so a patch moving the rows names them alike
// and the client holds what the server renders.
func TestClientInLive(t *testing.T) {
	model := &liBoard{tasks: []clientTask{{ID: 1, Name: "a"}, {ID: 2, Name: "b"}, {ID: 3, Name: "c"}}}
	page := func(context.Context) ui.Node { return ui.Component("b", nil, &liBoard{tasks: model.tasks}) }
	s := live.NewSession(context.Background(), page)
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	key2 := regexp.MustCompile(`&#34;s&#34;:&#34;([^&]*/1/2:[^&]*)&#34;`)
	first := key2.FindStringSubmatch(c.HTML())
	if first == nil {
		t.Fatalf("row 2's state isn't named by its place: %s", c.HTML())
	}
	for _, step := range []string{"rotate", "add", "rotate"} {
		if _, err := c.Event(click(c, "#"+step)); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		map[string]func(){"rotate": model.Rotate, "add": model.Add}[step]()
		want, err := live.NewSession(context.Background(), page).Render()
		if err != nil {
			t.Fatal(err)
		}
		if c.HTML() != want {
			t.Fatalf("%s: the client holds\n%s\nthe server renders\n%s", step, c.HTML(), want)
		}
		if m := key2.FindStringSubmatch(c.HTML()); m == nil || m[1] != first[1] {
			t.Errorf("%s: row 2's state is %v, was %s", step, m, first[1])
		}
	}
}
