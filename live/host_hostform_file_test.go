package live_test

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

var avatarTicket = regexp.MustCompile(`name="_vk_upload\.avatar" value="([^"]+)"`)

// A file field of a host form: the browser sends the file ahead (here
// ui.Upload, as the upload route does), the form carries its reference, and
// the submit's event is given the file under a ref the host reads while the
// event runs, and never after.
func TestHostFormFile(t *testing.T) {
	f := hosttest.NewFake(hosttest.FileBehaviors())
	app, err := host.NewApp(hosttest.FileApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	f.ReadUpload = app.Uploads().Read
	c := hostClient(t, app, "/photo")
	html := c.HTML()
	mustHave(t, html, "the file control", `type="file"`, `accept="text/plain"`, `data-vk-file="avatar"`)
	m := avatarTicket.FindStringSubmatch(html)
	if m == nil {
		t.Fatalf("no ticket in %s", html)
	}

	// a submit with no file: the rule's error, the host not called
	fireForm(t, c, "submit", url.Values{"caption": {"hi"}})
	mustHave(t, c.HTML(), "no file", `There is a problem`)
	if n := len(f.CallsOf("event")); n != 0 {
		t.Fatalf("a form missing its file called the host %d times", n)
	}

	up, err := ui.Upload(context.Background(), m[1], "n.txt", "text/plain", strings.NewReader("hello world"))
	if err != nil {
		t.Fatal(err)
	}
	fireForm(t, c, "submit", url.Values{"caption": {"hi"}, "avatar": {up.Ref}})
	mustHave(t, c.HTML(), "the host read it", `n.txt=hello world (11 bytes)`)
	evs := f.CallsOf("event")
	if len(evs) != 1 {
		t.Fatalf("events %s", js(evs))
	}
	file := evs[0].Args[0].(map[string]any)["avatar"].(map[string]any)
	if file["name"] != "n.txt" || file["type"] != "text/plain; charset=utf-8" || file["size"] != float64(11) || file["ref"] == "" {
		t.Fatalf("the file the event was given: %v", file)
	}
	var he *host.Error
	if _, err := app.Uploads().Read(host.ReadUploadRequest{Ref: file["ref"].(string)}); !errors.As(err, &he) || he.Code != "gone" {
		t.Fatalf("the ref outlived its event: %v", err)
	}
}
