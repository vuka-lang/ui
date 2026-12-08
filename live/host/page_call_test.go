package host

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

type titleHost struct{ calls []string }

func (b *titleHost) Mount(ctx context.Context, req MountRequest) (MountResult, error) {
	return MountResult{State: map[string]any{"n": float64(2)}}, nil
}
func (b *titleHost) Event(ctx context.Context, req EventRequest) (StateResult, error) {
	return StateResult{}, nil
}
func (b *titleHost) Info(ctx context.Context, req InfoRequest) (StateResult, error) {
	return StateResult{}, nil
}
func (b *titleHost) Unmount(ctx context.Context, req UnmountRequest) error { return nil }
func (b *titleHost) Call(ctx context.Context, req CallRequest) (CallResult, error) {
	b.calls = append(b.calls, req.Name)
	n := req.State["n"]
	switch req.Name {
	case "Title":
		return CallResult{Value: fmt.Sprintf("Orders (%v)", n)}, nil
	case "Crumbs":
		return CallResult{Value: []any{map[string]any{"Label": "Home", "Href": "/"}, map[string]any{"Label": "Orders"}}}, nil
	}
	return CallResult{}, fmt.Errorf("no method %s", req.Name)
}

const pageCallManifest = `{"v":0,"name":"app",
"routes":[{"path":"/","component":"Orders"}],
"components":[{"name":"Orders","ir":{"s":["<p>","</p>"],"d":[{"t":"v","p":["n"],"esc":"text"}]},"state":{"n":{"kind":"int"}},"events":[],"title_call":true,"crumbs_call":true}]}`

// A page whose Title and Crumbs are the host's methods has them after its
// mount and after each call that changes its state.
func TestPageTitleAndCrumbsAreTheHostsMethods(t *testing.T) {
	m, err := DecodeManifest([]byte(pageCallManifest))
	if err != nil {
		t.Fatal(err)
	}
	b := &titleHost{}
	h := New(m.Components[0], b)
	if err := h.mount(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := h.pageValue().(map[string]any)
	if p["title"] != "Orders (2)" {
		t.Fatalf("title %v", p["title"])
	}
	cs := p["crumbs"].([]any)
	if len(cs) != 2 || cs[0].(map[string]any)["Label"] != "Home" || cs[1].(map[string]any)["Href"] != "" {
		t.Fatalf("crumbs %v", cs)
	}
	h.state["n"] = float64(5)
	if err := h.refreshPage(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := h.pageValue().(map[string]any)["title"]; got != "Orders (5)" {
		t.Fatalf("a title follows the state: %v", got)
	}
}

func TestPageCallExcludesTheTexts(t *testing.T) {
	bad := strings.Replace(pageCallManifest, `"title_call":true`, `"title_call":true,"title":{"lit":"x"}`, 1)
	if _, err := DecodeManifest([]byte(bad)); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("%v", err)
	}
}

// The first <title> and a navigation's reply take the host's Title before
// the page mounts, with the URL's fields bound and the rest of the state
// empty, as a Go page's Title runs.
func TestPageInfoWithCallsTheHostBeforeMount(t *testing.T) {
	m, err := DecodeManifest([]byte(pageCallManifest))
	if err != nil {
		t.Fatal(err)
	}
	b := &titleHost{}
	title, crumbs := m.Components[0].PageInfoWith(context.Background(), b)
	if title != "Orders (<nil>)" || len(crumbs) != 2 || crumbs[0].Label != "Home" {
		t.Fatalf("%q %v", title, crumbs)
	}
	if strings.Join(b.calls, ",") != "Title,Crumbs" {
		t.Fatalf("calls %v", b.calls)
	}
	if title, _ := m.Components[0].PageInfoWith(context.Background(), nil); title != "" {
		t.Fatalf("a host taking no call has no title: %q", title)
	}
}
