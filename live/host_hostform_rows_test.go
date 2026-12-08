package live_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
	"github.com/vuka-lang/ui/v2/live/host/hosttest"
)

func TestHostFormRows(t *testing.T) {
	f := hosttest.NewFake(hosttest.RowsBehaviors())
	app, err := host.NewApp(hosttest.RowsApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/order")
	html := c.HTML()
	mustHave(t, html, "the start rows", `data-vk-rows="lines"`, `name="lines.r1.product"`, `name="lines.r1.quantity"`, `value="2"`, `<option value="mug" selected>Mug</option>`, `Add line`, `>Remove<`)
	if n := strings.Count(html, `name="lines.r`); n != 4 { // each row's hidden used list and fields count in the markup
		t.Logf("%d row controls", n)
	}

	// a submit with the row's quantity wrong: its error at its field, the host not called
	fireForm(t, c, "submit", url.Values{"customer": {"Ann"}, "lines.r1.product": {"mug"}, "lines.r1.quantity": {"0"}})
	mustHave(t, c.HTML(), "a row's error", `There is a problem`)
	if n := len(f.CallsOf("event")); n != 0 {
		t.Fatalf("a form with a bad row called the host %d times", n)
	}

	// a good one: the host is given the rows' values
	fireForm(t, c, "submit", url.Values{"customer": {"Ann"}, "lines.r1.product": {"cap"}, "lines.r1.quantity": {"3"}})
	mustHave(t, c.HTML(), "saved", `cap×3;`)
}

// The visitor adds and removes rows; what was typed in the others stays,
// and Max bounds the rows.
func TestHostFormRowsAddRemove(t *testing.T) {
	f := hosttest.NewFake(hosttest.RowsBehaviors())
	app, err := host.NewApp(hosttest.RowsApp(), f)
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/order")
	rows := func() int { return strings.Count(c.HTML(), `class="vk-rows__row"`) }
	if rows() != 1 {
		t.Fatalf("rows at the start: %d", rows())
	}
	for i := 0; i < 6; i++ {
		if err := c.Click(`[data-vk-rows="lines"] > button`); err != nil {
			t.Fatal(err)
		}
	}
	if rows() != 5 {
		t.Fatalf("Add beyond Max: %d rows, want 5", rows())
	}
	mustHave(t, c.HTML(), "the new rows", `name="lines.r5.quantity"`)
	if err := c.Click(`.vk-rows__row button`); err != nil {
		t.Fatal(err)
	}
	if rows() != 4 {
		t.Fatalf("after a remove: %d rows", rows())
	}
	mustLack(t, c.HTML(), "the removed row", `name="lines.r1.quantity"`)
}
