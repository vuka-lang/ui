package ui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
)

// Teleport renders its children where they are written and has the live
// runtime move them to the end of <body>, or of the element To names, as
// Vue's <Teleport> and React's createPortal do. A fixed overlay — a modal's
// backdrop, a toast, a menu — written inside an ancestor that clips it
// (mask-image, transform, filter, contain, overflow with backdrop-filter)
// escapes it, and its z-index is no longer bound by the ancestor's stacking
// context:
//
//	<ui.Teleport>
//		<div class="fixed inset-0 z-50">…</div>
//	</ui.Teleport>
//
//	<ui.Teleport to="#overlays">…</ui.Teleport>
//
// The children are the page's markup as any other: the same scope, state,
// handlers and form (a model= in them binds to the enclosing for={Form}).
// The runtime keeps treating them as written in place: live patches apply
// to them where they were moved, a re-render never moves them back, and
// they go when the server stops rendering the Teleport. An event in them
// reaches vuka's handlers on the Teleport's ancestors (an onKeyDown on the
// page), a command's ref finds them in their component, and their fields
// stay in the form around the Teleport (the runtime sets their form
// attribute). The DOM's own bubbling — a script's listener — follows where
// they are, at the end of the target. A focused field keeps its focus and
// what it shows when moved, and across patches.
//
// Without JavaScript, and until the runtime starts, the children show in
// place. The element is a <vk-teleport> with display: contents, so in place
// it doesn't affect the layout. A component can teleport itself: a
// Teleport as the root of its markup moves all of it.
type Teleport struct {
	// To is where the children go: "body" (the default) or "#id", an element
	// the layout owns. Until an element with that id is in the page the
	// children stay in place.
	To string
	// ID is the element's id, a key that keeps a teleport the same element
	// when the teleports around it come and go. Optional.
	ID       string
	Children Node
}

func (t Teleport) View() Node {
	to, ok := t.to()
	if !ok {
		return Try(nil, fmt.Errorf("ui: Teleport's to is %q: body or #id", t.To))
	}
	attrs := make([]Attr, 0, 3)
	if t.ID != "" {
		attrs = append(attrs, Attr{Name: "id", Value: t.ID})
	}
	attrs = append(attrs, Attr{Name: "data-vk-teleport", Value: to}, Attr{Name: "style", Value: "display: contents"})
	return El("vk-teleport", attrs, t.Children)
}

// to is where the children go, and whether To is valid.
func (t Teleport) to() (string, bool) {
	to := t.To
	if to == "" {
		to = "body"
	}
	if to != "body" && (len(to) < 2 || to[0] != '#' || strings.ContainsAny(to, " \t\n\"'")) {
		return "", false
	}
	return to, true
}

// teleportShell is a Teleport's element as the statics of a tree: its start
// tag and its end tag, and their key.
type teleportShell struct {
	key     uint64
	statics []string
}

var teleportShells sync.Map // teleportPlace → teleportShell

type teleportPlace struct{ id, to string }

const teleportEnd = "</vk-teleport>"

// shell is the element around the children, as View renders it, for a tree
// whose statics it is (treeBuilder.teleportTree); false when To is invalid.
// The element depends on ID and To alone, so a shell is rendered once.
func (t Teleport) shell() (teleportShell, bool) {
	to, ok := t.to()
	if !ok {
		return teleportShell{}, false
	}
	place := teleportPlace{t.ID, to}
	if s, ok := teleportShells.Load(place); ok {
		return s.(teleportShell), true
	}
	h, err := String(context.Background(), Teleport{To: to, ID: t.ID}.View())
	start, cut := strings.CutSuffix(h, teleportEnd)
	if err != nil || !cut {
		return teleportShell{}, false
	}
	statics := []string{start, teleportEnd}
	s, _ := teleportShells.LoadOrStore(place, teleportShell{key: staticsKey(statics), statics: statics})
	return s.(teleportShell), true
}

func (t Teleport) Render(ctx context.Context, w io.Writer) error { return t.View().Render(ctx, w) }
