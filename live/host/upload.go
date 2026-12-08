package host

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/internal/filetype"
)

// Uploads (vuka-lang/vuka docs/design/host-engine.md, "Uploads"): a state
// field of kind upload is files a visitor sends, held by the engine, never
// by the host. Its control ({"t":"upload"}) is the markup a ui.File field
// renders, so the browser runtime sends a chosen file as it sends a Go
// form's: over HTTP to the app's upload route, with the field's ticket and
// a progress bar. The engine streams it into its file store, checking the
// field's accept list and largest size as it goes — a refused file never
// reaches the host — and shows it to the page as the field's value: the
// entries, each with its progress, and the last refusal. An event's call
// lists the field's completed entries (EventRequest.Uploads); the host
// reads one with the read_upload call while the event runs, and a file
// read in an event that succeeds is gone once it returns: a file is
// consumed once. A failed event keeps it, as a Go form failing on another
// field keeps its file. Files the page never consumed go with it, and the
// store removes any left behind after ui.FileTTL.

// DefaultUploadMax is the largest file an upload field without a
// max_size takes, a ui.File field's default.
const DefaultUploadMax = ui.DefaultFileMax

// UploadChunk is the most a read_upload call returns: a host reads a
// larger file in several calls.
const UploadChunk = 1 << 20

