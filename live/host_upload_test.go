package live_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
	"github.com/vuka-lang/ui/v2/live/livetest"
)

// Upload fields (live/host/upload.go): the engine keeps a page's files,
// shows them as the field's value, and lends them to the host's events.

// memStore is a ui.FileStore in memory, counting what it holds.
type memStore struct {
	mu    sync.Mutex
	files map[string][]byte
	n     int
}

func (m *memStore) Put(r io.Reader) (string, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.n++
	id := fmt.Sprintf("f%d", m.n)
	m.files[id] = b
	return id, nil
}

func (m *memStore) Open(id string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.files[id]
	if !ok {
		return nil, errors.New("no file " + id)
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (m *memStore) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.files, id)
	return nil
}

func (m *memStore) held() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.files)
}

func uploadApp(t *testing.T) (*host.App, *hosttest.Fake, *memStore, *livetest.Client) {
	t.Helper()
	f := hosttest.NewFake(hosttest.UploadBehaviors())
	app, err := host.NewApp(hosttest.UploadApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	f.ReadUpload = app.Uploads().Read
	st := &memStore{files: map[string][]byte{}}
	app.Uploads().UseStore(st)
	return app, f, st, hostClient(t, app, "/upload")
}

var ticketRe = regexp.MustCompile(`name="_vk_upload\.(\w+)" value="([^"]*)"`)

func tickets(t *testing.T, html string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, m := range ticketRe.FindAllStringSubmatch(html, -1) {
		out[m[1]] = m[2]
	}
	if out["avatar"] == "" || out["docs"] == "" {
		t.Fatalf("no tickets in %s", html)
	}
	return out
}

// png is a file whose first bytes say image/png, n bytes long, its bytes
// every value (a binary file).
func png(n int) []byte {
	b := make([]byte, n)
	copy(b, "\x89PNG\r\n\x1a\n")
	for i := 8; i < n; i++ {
		b[i] = byte(i * 7)
	}
	return b
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:4])
}

// uploadsChanged renders the page as the engine's notice of a change does.
func uploadsChanged(t *testing.T, c *livetest.Client, f *hosttest.Fake) {
	t.Helper()
	if err := c.Info(host.UploadTopic(f.CallsOf("mount")[0].Session), nil); err != nil {
		t.Fatal(err)
	}
}

func TestHostUploadControl(t *testing.T) {
	_, f, _, c := uploadApp(t)
	html := c.HTML()
	tk := tickets(t, html)
	want := `<div class="vk-file photo" data-vk-file="avatar"><input type="hidden" name="avatar" value="">` +
		`<input type="hidden" name="_vk_upload.avatar" value="` + tk["avatar"] + `">` +
		`<input type="hidden" name="_vk_file_err.avatar" value="">` +
		`<input type="file" class="vk-file__input" name="_vk_file.avatar" accept="image/*">` +
		`<progress class="vk-file__progress" max="100" hidden></progress></div>`
	if !strings.Contains(html, want) {
		t.Fatalf("the avatar's control\nwant %s\nin   %s", want, html)
	}
	if !strings.Contains(html, `name="_vk_file.docs">`) {
		t.Fatalf("the docs' control: %s", html)
	}
	// the host's state has no upload field: the engine's alone
	if m := f.CallsOf("mount"); len(m) != 1 || js(m[0].State) != `{}` {
		t.Fatalf("mount: %+v", m)
	}
}

