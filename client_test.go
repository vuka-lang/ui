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
		"no twin":      func() { ui.RegisterHelper(clientMoney, " ") },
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
