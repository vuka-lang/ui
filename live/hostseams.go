package live

import (
	"context"
	"net/url"

	"github.com/vuka-lang/ui/v2"
)

// Components whose behaviour isn't Go methods and struct fields — host
// components (package live/host), whose state is a JSON object and whose
// handlers run in another process — take part in a session through these
// interfaces, which the session checks before it looks for methods and
// @ui.URL fields.

// NamedEvents is a component answering events by name: an event whose
// target is "<instance>:<name>" (an element's data-vk-on-<event>, or a Push
// step's "h") runs EventByName(name), with the event as the browser sent
// it. A nil EventFunc is no handler of that name: the event fails as one
// naming an unknown handler does. A component implementing it takes no
// pushes by method name (AllowPush).
type NamedEvents interface {
	EventByName(name string) EventFunc
}

// EventFunc is a handler taking the event whole, its Args and Form as the
// browser sent them.
type EventFunc func(ctx context.Context, ev ui.Event) error

// TopicReceiver is a component taking the messages of the topics it
// subscribes to by topic, in place of Update methods chosen by the
// message's type: ReceiveTopic reports whether it took msg, which renders
// the page again, and the error fails the delivery as an Update's does.
type TopicReceiver interface {
	ReceiveTopic(ctx context.Context, topic string, msg any) (bool, error)
}

// URLBinder is a component keeping URL state of its own, in place of
// @ui.URL fields. The session calls FillURL as its tag renders (first
// before it mounts), with the page's query — the route's path parameters
// are ui.PageParam(ctx) — and it reports whether that changed its state;
// SnapshotURL before an event and URLChanges after it, which writes into q
// the parameters the event changed and reports whether there was one; and
// URLParams for the query parameters it keeps in the address while it
// renders.
//
// A component that binds nothing from the URL may say so with BindsURL() bool
// (false): the session then doesn't parse the query for it.
type URLBinder interface {
	FillURL(ctx context.Context, q url.Values) bool
	SnapshotURL()
	URLChanges(q url.Values) bool
	URLParams() []string
}

// URLUpdater is a component deciding for itself, in place of Update
// methods, whether a patch keeps it: a message Route.Updates holds for its
// tag keeps the instance when TakesURL(msg) reports true; its URL state is
// then filled from the new URL first (URLBinder), and UpdateURL(ctx, msg)
// runs before it renders, an error failing the navigation as an Update's
// does. When TakesURL reports false the instance mounts again, Mount
// seeing the new URL.
type URLUpdater interface {
	TakesURL(msg any) bool
	UpdateURL(ctx context.Context, msg any) error
}

// KeyScoper is a component holding state the session can't see as props
// (exported fields): a host component's JSON object, which the engine holds
// and no struct field shows. Its KeyScope is that state, which the session
// folds into the key it groups a shared broadcast by
// (Session.InfoBatchShared) as it folds props: hashed by value, a map's
// entries in any order, within the key's budget. Two sessions whose scopes
// differ, even in a field no render shows, are never one group.
type KeyScoper interface {
	KeyScope() any
}

// GroupCall runs call once for every session of a shared broadcast batch
// (Session.InfoBatchShared) that makes it from the same place with the same
// scope, and hands each the one result: a TopicReceiver whose work is a
// function of its scope (KeyScoper) and the message alone — a host's info
// call — makes it through GroupCall from ReceiveTopic, and its instances in
// one group make it once. The comment atop broadcast.go says when sessions
// share it. Outside a shared batch, or when the session shares nothing, it
// is call(ctx).
//
// The first session to reach the call runs it, with its own ctx; the
// others wait for it and get its result and error as their own — unless
// that ctx ended before the call returned, when the next of them makes it. call must not read or
// change the session's state beyond what scope holds, and the result is
// shared: each taker must copy what it keeps.
func GroupCall(ctx context.Context, scope any, call func(context.Context) (any, error)) (any, error) {
	return groupCall(ctx, scope, call)
}

// TopicSetter is a component whose topics change whole, not only by
// Subscribe adding to them: whenever the session reads an instance's
// topics (Topics, a delivery), a list NewTopics reports (ok true) replaces
// the topics the instance subscribes to — an empty one, every topic. A
// transport resubscribing the page from Topics after each message (as it
// does for a component mounting or going) moves the page between topics.
type TopicSetter interface {
	NewTopics() (topics []string, ok bool)
}

// PropTaker is a component taking its tag's props itself, in place of the
// session setting its exported fields from them: a parent's render calls
// TakeProps with the tag's component, and it reports whether the props
// changed. A kept instance whose props didn't change renders as it did.
type PropTaker interface {
	TakeProps(from ui.Stateful) (changed bool)
}

// PropsUpdater is a PropTaker told its props changed, once, after it took
// them and before it renders; an error fails the render as an Update's
// does.
type PropsUpdater interface {
	UpdateProps(ctx context.Context) error
}
