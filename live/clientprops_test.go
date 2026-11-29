package live_test

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live"
	"github.com/vuka-lang/ui/v2/live/livetest"
	"github.com/vuka-lang/ui/v2/uigen"
)

type clientTask struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Done bool   `json:"done,omitempty"`
}

// clientTasks is what the compiler writes for a @ui.Client component
// with a keyed list prop: its program's lk names the key.
type clientTasks struct {
	Title string
	Tasks []clientTask
}

var clientTasksProgram = uigen.ClientProgram(`{"v":1,"p":["Title","Tasks"],"lk":{"Tasks":["id"]},"s":[["x",["p","Title"]],["x",["len",["p","Tasks"]]]]}`)

func (c *clientTasks) View() ui.Node {
	var rows []ui.Node
	for _, t := range c.Tasks {
		rows = append(rows, ui.HTML(`
<li key={uigen.ClientHole(0, t.ID)} data-vk-key={uigen.ClientHole(1, t.ID)}>{uigen.ClientHole(2, t.Name)}</li>`, uigen.ClientHole(0, t.ID), uigen.ClientHole(1, t.ID), uigen.ClientHole(2, t.Name)))
	}
	return ui.HTML(`<section data-vk-c={uigen.ClientMount(clientTasksProgram, c.Title, c.Tasks)}><h2>{uigen.ClientSpot(0, c.Title)}</h2><p>{uigen.ClientSpot(1, len(c.Tasks))}</p><ul>{uigen.ClientFrame(2, rows)}</ul></section>`,
		uigen.ClientMount(clientTasksProgram, c.Title, c.Tasks), uigen.ClientSpot(0, c.Title), uigen.ClientSpot(1, len(c.Tasks)), uigen.ClientFrame(2, rows))
}

func (c *clientTasks) Render(ctx context.Context, w io.Writer) error { return c.View().Render(ctx, w) }

// board is a live parent of a client component, patching its props.
type board struct {
	ui.Live
	title string
	tasks []clientTask
}

func (b *board) Rename()  { b.title += "!" }
func (b *board) Reverse() { b.tasks = slices.Clone(b.tasks); slices.Reverse(b.tasks) }
func (b *board) Rotate()  { b.tasks = append(slices.Clone(b.tasks[1:]), b.tasks[0]) }
func (b *board) Finish() {
	b.tasks = slices.Clone(b.tasks)
	b.tasks[2].Done = true
}
func (b *board) Add() {
	b.tasks = slices.Insert(slices.Clone(b.tasks), 1, clientTask{ID: 100 + len(b.tasks), Name: "new"})
}
func (b *board) Drop() { b.tasks = slices.Delete(slices.Clone(b.tasks), 0, 2) }

func (b *board) Render() ui.Node {
	return ui.HTML(`<main><button id="rename" onClick={b.Rename}>r</button><button id="reverse" onClick={b.Reverse}>r</button><button id="rotate" onClick={b.Rotate}>r</button><button id="finish" onClick={b.Finish}>f</button><button id="add" onClick={b.Add}>a</button><button id="drop" onClick={b.Drop}>d</button>{x}</main>`,
		b.Rename, b.Reverse, b.Rotate, b.Finish, b.Add, b.Drop, &clientTasks{Title: b.title, Tasks: b.tasks})
}

// A live parent's patch of a client component's props is the props that
// changed, a keyed list as steps from its old order to its new one, never
// the mount's text again; the rows of a for frame over it move with the
// tree's own keyed steps, no row sent again; the client applying both
// holds the page the server renders.
func TestClientPropsPatch(t *testing.T) {
	var tasks []clientTask
	for i := range 8 {
		tasks = append(tasks, clientTask{ID: i + 1, Name: strings.Repeat("t", i+1)})
	}
	model := &board{title: "Tasks", tasks: tasks} // the state the page reaches, rendered afresh
	page := func(context.Context) ui.Node {
		return ui.Component("b", nil, &board{title: model.title, tasks: model.tasks})
	}
	s := live.NewSession(context.Background(), page)
	c, err := livetest.Join(s, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		button string
		want   []string // in the patch
		not    []string
	}{
		{"rename", []string{`"cp":{"Title":{"v":"Tasks!"}}`}, []string{`"Tasks":`}},
		{"rotate", []string{`"cp":{"Tasks":{"k":[-1,7,{"m":0}]}}`, `{"k":[-1,7,{"m":0}]}`}, []string{`"Title"`, `\u003cli`}},
		{"finish", []string{`"cp":{"Tasks":{"k":[2,{"u":{"done":true,"id":4,"name":"tttt"}}`}, nil},
		{"add", []string{`{"n":{"id":108,"name":"new"}}`}, nil},
		{"reverse", []string{`"k":[`, `{"m":`}, []string{`\u003cli`}},
		{"drop", []string{`"k":[`}, nil},
	} {
		m, err := c.Event(click(c, "#"+step.button))
		if err != nil {
			t.Fatalf("%s: %v", step.button, err)
		}
		raw, _ := json.Marshal(m.Trees)
		for _, w := range step.want {
			if !strings.Contains(string(raw), w) {
				t.Errorf("%s: no %s in %s", step.button, w, raw)
			}
		}
		for _, w := range step.not {
			if strings.Contains(string(raw), w) {
				t.Errorf("%s: %s in %s", step.button, w, raw)
			}
		}
		if step.button == "rotate" && strings.Count(string(raw), `{"k":[-1,7,{"m":0}]}`) != 2 {
			t.Errorf("rotate: the prop's steps and the rows' steps, each once: %s", raw)
		}
		if strings.Contains(string(raw), `data-vk-c`) {
			t.Errorf("%s: the mount sent again: %s", step.button, raw)
		}
		map[string]func(){"rename": model.Rename, "reverse": model.Reverse, "rotate": model.Rotate, "finish": model.Finish, "add": model.Add, "drop": model.Drop}[step.button]()
		want, err := live.NewSession(context.Background(), page).Render()
		if err != nil {
			t.Fatal(err)
		}
		if c.HTML() != want {
			t.Fatalf("%s: the client holds\n%s\nthe server renders\n%s", step.button, c.HTML(), want)
		}
	}
}
