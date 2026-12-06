# The conformance corpus format

Each `corpus/<group>.json` is one **group**: an app described in a
language-neutral form, and the **cases** a client plays against it. A host
SDK passes the suite by turning each app into an app of its language and
serving it through its engine; `vuka-conformance` (vuka-lang/web,
`cmd/vuka-conformance`) writes the app, starts the host and plays the
cases. Every case runs on a fresh start of its app. The Go types in
`conformance.go` are the schema; decoding is strict (an unknown key is an
error).

## The host's contract

`vuka-conformance [flags] -- <command…>` runs `<command…>` once per case,
`{app}` replaced by a directory holding `app.json` (the group's `app`) and
`{addr}` by an address. The command:

1. reads `{app}/app.json` and writes its language's app (anywhere; the
   Python hook writes `{app}/py`);
2. serves it as an app is served — the SDK spawning its engine, answering
   its calls — with the engine listening on `VUKA_ADDR` (also `{addr}`),
   in development when `VUKA_DEV=1`;
3. stops on an interrupt (SIGINT to its process group).

The runner waits for the address to take connections, plays the case
over HTTP and the live socket, and reports each case's pass or failure.

## The app

| key | what the host builds |
|---|---|
| `name` | the app's name: the title of a page without one |
| `pages[]` | live pages (below) |
| `layouts[]` | `{name, markup}`: markup around pages, `{children}` where the page renders; a page names its chain |
| `components[]` | `{name, markup}`: stateless template components, `<components.Name …>` in markup (`components/<name>.vuka.html`) |
| `guards[]` | `{name, do}`: operations run before a guarded page mounts |
| `endpoints[]` | `{method, path, params, do, auth, cache, limit}`: request/response routes; `params` gives path parameters their kinds |
| `context[]` | `{name, fields, value, personal, count}`: template variables; `value` is the expression the processor returns, `count` a store key each run adds one to |
| `crons[]` | `{name, spec, do}` |
| `jobs[]` | `{name, queue, retries, timeout, unique, params, do}`: queued functions the engine runs (the `jobs` cap); `params` are the job's arguments in order, as an event's; `retries` more attempts for a failed run; `timeout` and `unique` in seconds |
| `head` | the document head file's markup (`layouts/head.vuka.html`) |
| `errors` | error pages by status (`"404"`) or `"default"`, markup reading `status`, `statusText`, `message` |
| `store` | the host's own memory (a module's globals), shared by every call: keys and starting values |
| `db` | `{seed: [sql…]}`: the app's database — an SQLite file (`app.db` beside the app) the host creates fresh and seeds with the statements in order, declares as its `[db]`, and runs its pages' `query` fields and `writes` against |
| `config[]`, `files` | settings tables `{section, fields, defaults}`; project files by name (`vuka.toml`) |
| `users`, `identity` | the users table by id (records, `perms` the user's perms) and the identity settings (`login`, …) |
| `api[]` | `{prefix, token_only, cors {origins, methods, headers, expose_headers, credentials, max_age}, limit}`: API prefixes, the manifest's `api` as given |
| `raw[]` | `{prefix, do, limit}`: raw prefixes, the manifest's `raw`: every request under `prefix` that no page, endpoint or engine route takes, any method, its body read in chunks; `do` ends with `respond`, `stream` or `echo` |

A `limit` — on a page, an endpoint, an API prefix or a raw prefix — is the
manifest's rate limit as given: `{rate, per, burst, key, events}`, the
engine admitting `rate` (+ `burst`) requests of one client per fixed
window of `per` and refusing the rest with 429.

The **markup** is the same in every language: a host writes it as its
pages' markup unchanged.

### Pages

`{name, path, route, markup, fields, mount, update, info, events, writes,
loads, on_change, subscribe, key, layouts, guards, title, crumbs, auth,
cache, limit}`.

- `route`: the route's name, which links name it by (absent: its path's,
  as the engine names it: `/rooms/{room}` is `rooms.room` beside `/rooms`,
  else `rooms`). Markup links by name with `route("rooms.room", id,
  query{"tab": t})` and `routePath(…)`, as a Go page's does.