// A file stored: shown as the field's entry; the host hears nothing until
// an event, which lists it, reads it in chunks, and consumes it.
func TestHostUploadConsumed(t *testing.T) {
	app, f, st, c := uploadApp(t)
	tk := tickets(t, c.HTML())
	ups := app.Uploads()

	avatar := png(1500)
	up, err := ups.Receive(tk["avatar"], `C:\photos\me.png`, "image/png", int64(len(avatar)), bytes.NewReader(avatar))
	if err != nil || up.Name != "me.png" || up.Size != 1500 || up.Ref == "" {
		t.Fatalf("Receive: %+v %v", up, err)
	}
	doc := []byte("plain words\n")
	if _, err := ups.Receive(tk["docs"], "a.txt", "text/plain", -1, bytes.NewReader(doc)); err != nil {
		t.Fatal(err)
	}
	uploadsChanged(t, c, f)
	if h := c.HTML(); !strings.Contains(h, `<ul class="avatar"><li>me.png 100% done</li></ul>`) || !strings.Contains(h, `<ul class="docs"><li>a.txt</li></ul>`) {
		t.Fatalf("the entries: %s", h)
	}
	if n := len(f.CallsOf("event")); n != 0 {
		t.Fatalf("the host heard %d events", n)
	}

	// an event that reads nothing: the files listed, kept
	if err := c.Click(".note"); err != nil {
		t.Fatal(err)
	}
	ev := f.CallsOf("event")[0]
	if len(ev.Uploads["avatar"]) != 1 || ev.Uploads["avatar"][0].Name != "me.png" || ev.Uploads["avatar"][0].Size != 1500 ||
		ev.Uploads["avatar"][0].Type != "image/png" || len(ev.Uploads["docs"]) != 1 || ev.Uploads["docs"][0].Type != "text/plain; charset=utf-8" {
		t.Fatalf("Note's uploads: %+v", ev.Uploads)
	}
	if !strings.Contains(c.HTML(), `<li>me.png 100% done</li>`) || st.held() != 2 {
		t.Fatalf("after Note: %d held, %s", st.held(), c.HTML())
	}
	// outside an event its ref reads nothing
	if _, err := ups.Read(host.ReadUploadRequest{Ref: ev.Uploads["avatar"][0].Ref}); !hostCode(err, "not_in_event") {
		t.Fatalf("a read outside the event: %v", err)
	}

	// an event reading a file and failing keeps it, as a Go form failing
	// on another field keeps its file
	if err := c.Click(".fail"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.HTML(), `<li>me.png 100% done</li>`) || st.held() != 2 {
		t.Fatalf("after Fail: %d held, %s", st.held(), c.HTML())
	}

	// the submit reads both, chunk by chunk: its bytes intact; the form's
	// own inputs of the controls aren't the host's
	if err := c.Fire("form.save", ui.Event{Type: "submit", Form: url.Values{"avatar": {up.Ref}, "docs": {""}, "_vk_upload.avatar": {tk["avatar"]}}}); err != nil {
		t.Fatal(err)
	}
	save := f.CallsOf("event")[2]
	if js(save.Args) != `[{}]` {
		t.Fatalf("Save's args: %s", js(save.Args))
	}
	h := c.HTML()
	if !strings.Contains(h, `<ul class="saved"><li>avatar/me.png:1500:`+sum(avatar)+`</li><li>docs/a.txt:12:`+sum(doc)+`</li></ul>`) {
		t.Fatalf("saved: %s", h)
	}
	if !strings.Contains(h, `<ul class="avatar"></ul>`) || !strings.Contains(h, `<ul class="docs"></ul>`) || st.held() != 0 {
		t.Fatalf("consumed: %d held, %s", st.held(), h)
	}
	if _, err := ups.Read(host.ReadUploadRequest{Ref: save.Uploads["avatar"][0].Ref}); !hostCode(err, "gone") {
		t.Fatalf("a consumed file read again: %v", err)
	}
}

func hostCode(err error, code string) bool {
	var he *host.Error
	return errors.As(err, &he) && he.Code == code
}

func uploadRule(err error) string {
	var ue *ui.UploadError
	if !errors.As(err, &ue) {
		return fmt.Sprint(err)
	}
	return ue.Rule
}

