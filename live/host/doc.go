// Package host is the engine side of host components (vuka-lang/vuka
// docs/design/host-engine.md): live components whose state is a JSON
// object, whose markup is the template IR the vuka compiler emits for a
// host build, and whose behaviour — mount, events, topic messages,
// unmount — runs in a host process behind a HostBridge.
//
// The engine renders, diffs and fans out; the host never does. A
// HostComponent's Render executes its IR into the engine's own render
// tree (ui.TreeNode), so a session diffs, interns and shares it as it does
// a Go component's; its events arrive by name (live.NamedEvents), its
// messages by topic (live.TopicReceiver), its URL-bound fields through
// live.URLBinder, and the manifest's key makes it a live.BroadcastKeyer.
//
// A manifest's templates are the host build's stateless template
// components: a tree's call node renders one as a tree of its own, its
// statics the template's whatever calls it, its args and children read in
// the caller's scope (template.go). An island node places a browser
// component the host build's islands directory holds, rendering the host
// element ui.MountIsland renders for a Go page's island; the manifest's
// islands name the directory they are built into (island.go).
//
// The package is transport-free: the protocol client speaking HostBridge
// over a socket belongs to the serving binary, and tests use
// hosttest.Fake. App registers a Manifest's routes for sessions built
// the way package live's tests build them.
package host
