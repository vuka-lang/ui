package live

import (
	"context"

	"github.com/vuka-lang/ui/v2"
)

// ResultEvents is a NamedEvents whose handlers return a result besides an
// error, as a Go Push step's handler returning a value does: a host
// component's, whose host's reply carries it. The session asks it before
// EventByName; a nil EventResultFunc falls back to EventByName.
type ResultEvents interface {
	EventResultByName(name string) EventResultFunc
}

// EventResultFunc is a handler taking the event whole and returning its
// result as the runtime takes a push's ({"value": …}, {"fields": …}), or
// nil for none; it is the patch's Result, a push's Success's ui.Result.
type EventResultFunc func(ctx context.Context, ev ui.Event) (any, error)