// What a field doesn't take is refused before the host hears of it, and
// the field shows why; nothing of it is kept.
func TestHostUploadRefused(t *testing.T) {
	app, f, st, c := uploadApp(t)
	tk := tickets(t, c.HTML())
	ups := app.Uploads()

	if _, err := ups.Receive(tk["avatar"], "notes.txt", "text/plain", 5, strings.NewReader("words")); uploadRule(err) != "accept" {
		t.Fatalf("a text file for an image field: %v", err)
	}
	uploadsChanged(t, c, f)
	if !strings.Contains(c.HTML(), `<p class="err">accept</p>`) {
		t.Fatalf("the refusal: %s", c.HTML())
	}
	// too large: by its length before a byte is read, else as it streams
	big := bytes.NewReader(png(3000))
	if _, err := ups.Receive(tk["avatar"], "big.png", "image/png", 3000, big); uploadRule(err) != "max" || big.Len() != 3000 {
		t.Fatalf("a declared 3000 bytes: %v, %d unread", err, big.Len())
	}
	if _, err := ups.Receive(tk["avatar"], "big.png", "image/png", -1, bytes.NewReader(png(3000))); uploadRule(err) != "max" {
		t.Fatalf("3000 bytes streamed: %v", err)
	}
	uploadsChanged(t, c, f)
	if h := c.HTML(); !strings.Contains(h, `<p class="err">max</p>`) || !strings.Contains(h, `<ul class="avatar"></ul>`) {
		t.Fatalf("the refusal: %s", h)
	}
	// a field holding its max_entries
	for _, n := range []string{"a", "b"} {
		if _, err := ups.Receive(tk["docs"], n, "", 1, strings.NewReader(n)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ups.Receive(tk["docs"], "c", "", 1, strings.NewReader("c")); uploadRule(err) != "entries" {
		t.Fatalf("a third doc: %v", err)
	}
	// a ticket not the engine's
	if _, err := ups.Receive(tk["avatar"]+"x", "a.png", "image/png", 10, bytes.NewReader(png(10))); uploadRule(err) != "failed" {
		t.Fatalf("a forged ticket: %v", err)
	}
	// a file taken clears the refusal; one field holding one file takes
	// another in its place
	for _, n := range []string{"one.png", "two.png"} {
		if _, err := ups.Receive(tk["avatar"], n, "image/png", 100, bytes.NewReader(png(100))); err != nil {
			t.Fatal(err)
		}
	}
	uploadsChanged(t, c, f)
	if h := c.HTML(); strings.Contains(h, `class="err"`) || !strings.Contains(h, `<ul class="avatar"><li>two.png 100% done</li></ul>`) {
		t.Fatalf("after two avatars: %s", h)
	}
	if st.held() != 3 || len(f.CallsOf("event")) != 0 {
		t.Fatalf("%d held, %d events", st.held(), len(f.CallsOf("event")))
	}

	// the page going removes what it never consumed
	c.S.Close()
	if st.held() != 0 {
		t.Fatalf("%d files left after the page went", st.held())
	}
	if _, err := ups.Receive(tk["avatar"], "late.png", "image/png", 10, bytes.NewReader(png(10))); uploadRule(err) != "failed" {
		t.Fatalf("an upload for a page gone: %v", err)
	}
}

// A file going up shows its progress, the engine's, in the page.
func TestHostUploadProgress(t *testing.T) {
	app, f, _, c := uploadApp(t)
	tk := tickets(t, c.HTML())
	ups := app.Uploads()
	notified := make(chan struct{}, 64)
	ups.Notify(func(string) { notified <- struct{}{} })

	file := png(2000)
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		_, err := ups.Receive(tk["avatar"], "p.png", "image/png", int64(len(file)), pr)
		done <- err
	}()
	if _, err := pw.Write(file[:1000]); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for !strings.Contains(c.HTML(), `<li>p.png 50%</li>`) {
		select {
		case <-notified:
			uploadsChanged(t, c, f)
		case <-deadline:
			t.Fatalf("no progress shown: %s", c.HTML())
		}
	}
	if !strings.Contains(c.HTML(), `<progress class="vk-file__progress" max="100" value="50"></progress>`) {
		t.Fatalf("the control's bar: %s", c.HTML())
	}
	pw.Write(file[1000:])
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	uploadsChanged(t, c, f)
	if h := c.HTML(); !strings.Contains(h, `<li>p.png 100% done</li>`) || !strings.Contains(h, `max="100" hidden></progress></div><div class="vk-file"`) {
		t.Fatalf("done: %s", h)
	}
}