- `fields[]`: `{name, kind, default}`. Host state kinds `int`, `float`,
  `string`, `bool`, `any`, `html`; `url: true` binds it from the route's
  path parameter or query parameter of its name; `bind: <ms>` makes it a
  bound field; `defer: "<group>"` (with `when: "visible"`) a deferred one.
  Engine-held kinds: `signal` (`of` its value's kind, `default` its
  initial value), `stream` (`key`, a row's key member), `presence`
  (`topic`, the field naming its topic), `upload` (`accept`, `max_size`,
  `max_entries`).
- `mount`, `update`, `info`, `on_change`: the hooks' operations; `loads`
  the deferred groups' loaders by group. An absent hook is the SDK's
  default (state passed through).
- `events[]`: `{name, params, do}` — `params` `[{name, kind}]` are the
  event's arguments in order; `form` in place of `params` makes it a
  form's submit taking the form's fields.
- `writes[]`: `{name, sql, params, reread}` — the page's declared writes
  (engine-run; the app's `db`), each taking the event of its name with no
  host call: one `INSERT`, `UPDATE` or `DELETE` whose `:name` placeholders
  bind from `params`, then the reads `reread` names run again. A field of
  kind `any` may declare `query: {sql, params, one}`, the declared read
  that fills it (`params` as a write's, without `arg`/`form`; a
  placeholder not named binds the URL field of its name). A parameter
  source is one of `{"arg": N}` (the event's argument at that position),
  `{"form": f}` (a submit's form field), `{"field": f, "default"?: v}` (a
  URL-bound field), `{"visitor": "id" | "user.id" | "values.<key>"}` or
  `{"config": "section.key"}`.
- `subscribe`: the topic template (`"room:{room}"`), re-expanded as the
  page's fields change; `key`: the shared broadcast key (`""` shared by
  URL and state).
- `layouts`: the chain, outermost first (absent: none); `guards`: names
  of `guards`, in order; `auth`: `"user"` or `"perm:<p>"` (identity);
  `title`, `crumbs[] {label, href}`: templates over the URL fields;
  `cache {ttl, tags, personal}`.

### Operations

A handler is a list of operations run in order, each an object named by
one key:

| operation | does |
|---|---|
| `{"set": f, "to": E}` | the page's field `f` = E |
| `{"store": k, "to": E}` | the host store's `k` = E |
| `{"publish": E, "data": E}` | publishes to the topic |
| `{"fail": msg}` | the handler raises: an internal error, `msg` shown in development only |
| `{"invalid": {field: msg, "": msg}}` | a submit's field errors (`""` the form's own) |
| `{"flash": E, "level": l}` | a flash message (`info` default) |
| `{"session_set": k, "to": E}`, `{"session_delete": k}`, `{"cycle": true}` | the visitor's session |
| `{"sign_in": E}`, `{"sign_out": true}` | signs the visitor in as the user id E, or out |
| `{"navigate": E}`, `{"patch": E}` | moves the page |
| `{"push_event": name, "detail": E}`, `{"result": E}` | fires a window event; the event's return value |
| `{"refresh": var}` | the template variable's processor runs again |
| `{"stream_insert": f, "rows": E}`, `{"stream_delete": f, "key": E}` | stream operations |
| `{"track": E, "key": E, "meta": E}` | tracks the page's presence on the topic |
| `{"read_uploads": f, "into": g}` | reads the event's files of upload field `f`, `g` = `"name:size:contents"` each, joined by `;` |
| `{"if": E, "then": [ops], "else": [ops]}` | |
| `{"redirect": E}`, `{"refuse": code, "message": m}` | a guard's answers (none: the page goes through) |
| `{"respond": {"status", "json": E \| "text": E, "headers": {k: E}}}` | an endpoint's response (none: 204) |
| `{"stream": {"status", "type": E, "headers": {k: E}, "chunks": [E…], "sse": bool}}` | an endpoint's or raw handler's streamed response (the `stream` cap): each chunk's text sent in order, as the SDK streams a generator's yields; with `sse`, each chunk one server-sent event's data, through the SDK's event-stream helper (`type` then unused) |
| `{"echo": {"status", "headers": {k: E}}}` | a raw handler's response streaming its request's body back as it reads it, Content-Type the request's (else application/octet-stream) |
| `{"enqueue": job, "args": [E…], "delay": seconds, "into": k}` | enqueues the job named `job` (the SDK's enqueue, the engine's `job_enqueue`); `args` its arguments, `delay` seconds from now, `into` a store key the job's id is kept under |
| `{"cancel_job": E, "into": k}` | cancels the job whose id is E (the engine's `job_cancel`); `into` a store key for whether it was cancelled |
| `{"permanent": msg}` | the handler raises a permanent failure: the run fails and is not retried, whatever `retries` has left |

### Expressions

A JSON string, number, boolean, null or array is itself. An object is an
expression of one key:

`{"lit": v}` (a literal object) · `{"field": f}` · `{"arg": name}` ·
`{"form": name}` (a submit's field) · `{"store": k}` · `{"data": k}` (an
info's message member; `true` the whole) · `{"param": name}` (a path
parameter) · `{"query": name}` (a query parameter's first value) ·
`{"body": k}` (an endpoint's JSON body member; `""` the whole) ·
`{"method": true}` (an endpoint's or raw handler's request method) ·
`{"header": name}` (a raw handler's request header by lower-case name; null when absent) ·
`{"session": k}` · `{"visitor_id": true}` · `{"user": k}` (the signed-in
user's record member; `""` its id) · `{"config": "section.key"}` ·
`{"concat": [E…]}` (texts joined: numbers without a fraction as integers,
booleans `true`/`false`, null as nothing) · `{"add": [E…]}` ·
`{"eq": [E, E]}` · `{"not": E}` · `{"or": [E…]}` (the first truthy) ·
`{"len": E}` · `{"obj": {k: E}}` · `{"list": [E…]}` ·
`{"attempt": true}` (a job run's attempt, 1 the first) ·
`{"job_state": E}` (the state of the job whose id is E, through the
engine's `job_get`: `pending`, `running`, `done`, `failed` or
`cancelled`; null for none) ·
`{"append": [E, E]}` (a list with one more item) · `{"url": {"name": n,
"args": [E…], "query": {k: E}}}` (the link to the route named `n`, its
path parameters in order and its query, as the SDK's reverse writes it in
a handler: Go's `web.Route`, Python's `vuka.url`).

## Cases

`{name, doc, steps}`; each step does one thing and checks its answer:

| step | does |
|---|---|
| `get: path` | an HTTP GET as a browser's (`Accept: text/html`) |
| `request: {method, path, json \| text \| size, type, headers}` | any request (writes carry the app's `Origin`) |
| `join: path, as: name` (`v2`) | loads the page and joins its live socket |
| `event: name, on: socket` (`args`, `form`, `kind`, `value`, `target`, `target_in`) | an event, waiting for its reply |
| `navigate: url, on: socket` (`patch`) | a live navigation |
| `until: text, on: socket` | waits for a message whose markup holds the text and meets the step's other expectations |
| `send: {…}, on: socket` | a raw message (`{"type": "loads", …}`) |
| `close: socket` | closes a socket |
| `upload: {on, field, name, type, data}` | a file to the page's upload field, over the upload route |
| `burst: {on, event, args, count, each, from}` | `count` events at once: their replies in order, each holding `each` with `{n}` its number |
| `wait: ms` | a pause |

`browser` names the cookie jar a step's requests carry (two browsers are
two visitors); `timeout` is the step's limit in milliseconds (10s).

**Expectations.** HTTP: `status`, `location`, `headers` (`"*"` present,
`"-"` absent), `json` (the body, equal), `contains`/`absent` (the body),
`length` (the body's bytes).
Live: `contains`/`absent` (the markup the reply carries; a v2 socket's
whole message), `raw` (the message's JSON text), `error` (`"*"` any
error, else a text the error holds; absent: no error), `redirect`,
`result`.

`todo` on a group lists what its capability's behaviours the corpus
doesn't cover yet.
