// Package kitreg lists the ui kit's components a host page renders: the
// one list both the engine (package live/host, which renders them) and
// the schema generator (kitgen, which writes the props the vuka compiler
// checks a host template against) read, so the two can't disagree.
package kitreg

import (
	"reflect"

	"github.com/vuka-lang/ui/v2"
)

// Entry is a kit component: its tag's name, the Go type a tag's props
// fill (a struct), and, for a component that is a func taking that
// struct (ui.Link), the func; nil when the struct is the component.
type Entry struct {
	Name string
	Type reflect.Type
	Func func(props any) ui.Node
}

// Kit is every kit component a host page renders, by tag. A generic
// component is its instantiation over any: a host's rows are JSON values.
var Kit = []Entry{
	{Name: "ui.ActionMenu", Type: reflect.TypeFor[ui.ActionMenu]()},
	{Name: "ui.Alert", Type: reflect.TypeFor[ui.Alert]()},
	{Name: "ui.Badge", Type: reflect.TypeFor[ui.Badge]()},
	{Name: "ui.Button", Type: reflect.TypeFor[ui.Button]()},
	{Name: "ui.Card", Type: reflect.TypeFor[ui.Card]()},
	{Name: "ui.Checkbox", Type: reflect.TypeFor[ui.Checkbox]()},
	{Name: "ui.Choices", Type: reflect.TypeFor[ui.Choices]()},
	{Name: "ui.FormBound", Type: reflect.TypeFor[ui.FormBound]()},
	{Name: "ui.FormControl", Type: reflect.TypeFor[ui.FormControl]()},
	{Name: "ui.DataTable", Type: reflect.TypeFor[ui.DataTable[any]]()},
	{Name: "ui.Dialog", Type: reflect.TypeFor[ui.Dialog]()},
	{Name: "ui.Drawer", Type: reflect.TypeFor[ui.Drawer]()},
	{Name: "ui.Error", Type: reflect.TypeFor[ui.Error]()},
	{Name: "ui.Field", Type: reflect.TypeFor[ui.Field]()},
	{Name: "ui.Fieldset", Type: reflect.TypeFor[ui.Fieldset]()},
	{Name: "ui.Form", Type: reflect.TypeFor[ui.Form]()},
	{Name: "ui.FormElement", Type: reflect.TypeFor[ui.FormElement]()},
	{Name: "ui.Image", Type: reflect.TypeFor[ui.Image]()},
	{Name: "ui.Input", Type: reflect.TypeFor[ui.Input]()},
	{Name: "ui.FormFieldGroup", Type: reflect.TypeFor[ui.FormFieldGroup]()},
	{Name: "ui.RowForm", Type: reflect.TypeFor[ui.RowForm]()},
	{Name: "ui.FormRows", Type: reflect.TypeFor[ui.FormRows]()},
	{Name: "ui.FormLabel", Type: reflect.TypeFor[ui.FormLabel]()},
	{Name: "ui.FormLegend", Type: reflect.TypeFor[ui.FormLegend]()},
	{Name: "ui.Link", Type: reflect.TypeFor[ui.LinkProps](), Func: func(p any) ui.Node { return ui.Link(p.(ui.LinkProps)) }},
	{Name: "ui.Modal", Type: reflect.TypeFor[ui.Modal]()},
	{Name: "ui.Password", Type: reflect.TypeFor[ui.Password]()},
	{Name: "ui.Popover", Type: reflect.TypeFor[ui.Popover]()},
	{Name: "ui.Select", Type: reflect.TypeFor[ui.Select]()},
	{Name: "ui.Skeleton", Type: reflect.TypeFor[ui.Skeleton]()},
	{Name: "ui.Submit", Type: reflect.TypeFor[ui.Submit]()},
	{Name: "ui.Summary", Type: reflect.TypeFor[ui.Summary]()},
	{Name: "ui.Table", Type: reflect.TypeFor[ui.Table[any]]()},
	{Name: "ui.Tabs", Type: reflect.TypeFor[ui.Tabs]()},
	{Name: "ui.Textarea", Type: reflect.TypeFor[ui.Textarea]()},
	{Name: "ui.Tile", Type: reflect.TypeFor[ui.Tile]()},
	{Name: "ui.Toast", Type: reflect.TypeFor[ui.Toast]()},
	{Name: "ui.ToastContainer", Type: reflect.TypeFor[ui.ToastContainer]()},
}

// Unavailable are the kit's components a host page can't render, and why:
// what the compiler says of a tag naming one.
var Unavailable = map[string]string{
	"ui.ModalOf":    "it follows a ui.State, a Go value a host page has none of: use <ui.Modal open={…} onClose={…}>",
	"ui.ConfirmBox": "a dialog the page opens with ui.JS.Call(ui.ConfirmBox{…}), a Go value: use <ui.Modal> and an event",
	"ui.Notice":     "a toast the page opens with ui.JS.Call(ui.Notice{…}), a Go value: use <ui.Toast>",
	"ui.Show":       "it follows browser state, which a host page doesn't have yet",
	"ui.Lazy":       "it follows browser state, which a host page doesn't have yet",
	"ui.Teleport":   "it follows browser state, which a host page doesn't have yet",
	"ui.Temporary":  "it follows browser state, which a host page doesn't have yet",
	"ui.ShowOnce":   "it follows browser state, which a host page doesn't have yet",
	"ui.FormFor":    "a Go form binds a Go struct: declare a form field (kind form) and render it with <ui.Form for={…}>",
}

// EventArgs is how many values a component passes the handler of an event
// prop, by component and field: what its docs say it is called with (a
// pager's page number, a search box's text). One not listed passes none.
var EventArgs = map[string]int{
	"ui.DataTable.OnPage":      1,
	"ui.DataTable.OnSize":      1,
	"ui.DataTable.OnSearch":    1,
	"ui.DataTable.OnSort":      1,
	"ui.DataTable.OnSelectAll": 1,
	"ui.Table.OnSelectAll":     1,
}
