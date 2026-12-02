package ui

import "context"

// ReadPersonal records that the render of ctx read a value that is one
// viewer's alone — a template variable whose processor reads who the
// visitor is, a token of their browser: a live session renders the
// instance making the read on its own, never sharing a broadcast render
// with other sessions, nor taking one. It does nothing outside a live
// render.
func ReadPersonal(ctx context.Context) {
	if h, ok := liveHost(ctx).(interface{ PersonalRead() }); ok {
		h.PersonalRead()
	}
}
