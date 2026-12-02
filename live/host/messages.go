package host

import (
	"context"
	"fmt"
	"slices"

	"github.com/vuka-lang/ui/v2"
)

// Flash messages (vuka-lang/vuka docs/design/host-engine.md,
// "Clarifications"): what a Go page's web.Flash and its template
// variable messages are, for a host's pages. A result of event, info,
// update, guard or request may carry "flash": [{"level", "text"}, …]; the
// engine adds each to the visitor's messages as web.Flash does — over
// HTTP a signed cookie the next page reads, on a live page the
// connection's messages — and every tree reads them by the bare path
// messages, as a Go template reads the variable: a list of {"level",
// "text"}, each shown once. A component declaring a field named messages
// reads its own field instead.

// Flash is one flash message: Level, the app's own word ("info",
// "success", "warning", "error"), and Text.
type Flash struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

// EngineVars are the template variables the engine gives every host
// tree beyond its state: read by a bare path whose first segment no
// field of the state (no param of a template) and no loop names.
var EngineVars = []string{"messages"}

func isEngineVar(name string) bool { return slices.Contains(EngineVars, name) }

// varValuer is what keeps a render's template variables (ui.VarSourceOf)
// when it reads them for a renderer outside Go code: package web's.
type varValuer interface {
	VarValue(ctx context.Context, name string) (any, error)
}

// flasher is what keeps a request's or a live page's messages
// (ui.VarSourceOf): package web's, which web.Flash adds to.
type flasher interface {
	Flash(ctx context.Context, level, text string) error
}

// engineVar is the engine's template variable name for the render of
// ctx, as JSON: nil when ctx keeps no variables, or the read failed.
func engineVar(ctx context.Context, name string) any {
	if ctx == nil {
		return nil
	}
	src, ok := ui.VarSourceOf(ctx).(varValuer)
	if !ok {
		return nil
	}
	v, err := src.VarValue(ctx, name)
	if err != nil || v == nil {
		return nil
	}
	c, err := Canon(v)
	if err != nil {
		return nil
	}
	return c
}

// AddFlash adds a result's flash messages to the visitor's, with the
// context of the call the result answered: an error when there are
// messages and ctx keeps none (no engine serving it, or one without
// messages), or a message without a level or text.
func AddFlash(ctx context.Context, msgs []Flash) error {
	if len(msgs) == 0 {
		return nil
	}
	for i, m := range msgs {
		if m.Level == "" || m.Text == "" {
			return fmt.Errorf("host: flash[%d]: a message has a level and a text: %+v", i, m)
		}
	}
	f, ok := ui.VarSourceOf(ctx).(flasher)
	if !ok {
		return fmt.Errorf("host: a result carries flash messages, and nothing here keeps them")
	}
	for _, m := range msgs {
		if err := f.Flash(ctx, m.Level, m.Text); err != nil {
			return err
		}
	}
	return nil
}