// UploadEntry is a completed file of an upload field as an event's call
// lists it: Ref, what read_upload reads it by, valid while that event
// runs; the name the visitor's device gave it (shown back, never a path);
// its size in bytes; its type, as its first bytes show it, else as the
// browser declared it.
type UploadEntry struct {
	Ref  string `json:"ref"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	Type string `json:"type"`
}

// ReadUploadRequest is read_upload's params: Ref, an entry an event in
// flight was given; Offset, where to read from; Max, the most to read
// (UploadChunk when 0 or more).
type ReadUploadRequest struct {
	Ref    string `json:"ref"`
	Offset int64  `json:"offset"`
	Max    int    `json:"max,omitempty"`
}

// ReadUploadResult is read_upload's result: the bytes read (standard
// base64 in JSON) and whether they end the file.
type ReadUploadResult struct {
	Data []byte `json:"data"`
	EOF  bool   `json:"eof"`
}

func (f StateField) checkUpload() error {
	switch {
	case f.URL != "":
		return errors.New("an upload field binds from no URL parameter")
	case f.MaxSize < 0:
		return fmt.Errorf("max_size %d: a size in bytes, or 0 for %d", f.MaxSize, DefaultUploadMax)
	case f.MaxEntries < 0:
		return fmt.Errorf("max_entries %d: how many files it holds, or 0 for one", f.MaxEntries)
	}
	return nil
}

func (f StateField) uploadMax() int64 {
	if f.MaxSize > 0 {
		return f.MaxSize
	}
	return DefaultUploadMax
}

func (f StateField) uploadEntries() int { return max(f.MaxEntries, 1) }

func (d *Dyn) checkUpload(at string, tk *tokenizer, sc *scope) error {
	if d.hc.kind != stText {
		return fmt.Errorf("%s: an upload control renders between tags, not %s", at, tk.where())
	}
	switch {
	case sc == nil:
		return nil
	case sc.slots != nil:
		return fmt.Errorf("%s: a layout has no upload control: layouts are stateless (render it in the page)", at)
	case sc.tpl != nil:
		return fmt.Errorf("%s: template %s has no upload control: render it in the page", at, sc.tpl.Name)
	case len(sc.loops) > 0:
		return fmt.Errorf("%s: an upload control inside a for: a field's control renders once", at)
	case sc.fields == nil:
		return nil
	}
	f, ok := sc.fields[d.Field]
	if !ok {
		return fmt.Errorf("%s: the component's state declares no field %q", at, d.Field)
	}
	if f.Kind != KindUpload {
		return fmt.Errorf("%s: %s is a %s field, and an upload control is an upload field's", at, d.Field, f.Kind)
	}
	return nil
}

// uploadCtl is what an upload control renders of its instance: the
// field's ticket and accept list, and whether a file is going up.
type uploadCtl struct {
	ticket, accept string
	busy           bool
	progress       int
}

// upload renders a control: the markup of a ui.File field's (ui/file.go),
// which the browser runtime sends files from — the field's reference,
// ticket and refusal inputs, the file input and a progress bar, which
// shows the engine's progress while a file goes up. Outside a session
// (no ticket) the file input is disabled.
func (r *renderer) upload(d *Dyn) string {
	c := r.uploads[d.Field]
	path := ui.EscapeText(d.Field)
	cls := "vk-file"
	if d.Class != "" {
		cls += " " + d.Class
	}
	var b strings.Builder
	b.WriteString(`<div class="` + ui.EscapeText(cls) + `" data-vk-file="` + path + `">`)
	b.WriteString(`<input type="hidden" name="` + path + `" value="">`)
	b.WriteString(`<input type="hidden" name="` + ui.FileTicketField + "." + path + `" value="` + ui.EscapeText(c.ticket) + `">`)
	b.WriteString(`<input type="hidden" name="` + ui.FileErrorField + "." + path + `" value="">`)
	b.WriteString(`<input type="file" class="vk-file__input" name="` + ui.FileField + "." + path + `"`)
	if c.accept != "" {
		b.WriteString(` accept="` + ui.EscapeText(c.accept) + `"`)
	}
	if c.ticket == "" {
		b.WriteString(` disabled`)
	}
	b.WriteString(`>`)
	if c.busy {
		b.WriteString(`<progress class="vk-file__progress" max="100" value="` + strconv.Itoa(c.progress) + `"></progress>`)
	} else {
		b.WriteString(`<progress class="vk-file__progress" max="100" hidden></progress>`)
	}
	b.WriteString(`</div>`)
	return b.String()
}

// UploadTopic is the topic an instance with upload fields subscribes to
// under the engine's own name: a message on it is the engine telling the
// instance its uploads changed, which renders it again and never reaches
// the host.
func UploadTopic(session string) string { return "\x00vuka-upload\x00" + session }

// Uploads is a host app's upload fields' files and progress, by instance:
// what renders them, what the engine's upload route stores files through
// (Receive), and what read_upload reads (Read). An App makes one
// (App.Uploads); its methods are safe for concurrent use.
type Uploads struct {
	store ui.FileStore
	key   []byte

	mu       sync.Mutex
	notify   func(session string)
	sessions map[string]*upSession
	refs     map[string]*upEntry
	files    map[string][]string // a form's files lent to an event, their refs by instance
}

type upSession struct {
	fields map[string]*upField
}

type upField struct {
	def     StateField
	entries []*upEntry
	err     string // the last refusal's rule, until a file is taken
}

type upEntry struct {
	ref, session, field string
	id                  string // the store's, once stored
	name, ctype         string
	size, total         int64 // size: received so far; total: the request's length, -1 unknown
	done, read          bool
	lent                bool                          // given to the event in flight
	open                func() (io.ReadCloser, error) // a form's file: the form's own store opens it
}

// NewUploads is an app's uploads, kept in store; nil keeps them in a
// directory of the machine, as ui.File fields' are by default.
func NewUploads(store ui.FileStore) *Uploads {
	if store == nil {
		store = ui.DirFileStore(filepath.Join(os.TempDir(), "vuka-uploads"))
	}
	key := make([]byte, 32)
	rand.Read(key)
	return &Uploads{store: store, key: key, sessions: map[string]*upSession{}, refs: map[string]*upEntry{}, files: map[string][]string{}}
}

// UseStore keeps the files in s instead (a store the engine's replicas
// share, a test's); set before the app serves.
func (u *Uploads) UseStore(s ui.FileStore) {
	u.mu.Lock()
	u.store = s
	u.mu.Unlock()
}

// Notify sets what tells an instance its uploads changed: a serving
// engine publishes UploadTopic(session), which the instance subscribes
// to. Without it a change shows at the instance's next render.
func (u *Uploads) Notify(f func(session string)) {
	u.mu.Lock()
	u.notify = f
	u.mu.Unlock()
}

func (u *Uploads) changed(session string) {
	u.mu.Lock()
	f := u.notify
	u.mu.Unlock()
	if f != nil {
		f(session)
	}
}

// open starts keeping the uploads of an instance of c; close ends it,
// removing the files it never consumed.
func (u *Uploads) open(session string, c *Component) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, ok := u.sessions[session]; ok {
		return
	}
	s := &upSession{fields: map[string]*upField{}}
	for name, f := range c.State {
		if f.Kind == KindUpload {
			s.fields[name] = &upField{def: f}
		}
	}
	u.sessions[session] = s
}

func (u *Uploads) close(session string) {
	u.mu.Lock()
	s := u.sessions[session]
	delete(u.sessions, session)
	var ids []string
	if s != nil {
		for _, f := range s.fields {
			for _, e := range f.entries {
				delete(u.refs, e.ref)
				if e.id != "" {
					ids = append(ids, e.id)
				}
			}
		}
	}
	u.mu.Unlock()
	for _, id := range ids {
		u.store.Delete(id)
	}
}

// ticket is the field's ticket for session: what an upload of its file
// presents, good for ui.FileTTL. It changes once an hour, as a ui.File
// field's does.
func (u *Uploads) ticket(session, field string) string {
	exp := strconv.FormatInt(time.Now().Add(ui.FileTTL).Truncate(time.Hour).Add(time.Hour).Unix(), 10)
	body := base64.RawURLEncoding.EncodeToString([]byte(session + "\x00" + field + "\x00" + exp))
	return body + "." + u.mac(body)
}

func (u *Uploads) mac(body string) string {
	m := hmac.New(sha256.New, u.key)
	m.Write([]byte("vuka host upload\x00" + body))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:18])
}

// unticket is the session and field a ticket is for; false when it isn't
// one of u's, or expired.
func (u *Uploads) unticket(t string) (session, field string, ok bool) {
	body, sig, ok := strings.Cut(t, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(u.mac(body))) {
		return "", "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return "", "", false
	}
	parts := strings.Split(string(raw), "\x00")
	if len(parts) != 3 {
		return "", "", false
	}
	exp, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func newRef() string {
	var b [16]byte
	rand.Read(b[:])
	return "up_" + hex.EncodeToString(b[:])
}

// refuse records why a file of field was refused, shown as the field's
// error, and is the error Receive answers.
func (u *Uploads) refuse(session, field, rule string, status int, err error) error {
	u.mu.Lock()
	if f := u.fieldOf(session, field); f != nil {
		f.err = rule
	}
	u.mu.Unlock()
	u.changed(session)
	return &ui.UploadError{Rule: rule, Status: status, Err: err}
}

// drop forgets an entry not stored, or refused, removing its file.
func (u *Uploads) drop(e *upEntry) {
	u.mu.Lock()
	if f := u.fieldOf(e.session, e.field); f != nil {
		f.entries = slices.DeleteFunc(f.entries, func(x *upEntry) bool { return x == e })
	}
	delete(u.refs, e.ref)
	u.mu.Unlock()
	if e.id != "" {
		u.store.Delete(e.id)
	}
}

var errGone = errors.New("the page is gone")

// Receive stores a file sent for an upload field, what body reads: ticket
// is the one the field's control rendered, name and contentType what the
// browser gave, total the request's length (-1 when unknown). A file the
// field doesn't take is refused (a *ui.UploadError: "accept", "max",
// "entries", or "failed" for a ticket that isn't valid, an instance gone,
// or the store failing), as the field shows it, and its bytes are never
// kept; a larger one than the field's max_size is refused by its length
// before it is read, else as it streams. While a file goes up its entry's
// progress changes, the instance told as it does. A field holding one file
// takes another in its place once the new one is stored.
func (u *Uploads) Receive(ticket, name, contentType string, total int64, body io.Reader) (ui.Uploaded, error) {
	session, field, ok := u.unticket(ticket)
	if !ok {
		return ui.Uploaded{}, &ui.UploadError{Rule: "failed", Status: http.StatusBadRequest, Err: errors.New("the ticket isn't valid")}
	}
	u.mu.Lock()
	f := u.fieldOf(session, field)
	if f == nil {
		u.mu.Unlock()
		return ui.Uploaded{}, &ui.UploadError{Rule: "failed", Status: http.StatusGone, Err: errGone}
	}
	def := f.def
	limit := def.uploadMax()
	held := len(f.entries)
	u.mu.Unlock()
	if def.uploadEntries() > 1 && held >= def.uploadEntries() {
		return ui.Uploaded{}, u.refuse(session, field, "entries", http.StatusConflict, fmt.Errorf("the field holds %d files already", held))
	}
	if total > limit {
		return ui.Uploaded{}, u.refuse(session, field, "max", http.StatusRequestEntityTooLarge, nil)
	}
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	head := make([]byte, 512)
	n, err := io.ReadFull(body, head)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return ui.Uploaded{}, u.refuse(session, field, "failed", http.StatusBadRequest, err)
	}
	head = head[:n]
	sniffed := http.DetectContentType(head)
	if !filetype.Accepts(def.Accept, name, contentType, sniffed) {
		return ui.Uploaded{}, u.refuse(session, field, "accept", http.StatusUnsupportedMediaType, nil)
	}
	ctype := sniffed
	if strings.HasPrefix(ctype, "application/octet-stream") && contentType != "" {
		ctype = contentType
	}

	e := &upEntry{ref: newRef(), session: session, field: field, name: name, ctype: ctype, total: total}
	u.mu.Lock()
	if f = u.fieldOf(session, field); f == nil {
		u.mu.Unlock()
		return ui.Uploaded{}, &ui.UploadError{Rule: "failed", Status: http.StatusGone, Err: errGone}
	}
	f.entries = append(f.entries, e)
	u.refs[e.ref] = e
	u.mu.Unlock()
	u.changed(session)

	pr := &progressReader{r: io.LimitReader(io.MultiReader(bytes.NewReader(head), body), limit+1), u: u, e: e}
	id, err := u.store.Put(pr)
	if err != nil {
		u.drop(e)
		return ui.Uploaded{}, u.refuse(session, field, "failed", http.StatusInternalServerError, err)
	}
	if pr.n > limit {
		e.id = id
		u.drop(e)
		return ui.Uploaded{}, u.refuse(session, field, "max", http.StatusRequestEntityTooLarge, nil)
	}
	u.mu.Lock()
	f = u.fieldOf(session, field)
	if f == nil || !slices.Contains(f.entries, e) {
		u.mu.Unlock()
		u.store.Delete(id)
		return ui.Uploaded{}, &ui.UploadError{Rule: "failed", Status: http.StatusGone, Err: errGone}
	}
	e.id, e.size, e.done = id, pr.n, true
	var replaced []string
	if def.uploadEntries() == 1 {
		f.entries = slices.DeleteFunc(f.entries, func(x *upEntry) bool {
			if x == e || x.lent {
				return false
			}
			delete(u.refs, x.ref)
			if x.id != "" {
				replaced = append(replaced, x.id)
			}
			return true
		})
	}
	f.err = ""
	u.mu.Unlock()
	for _, id := range replaced {
		u.store.Delete(id)
	}
	u.changed(session)
	return ui.Uploaded{Ref: e.ref, Name: name, Size: e.size}, nil
}

func (u *Uploads) fieldOf(session, field string) *upField {
	if s := u.sessions[session]; s != nil {
		return s.fields[field]
	}
	return nil
}

// progressReader counts what a file's upload read, telling the instance
// each time its progress passes another tenth (each MiB when the length
// is unknown).
type progressReader struct {
	r    io.Reader
	u    *Uploads
	e    *upEntry
	n    int64
	step int64
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.n += int64(n)
	step := p.n >> 20
	if p.e.total > 0 {
		step = p.n * 10 / p.e.total
	}
	p.u.mu.Lock()
	p.e.size = p.n
	p.u.mu.Unlock()
	if step != p.step {
		p.step = step
		p.u.changed(p.e.session)
	}
	return n, err
}

// view is an instance's upload fields as its template reads them, each
// {"entries": [{"name", "size", "type", "progress", "done"}…], "error",
// "busy"}: its files, those going up among them; the rule of the last
// file refused ("max", "accept", "entries", "failed"; "" since one was
// taken); whether one is going up. And each field's control.
func (u *Uploads) view(session string) (map[string]any, map[string]uploadCtl) {
	u.mu.Lock()
	defer u.mu.Unlock()
	s := u.sessions[session]
	if s == nil {
		return nil, nil
	}
	vals, ctls := map[string]any{}, map[string]uploadCtl{}
	for name, f := range s.fields {
		entries := make([]any, 0, len(f.entries))
		ctl := uploadCtl{ticket: u.ticket(session, name), accept: f.def.Accept}
		for _, e := range f.entries {
			pct := 100
			if !e.done {
				pct = 0
				if e.total > 0 {
					pct = int(e.size * 100 / e.total)
				}
				ctl.busy, ctl.progress = true, pct
			}
			entries = append(entries, map[string]any{"name": e.name, "size": float64(e.size), "type": e.ctype, "progress": float64(pct), "done": e.done})
		}
		vals[name] = map[string]any{"entries": entries, "error": f.err, "busy": ctl.busy}
		ctls[name] = ctl
	}
	return vals, ctls
}

// lend is the completed entries of an instance's upload fields, by field,
// for an event about to run, which may read them until settle; nil when
// it has none.
func (u *Uploads) lend(session string) map[string][]UploadEntry {
	u.mu.Lock()
	defer u.mu.Unlock()
	s := u.sessions[session]
	if s == nil {
		return nil
	}
	var out map[string][]UploadEntry
	for name, f := range s.fields {
		for _, e := range f.entries {
			if !e.done {
				continue
			}
			if out == nil {
				out = map[string][]UploadEntry{}
			}
			e.lent = true
			out[name] = append(out[name], UploadEntry{Ref: e.ref, Name: e.name, Size: e.size, Type: e.ctype})
		}
	}
	return out
}

// settle ends an event's loan: when it succeeded, the entries it read are
// consumed — their files removed — and the instance shows the rest;
// otherwise every entry stays.
func (u *Uploads) settle(session string, ok bool) {
	u.mu.Lock()
	s := u.sessions[session]
	if s == nil {
		u.mu.Unlock()
		return
	}
	var gone []string
	for _, f := range s.fields {
		f.entries = slices.DeleteFunc(f.entries, func(e *upEntry) bool {
			used := ok && e.lent && e.read
			e.lent, e.read = false, false
			if used {
				delete(u.refs, e.ref)
				gone = append(gone, e.id)
			}
			return used
		})
	}
	u.mu.Unlock()
	for _, id := range gone {
		u.store.Delete(id)
	}
}

// Read is read_upload: up to req.Max bytes (UploadChunk at most) of the
// entry req.Ref from req.Offset, while an event it was given runs; reading
// it marks it consumed when that event succeeds. An error is the call's
// err frame: code "gone" for an entry consumed, of an instance gone or
// never given; "not_in_event" outside the event; "bad_params" for an
// offset outside the file.
func (u *Uploads) Read(req ReadUploadRequest) (ReadUploadResult, error) {
	u.mu.Lock()
	e := u.refs[req.Ref]
	if e == nil || !e.done {
		u.mu.Unlock()
		return ReadUploadResult{}, &Error{Code: "gone", Message: "no upload " + req.Ref + ": consumed, its page gone, or never given"}
	}
	if !e.lent {
		u.mu.Unlock()
		return ReadUploadResult{}, &Error{Code: "not_in_event", Message: "upload " + req.Ref + " is read in the event it was given to, while it runs"}
	}
	if req.Offset < 0 || req.Offset > e.size {
		u.mu.Unlock()
		return ReadUploadResult{}, &Error{Code: "bad_params", Message: fmt.Sprintf("offset %d is outside the file's %d bytes", req.Offset, e.size)}
	}
	e.read = true
	id, size, open := e.id, e.size, e.open
	u.mu.Unlock()
	n := int64(UploadChunk)
	if req.Max > 0 && req.Max < UploadChunk {
		n = int64(req.Max)
	}
	n = min(n, size-req.Offset)
	rc, err := u.openEntry(id, open)
	if err != nil {
		return ReadUploadResult{}, &Error{Code: "gone", Message: "upload " + req.Ref + " is no longer kept"}
	}
	defer rc.Close()
	if s, ok := rc.(io.Seeker); ok {
		_, err = s.Seek(req.Offset, io.SeekStart)
	} else {
		_, err = io.CopyN(io.Discard, rc, req.Offset)
	}
	if err != nil {
		return ReadUploadResult{}, fmt.Errorf("host: reading upload %s: %w", req.Ref, err)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(rc, data); err != nil {
		return ReadUploadResult{}, fmt.Errorf("host: reading upload %s: %w", req.Ref, err)
	}
	return ReadUploadResult{Data: data, EOF: req.Offset+n >= size}, nil
}

// Open is Read for a host in the engine's own process: the entry req.Ref
// itself, as a reader on the file kept, in place of windows copied out of
// it. The rules are Read's: it is given to the event in flight, reading it
// marks it consumed when that event succeeds, and an error is the same
// err frame — "gone" or "not_in_event".
func (u *Uploads) Open(ref string) (io.ReadCloser, error) {
	u.mu.Lock()
	e := u.refs[ref]
	if e == nil || !e.done {
		u.mu.Unlock()
		return nil, &Error{Code: "gone", Message: "no upload " + ref + ": consumed, its page gone, or never given"}
	}
	if !e.lent {
		u.mu.Unlock()
		return nil, &Error{Code: "not_in_event", Message: "upload " + ref + " is read in the event it was given to, while it runs"}
	}
	e.read = true
	id, open := e.id, e.open
	u.mu.Unlock()
	rc, err := u.openEntry(id, open)
	if err != nil {
		return nil, &Error{Code: "gone", Message: "upload " + ref + " is no longer kept"}
	}
	return rc, nil
}

// openEntry opens an entry's file: the form's own store for a form's file,
// else the uploads'.
func (u *Uploads) openEntry(id string, open func() (io.ReadCloser, error)) (io.ReadCloser, error) {
	if open != nil {
		return open()
	}
	return u.store.Open(id)
}

// lendFile lends the event in flight a file a form holds (a form's file
// field, its own store's): the ref read_upload reads it by, valid while the
// event runs. The form consumes the file as it does a Go form's, when its
// submit succeeds; the lend ends with the event (dropFiles).
func (u *Uploads) lendFile(session string, f ui.File) string {
	ref := newRef()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.refs[ref] = &upEntry{ref: ref, session: session, name: f.Name(), ctype: f.ContentType(), size: f.Size(), done: true, lent: true, open: f.Open}
	u.files[session] = append(u.files[session], ref)
	return ref
}

// dropFiles ends the lends of an instance's form files.
func (u *Uploads) dropFiles(session string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, ref := range u.files[session] {
		delete(u.refs, ref)
	}
	delete(u.files, session)
}
