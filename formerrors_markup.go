package ui

import (
	"context"

	"github.com/vuka-lang/ui/v2/forms"
)

// The markup a form shows its errors with, for renderers that keep a
// form's errors themselves — a host component's form, whose fields are a
// host's (package live/host) — so that they read exactly as a struct
// form's do: the same elements, classes, ids, words and runtime hooks.

// FieldErrorNode is a field's error as a form shows it: a paragraph whose
// id is the control's id and "-error" (what the control's
// aria-describedby names), key its message key (data-vk-error), and
// message the message, after "Error:" for screen readers only.
func FieldErrorNode(ctx context.Context, id, key, message string) Node {
	return fieldErrorEl(ctx, "vk-field__error", id, key, message)
}

func fieldErrorEl(ctx context.Context, class, id, key, message string) Node {
	return El("p", []Attr{{"class", class}, {"id", id}, {"data-vk-error", key}},
		El("span", []Attr{{"class", "vk-sr-only"}}, Text(tr(ctx, "form.error"))), Text(" "+message))
}

// FormSummaryNode is a form's error summary as a failed submit shows it:
// title ("There is a problem" when empty, in the visitor's language), then
// each item, linking to its field's control (an item without an Href is
// the form's own). formID is the form's identity, its data-vk-form: the
// summary's id is formID + "-summary", where the runtime moves focus
// after the submit.
func FormSummaryNode(ctx context.Context, formID, title string, items []SummaryItem) Node {
	return summaryEl(ctx, "vk-summary", formID, title, items)
}

func summaryEl(ctx context.Context, class, formID, title string, items []SummaryItem) Node {
	var lis []Node
	for _, it := range items {
		if it.Href == "" {
			lis = append(lis, El("li", nil, Text(it.Text)))
			continue
		}
		lis = append(lis, El("li", nil, El("a", []Attr{{"href", it.Href}}, Text(it.Text))))
	}
	attrs := []Attr{{"class", class}, {"id", formID + "-summary"}, {"tabindex", "-1"}, {"autofocus", true}, {"data-vk-summary", true}}
	return El("div", attrs,
		El("div", []Attr{{"role", "alert"}},
			El("h2", []Attr{{"class", "vk-summary__title"}}, Text(cmpOr(title, tr(ctx, "form.problem")))),
			El("ul", []Attr{{"class", "vk-summary__list"}}, lis...)))
}

// FormErrorText is the message of an error given as key, the way a form
// resolves the message of forms.Errorf or SetError: the app's catalogue's
// text for the key in the visitor's language, else the key itself.
func FormErrorText(ctx context.Context, key string) string {
	return forms.Text(messageCtx(ctx), forms.Error{Key: key}, "")
}
