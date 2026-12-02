package hosttest

import (
	"errors"
	"fmt"
	"slices"

	"github.com/vuka-lang/ui/v2/live/host"
)

// AppManifest is the manifest of the test app, as a host would send it
// with the IR its compiler emitted:
//
//   - Counter at /, the counter: a count a send adds 2 to (a literal
//     argument) or increments (none), a form whose submit saves a label, a
//     tone a send sets, an event that fails, and a
//     shared broadcast key {"const": ""};
//   - Feed at /feed/{room}, the broadcast feed: items a topic's messages
//     add, keyed by id, each with its tags (a nested loop) and a remove
//     button sending its id; its key {"path": ["room"]}, room bound to the
//     path;
//   - Item at /items/{id}: fields of every kind bound from the URL, id from
//     the path, the others from the query, and a button setting the
//     category (a query parameter: the event writes the address); no key:
//     never shared.
const AppManifest = `{
  "v": 0,
  "name": "app",
  "routes": [
    {"path": "/", "component": "Counter"},
    {"path": "/feed/{room}", "component": "Feed"},
    {"path": "/items/{id}", "component": "Item"}
  ],
  "components": [
    {
      "name": "Counter",
      "ir": {
        "s": [
          "<main class=\"",
          "\"><p class=\"count\">",
          "</p><button class=\"add\"",
          ">+2</button><button class=\"inc\"",
          ">inc</button><button class=\"fail\"",
          ">fail</button><button class=\"tone\"",
          ">warm</button><form class=\"save\"",
          "><input name=\"label\"><button>save</button></form>",
          "</main>"
        ],
        "d": [
          {"t": "cat", "parts": [{"lit": "counter "}, {"p": ["tone"]}]},
          {"t": "v", "p": ["count"], "esc": "text"},
          {"t": "send", "event": "Add", "args": [{"lit": 2}]},
          {"t": "send", "event": "Inc"},
          {"t": "send", "event": "Fail"},
          {"t": "send", "event": "SetTone", "args": [{"lit": "warm"}]},
          {"t": "submit", "event": "Save"},
          {"t": "if", "c": ["label"],
           "then": {"s": ["<p class=\"label\">", "</p>"], "d": [{"t": "v", "p": ["label"], "esc": "text"}]},
           "else": null}
        ]
      },
      "state": {
        "count": {"kind": "int"},
        "tone": {"kind": "string"},
        "label": {"kind": "string"}
      },
      "events": ["Add", "Inc", "Fail", "SetTone", "Save"],
      "key": {"const": ""}
    },
    {
      "name": "Feed",
      "ir": {
        "s": [
          "<section class=\"feed\"><h2>",
          "</h2><ul>",
          "</ul></section>"
        ],
        "d": [
          {"t": "v", "p": ["room"], "esc": "text"},
          {"t": "for", "over": ["items"], "as": "it", "key": ["id"], "tree": {
            "s": ["<li class=\"item\"><span>", "</span>", "<button class=\"rm\"", ">x</button></li>"],
            "d": [
              {"t": "v", "p": ["it", "text"], "esc": "text"},
              {"t": "for", "over": ["it", "tags"], "as": "tag", "key": null, "tree": {
                "s": ["<i>", "</i>"], "d": [{"t": "v", "p": ["tag"], "esc": "text"}]
              }},
              {"t": "send", "event": "Remove", "args": [{"p": ["it", "id"]}]}
            ]
          }}
        ]
      },
      "state": {
        "room": {"kind": "string", "url": "room"},
        "items": {"kind": "any"}
      },
      "events": ["Remove"],
      "key": {"path": ["room"]}
    },
    {
      "name": "Item",
      "ir": {
        "s": ["<article data-id=\"", "\"><button class=\"toys\"", ">toys</button>", " ", " ", " ", "</article>"],
        "d": [
          {"t": "v", "p": ["id"], "esc": "attr"},
          {"t": "send", "event": "SetCategory", "args": [{"lit": "toys"}]},
          {"t": "v", "p": ["category"], "esc": "text"},
          {"t": "v", "p": ["flag"], "esc": "text"},
          {"t": "v", "p": ["price"], "esc": "text"},
          {"t": "v", "p": ["seen"], "esc": "text"}
        ]
      },
      "state": {
        "id": {"kind": "int", "url": "id"},
        "category": {"kind": "string", "url": "category"},
        "flag": {"kind": "bool", "url": "flag"},
        "price": {"kind": "float", "url": "price"},
        "seen": {"kind": "string"}
      },
      "events": ["SetCategory"]
    }
  ]
}`

// App is the decoded AppManifest.
func App() *host.Manifest {
	m, err := host.DecodeManifest([]byte(AppManifest))
	if err != nil {
		panic(err)
	}
	return m
}

// Behaviors are the app's components as its host runs them.
func Behaviors() map[string]Behavior {
	return map[string]Behavior{
		"Counter": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				st["count"] = 0
				return st, []string{"counts"}, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Add": func(st map[string]any, args []any) (map[string]any, error) {
					if len(args) != 1 {
						return nil, fmt.Errorf("Add takes 1 argument, not %d", len(args))
					}
					st["count"] = Num(st["count"]) + Num(args[0])
					return st, nil
				},
				"Inc": func(st map[string]any, args []any) (map[string]any, error) {
					st["count"] = Num(st["count"]) + 1
					return st, nil
				},
				"Fail": func(map[string]any, []any) (map[string]any, error) {
					return nil, errors.New("the handler raised")
				},
				"SetTone": func(st map[string]any, args []any) (map[string]any, error) {
					st["tone"] = args[0]
					return st, nil
				},
				"Save": func(st map[string]any, args []any) (map[string]any, error) {
					form, _ := args[0].(map[string]any)
					st["label"] = form["label"]
					return st, nil
				},
			},
			Info: func(st map[string]any, _ string, data any) (map[string]any, error) {
				st["count"] = Num(st["count"]) + Num(data)
				return st, nil
			},
		},
		"Feed": {
			Mount: func(st map[string]any, _ string) (map[string]any, []string, error) {
				st["items"] = []any{}
				return st, []string{"feed"}, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"Remove": func(st map[string]any, args []any) (map[string]any, error) {
					items, _ := st["items"].([]any)
					st["items"] = slices.DeleteFunc(items, func(it any) bool {
						return it.(map[string]any)["id"] == args[0]
					})
					return st, nil
				},
			},
			// a message {"op": "add", "id", "text", "tags"} appends an
			// item; {"op": "rotate"} moves the first to the end
			Info: func(st map[string]any, _ string, data any) (map[string]any, error) {
				m, _ := data.(map[string]any)
				items, _ := st["items"].([]any)
				switch m["op"] {
				case "add":
					items = append(items, map[string]any{"id": m["id"], "text": m["text"], "tags": m["tags"]})
				case "rotate":
					if len(items) > 1 {
						items = append(items[1:], items[0])
					}
				default:
					return nil, fmt.Errorf("no op %v", m["op"])
				}
				st["items"] = items
				return st, nil
			},
		},
		"Item": {
			Mount: func(st map[string]any, url string) (map[string]any, []string, error) {
				st["seen"] = url
				return st, nil, nil
			},
			Events: map[string]func(map[string]any, []any) (map[string]any, error){
				"SetCategory": func(st map[string]any, args []any) (map[string]any, error) {
					st["category"] = args[0]
					return st, nil
				},
			},
		},
	}
}
