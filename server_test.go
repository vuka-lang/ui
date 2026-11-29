package ui

import (
	"context"
	"errors"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

type renameInput struct {
	Name string `form:"name"`
	Note string `form:"note"`
}

var renamed []string

func serverRename(ctx context.Context, id int, in renameInput) (string, error) {
	if in.Name == "" {
		return "", errors.New("no name")
	}
	renamed = append(renamed, in.Name)
	return in.Name + "#" + strconv.Itoa(id), nil
}

func serverLike(id int, on bool) error {
	renamed = append(renamed, "like "+strconv.Itoa(id)+" "+map[bool]string{true: "on", false: "off"}[on])
	return nil
}

func init() {
	RegisterServer(serverRename, "id", "in")
	RegisterServer(serverLike, "id", "on")
}

func TestServerPush(t *testing.T) {
	ctx := t.Context()
	j, err := EncodeJS(ctx, JS.Push(serverLike, 3, This.Checked()))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(j); !strings.Contains(s, `"m":"`) || !strings.Contains(s, `"sv":["id","on"]`) || !strings.Contains(s, `"args":[3,`) {
		t.Errorf("a server push: %s", s)
	}
	j, err = EncodeJS(ctx, JS.Push(serverRename, 4))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(j); !strings.Contains(s, `"sv":["id"]`) || !strings.Contains(s, `"form":true`) || !strings.Contains(s, `"result":true`) {
		t.Errorf("a server push whose struct the form fills: %s", s)
	}
	if _, err := EncodeJS(ctx, JS.Push(serverLike, 3, true, Read())); err == nil {
		t.Error("a server push as a read")
	}
}

func TestServerCall(t *testing.T) {
	ctx := t.Context()
	action, err := String(ctx, ServerAction(serverRename))
	if err != nil {
		t.Fatal(err)
	}
	form, err := String(ctx, HTML(`<form method="post" action={a}></form>`, ServerAction(serverRename)))
	if err != nil || form != `<form method="post" action="`+action+`"></form>` {
		t.Errorf("in a form: %s, %v", form, err)
	}
	q, _ := url.ParseQuery(strings.TrimPrefix(action, "?"))
	ref := q.Get(ServerField)
	if !IsServerRef(ref) || IsServerRef("nope.x") {
		t.Fatalf("IsServerRef(%q)", ref)
	}
	renamed = nil
	c, err := ParseServerCall(ctx, ref, url.Values{"id": {"5"}, "name": {"Ann"}, "_vk_csrf": {"t"}})
	if err != nil {
		t.Fatal(err)
	}
	if !c.Server() || c.Receiver() != nil {
		t.Error("a server call has a receiver")
	}
	res, err := c.Call(ctx, reflect.Value{})
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := res.(map[string]any); m["value"] != "Ann#5" {
		t.Errorf("reply %v", res)
	}
	c, _ = ParseServerCall(ctx, ref, url.Values{})
	if _, err := c.Call(ctx, reflect.Value{}); err == nil || err.Error() != "no name" {
		t.Errorf("missing inputs are zero: %v", err)
	}
	if _, err := ParseServerCall(ctx, ref+"x", url.Values{}); !errors.Is(err, ErrPushRef) {
		t.Errorf("a forged ref: %v", err)
	}
	if _, err := ParsePushCall(ctx, ref, "[5]", ""); !errors.Is(err, ErrPushRef) {
		t.Errorf("a server ref read as a push's: %v", err)
	}
	if _, err := String(ctx, ServerAction(func() {})); err == nil {
		t.Error("ServerAction of a function that isn't a server function")
	}
}

func TestRegisterServerRefuses(t *testing.T) {
	for name, f := range map[string]func(){
		"a closure":   func() { RegisterServer(func(int) error { return nil }, "x") },
		"a slice":     func() { RegisterServer(serverSlice, "ids") },
		"wrong names": func() { RegisterServer(serverLike, "id") },
		"not a func":  func() { RegisterServer(3) },
		"two structs": func() { RegisterServer(serverTwo, "a", "b") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
}

func serverSlice(ids []int) error                  { return nil }
func serverTwo(a renameInput, b renameInput) error { return nil }
