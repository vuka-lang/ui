package ui_test

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/uigen"
)

type clientRow struct {
	Name  string `json:"name"`
	Count int    `json:"count,omitempty"`
}

// clientTotals is what the compiler writes for a @ui.Client component.
type clientTotals struct {
	Total int
	Row   clientRow
	open  ui.State[bool]
}

var clientTotalsProgram = uigen.ClientProgram(`{"v":1,"p":["Total","Row"],"st":["open"],"s":[["x",["*",["p","Total"],2]],["x",["!",["st","open"]]],["x",[".",["p","Row"],"name",""]]]}`)

func (t *clientTotals) View() ui.Node {
	uigen.States(t)
	return ui.HTML(`<div data-vk-c={uigen.ClientMount(clientTotalsProgram, t.Total, t.Row, t.open)}><span>{uigen.ClientSpot(0, t.Total*2)}</span><b hidden={uigen.ClientSpot(1, !t.open.Get())} title={uigen.ClientSpot(2, t.Row.Name)}>x</b></div>`,
		uigen.ClientMount(clientTotalsProgram, t.Total, t.Row, t.open), uigen.ClientSpot(0, t.Total*2), uigen.ClientSpot(1, !t.open.Get()), uigen.ClientSpot(2, t.Row.Name))
}

func (t *clientTotals) Render(ctx context.Context, w io.Writer) error { return t.View().Render(ctx, w) }

func TestClientMount(t *testing.T) {
	out, err := ui.String(context.Background(), (&clientTotals{Total: 4, Row: clientRow{Name: "Ann"}}).View())
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`data-vk-c="([^"]*)"`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no mount: %s", out)
	}
	var mount struct {
		C  string
		H  string
		P  map[string]any
		St map[string]map[string]any
	}
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &mount); err != nil {
		t.Fatal(err)
	}
	if mount.H != "" || mount.P["Total"] != 4.0 || mount.P["Row"].(map[string]any)["name"] != "Ann" || mount.St["open"]["i"] != false || mount.St["open"]["s"] == nil {
		t.Errorf("mount: %+v", mount)
	}
	prog, ok := ui.ClientProgram(mount.C)
	if !ok || !strings.HasPrefix(string(prog), `{"v":1,`) {
		t.Errorf("program %s: %q %v", mount.C, prog, ok)
	}
	if _, ok := ui.ClientProgram("nope"); ok {
		t.Error("an unknown hash has a program")
	}
	for _, want := range []string{
		`<span><vk-t data-vk-b="{&#34;c&#34;:0}">8</vk-t></span>`,
		`<b hidden data-vk-b-hidden="{&#34;c&#34;:1}" title="Ann" data-vk-b-title="{&#34;c&#34;:2}">x</b>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in\n%s", want, out)
		}
	}
}

func clientMoney(cents int) string { return "$" + string(rune('0'+cents/100)) }

func TestRegisterHelper(t *testing.T) {
	h := ui.RegisterHelper(clientMoney, `(c) => "$" + Math.trunc(c / 100)`)
	if h.Name() != "github.com/vuka-lang/ui/v2_test.clientMoney" {
		t.Errorf("name %s", h.Name())
	}
	ui.RegisterHelper(clientMoney, `(c) => "$" + Math.trunc(c / 100)`) // the same twin again
	tag, js := ui.ClientHelpers()
	if tag == "" || !strings.Contains(string(js), `vuka.helper("github.com/vuka-lang/ui/v2_test.clientMoney", (c) => "$" + Math.trunc(c / 100));`) {
		t.Errorf("helpers %s:\n%s", tag, js)
	}
	for name, fn := range map[string]func(){
		"a closure":    func() { ui.RegisterHelper(func(int) string { return "" }, "(x) => x") },
		"empty twin":   func() { ui.RegisterHelper(clientMoney, " ") },
		"two twins":    func() { ui.RegisterHelper(clientMoney, "(c) => c", "(c) => c") },
		"another twin": func() { ui.RegisterHelper(clientMoney, "(c) => c") },
		"not a func":   func() { ui.RegisterHelper(3, "(x) => x") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			fn()
		}()
	}
}

func clientPlural(n int) string { return "" }

// TestRegisterHelperDerived: a helper without a twin is the compiler's to
// derive, into the programs calling it; the hand twins' script leaves it
// out, and a twin given after it wins.
func TestRegisterHelperDerived(t *testing.T) {
	h := ui.RegisterHelper(clientPlural)
	if h.Name() != "github.com/vuka-lang/ui/v2_test.clientPlural" {
		t.Errorf("name %s", h.Name())
	}
	ui.RegisterHelper(clientPlural)
	if _, js := ui.ClientHelpers(); strings.Contains(string(js), "clientPlural") {
		t.Errorf("a derived helper in the twins' script:\n%s", js)
	}
	ui.RegisterHelper(clientPlural, `(n) => ""`)
	if _, js := ui.ClientHelpers(); !strings.Contains(string(js), `vuka.helper("github.com/vuka-lang/ui/v2_test.clientPlural", (n) => "");`) {
		t.Errorf("the hand twin isn't served:\n%s", js)
	}
	ui.RegisterHelper(clientPlural) // derived again: the hand twin stays
	if _, js := ui.ClientHelpers(); !strings.Contains(string(js), "clientPlural") {
		t.Errorf("a registration without a twin dropped the hand twin:\n%s", js)
	}
}

// clientBoard nests clientTotals, whose props are its program's slot 1, a
// "comp" slot.
type clientBoard struct {
	N    int
	open ui.State[bool]
}

var clientBoardProgram = uigen.ClientProgram(`{"v":1,"p":["N"],"st":["open"],"s":[["x",["p","N"]],["comp",{"Total":["*",["p","N"],2],"Row":{"v":{"name":"x"}}}]]}`)

func (b *clientBoard) View() ui.Node {
	uigen.States(b)
	return ui.HTML(`<main data-vk-c={uigen.ClientMount(clientBoardProgram, b.N, b.open)}><b>{uigen.ClientSpot(0, b.N)}</b>{uigen.ClientChild(1, &clientTotals{Total: b.N * 2, Row: clientRow{Name: "x"}})}</main>`,
		uigen.ClientMount(clientBoardProgram, b.N, b.open), uigen.ClientSpot(0, b.N), uigen.ClientChild(1, &clientTotals{Total: b.N * 2, Row: clientRow{Name: "x"}}))
}

func TestClientChild(t *testing.T) {
	out, err := ui.String(context.Background(), (&clientBoard{N: 3}).View())
	if err != nil {
		t.Fatal(err)
	}
	ms := regexp.MustCompile(`data-vk-c="([^"]*)"`).FindAllStringSubmatch(out, -1)
	if len(ms) != 2 {
		t.Fatalf("mounts in %s", out)
	}
	var outer, inner map[string]any
	json.Unmarshal([]byte(html.UnescapeString(ms[0][1])), &outer)
	json.Unmarshal([]byte(html.UnescapeString(ms[1][1])), &inner)
	if _, ok := outer["o"]; ok || inner["o"] != 1.0 || inner["p"].(map[string]any)["Total"] != 6.0 {
		t.Errorf("outer %v, inner %v", outer, inner)
	}
	_, err = ui.String(context.Background(), uigen.ClientChild(1, ui.HTML(`<p>plain</p>`)))
	if err == nil || !strings.Contains(err.Error(), "isn't a client component") {
		t.Errorf("a plain component nested: %v", err)
	}
}
