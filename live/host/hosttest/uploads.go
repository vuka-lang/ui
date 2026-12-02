package hosttest

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/vuka-lang/ui/v2/live/host"
)

// Files are an event's uploads as a host sees them: the entries its call
// listed, by field, and the read_upload call reading them.
type Files struct {
	Entries map[string][]host.UploadEntry
	read    func(host.ReadUploadRequest) (host.ReadUploadResult, error)
}

// ReadAll reads an entry whole, chunk by chunk, each read asking for at
// most chunk bytes (0: the engine's most).
func (fs Files) ReadAll(e host.UploadEntry, chunk int) ([]byte, error) {
	if fs.read == nil {
		return nil, errors.New("hosttest: the Fake has no ReadUpload")
	}
	var out []byte
	for {
		r, err := fs.read(host.ReadUploadRequest{Ref: e.Ref, Offset: int64(len(out)), Max: chunk})
		if err != nil {
			return nil, err
		}
		out = append(out, r.Data...)
		if r.EOF {
			return out, nil
		}
		if len(r.Data) == 0 {
			return nil, errors.New("hosttest: read_upload read nothing before the end")
		}
	}
}

// UploadManifest is the uploads test app: Upload at /upload, a form with
// two upload fields — avatar (images up to 2 KiB, one file) and docs (any
// file, two at most) — listing each field's entries with their progress
// and the avatar's refusal; Save reads every file (in chunks of 1000
// bytes) and keeps each one's field, name, size and SHA-256 in saved;
// Note reads nothing; Fail reads the avatar and raises.
const UploadManifest = `{
  "v": 0,
  "name": "uploads",
  "routes": [{"path": "/upload", "component": "Upload"}],
  "components": [{
    "name": "Upload",
    "ir": {
      "s": [
        "<main><form class=\"save\"",
        ">",
        "",
        "<button>save</button></form><ul class=\"avatar\">",
        "</ul>",
        "<ul class=\"docs\">",
        "</ul><ul class=\"saved\">",
        "</ul><button class=\"note\"",
        ">note</button><button class=\"fail\"",
        ">fail</button></main>"
      ],
      "d": [
        {"t": "submit", "event": "Save"},
        {"t": "upload", "field": "avatar", "class": "photo"},
        {"t": "upload", "field": "docs"},
        {"t": "for", "over": ["avatar", "entries"], "as": "e", "tree": {
          "s": ["<li>", " ", "%", "</li>"],
          "d": [
            {"t": "v", "p": ["e", "name"], "esc": "text"},
            {"t": "v", "p": ["e", "progress"], "esc": "text"},
            {"t": "if", "c": ["e", "done"], "then": {"s": [" done"], "d": []}, "else": null}
          ]}},
        {"t": "if", "c": ["avatar", "error"], "then": {"s": ["<p class=\"err\">", "</p>"], "d": [{"t": "v", "p": ["avatar", "error"], "esc": "text"}]}, "else": null},
        {"t": "for", "over": ["docs", "entries"], "as": "e", "tree": {
          "s": ["<li>", "</li>"], "d": [{"t": "v", "p": ["e", "name"], "esc": "text"}]}},
        {"t": "for", "over": ["saved"], "as": "f", "tree": {
          "s": ["<li>", "/", ":", ":", "</li>"],
          "d": [
            {"t": "v", "p": ["f", "field"], "esc": "text"},
            {"t": "v", "p": ["f", "name"], "esc": "text"},
            {"t": "v", "p": ["f", "size"], "esc": "text"},
            {"t": "v", "p": ["f", "sum"], "esc": "text"}
          ]}},
        {"t": "send", "event": "Note"},
        {"t": "send", "event": "Fail"}
      ]
    },
    "state": {
      "avatar": {"kind": "upload", "accept": "image/*", "max_size": 2048},
      "docs": {"kind": "upload", "max_entries": 2},
      "saved": {"kind": "any"},
      "notes": {"kind": "int"}
    },
    "events": ["Save", "Note", "Fail"]
  }]
}`

// UploadApp is the decoded UploadManifest.
func UploadApp() *host.Manifest {
	m, err := host.DecodeManifest([]byte(UploadManifest))
	if err != nil {
		panic(err)
	}
	return m
}

// UploadBehaviors are the uploads app's component as its host runs it.
func UploadBehaviors() map[string]Behavior {
	return map[string]Behavior{
		"Upload": {
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Note": func(st map[string]any, _ []any) (map[string]any, error) {
					st["notes"] = Num(st["notes"]) + 1
					return st, nil
				},
			},
			Uploads: map[string]func(map[string]any, []any, Files) (map[string]any, error){
				"Save": func(st map[string]any, _ []any, fs Files) (map[string]any, error) {
					saved, _ := st["saved"].([]any)
					for _, field := range []string{"avatar", "docs"} {
						for _, e := range fs.Entries[field] {
							b, err := fs.ReadAll(e, 1000)
							if err != nil {
								return nil, err
							}
							sum := sha256.Sum256(b)
							saved = append(saved, map[string]any{"field": field, "name": e.Name, "size": len(b), "sum": hex.EncodeToString(sum[:4])})
						}
					}
					st["saved"] = saved
					return st, nil
				},
				"Fail": func(st map[string]any, _ []any, fs Files) (map[string]any, error) {
					for _, e := range fs.Entries["avatar"] {
						if _, err := fs.ReadAll(e, 0); err != nil {
							return nil, err
						}
					}
					return nil, errors.New("the handler raised")
				},
			},
		},
	}
}
