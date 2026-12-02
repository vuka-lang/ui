package ui

import (
	"context"
	"strings"
)

// AttrHTML is attribute name of an element of tag set to v, with its
// leading space, exactly as a Go component writes it: nothing for nil and
// false, the name alone for true, else name="value" with the value escaped
// and, in a URL attribute, sanitized; a class or style value as the class
// and style attributes take it (Class, Style, ui.CSSVars). An engine
// rendering markup for another language writes its attributes with it, so
// they match a Go component's byte for byte. An error for a name the
// renderer refuses.
func AttrHTML(tag, name string, v any) (string, error) {
	var b strings.Builder
	h := HTMLRenderer{w: &b, ctx: context.Background()}
	if err := h.attrNamed(tag, nil, Attr{Name: name, Value: v}); err != nil {
		return "", err
	}
	h.flush()
	return b.String(), nil
}
