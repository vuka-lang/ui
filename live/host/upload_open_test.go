package host

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2"
)

func TestUploadsOpenReadsTheFileOfTheEventInFlight(t *testing.T) {
	u := NewUploads(ui.DirFileStore(t.TempDir()))
	c := &Component{Name: "Page", State: map[string]StateField{"avatar": {Kind: KindUpload}}}
	u.open("s1", c)
	up, err := u.Receive(u.ticket("s1", "avatar"), "a.txt", "text/plain", 5, strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	ref := up.Ref
	var he *Error
	if _, err := u.Open(ref); !errors.As(err, &he) || he.Code != "not_in_event" {
		t.Fatalf("Open outside an event: %v", err)
	}
	given := u.lend("s1")["avatar"]
	if len(given) != 1 {
		t.Fatalf("lend: %v", given)
	}
	rc, err := u.Open(given[0].Ref)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(b, []byte("hello")) {
		t.Fatalf("Open read %q", b)
	}
	u.settle("s1", true)
	if _, err := u.Open(given[0].Ref); !errors.As(err, &he) || he.Code != "gone" {
		t.Fatalf("a file consumed by a successful event is gone: %v", err)
	}
}

func TestUploadsOpenKeepsAFileOfAFailedEvent(t *testing.T) {
	u := NewUploads(ui.DirFileStore(t.TempDir()))
	u.open("s1", &Component{Name: "Page", State: map[string]StateField{"avatar": {Kind: KindUpload}}})
	if _, err := u.Receive(u.ticket("s1", "avatar"), "a.txt", "text/plain", 3, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
	given := u.lend("s1")["avatar"]
	rc, err := u.Open(given[0].Ref)
	if err != nil {
		t.Fatal(err)
	}
	rc.Close()
	u.settle("s1", false)
	if again := u.lend("s1")["avatar"]; len(again) != 1 {
		t.Fatalf("a failed event keeps the file: %v", again)
	}
}
