package host

import (
	"reflect"

	"github.com/vuka-lang/ui/v2"
	"github.com/vuka-lang/ui/v2/live/host/internal/kitreg"
)

// KitProp is a prop of a component AddKit adds: its name, field and kind,
// and an event prop's args.
type KitProp struct {
	Name, Field, Kind string
	Args              int
}

// AddKit adds to the kit a component the real kit has no instance of — a
// stateful one, of a Go type embedding ui.Live — for a test of how the
// engine renders one.
func AddKit(name string, typ reflect.Type, children bool, props ...KitProp) {
	c := &kitComp{Name: name, Children: children, entry: kitreg.Entry{Name: name, Type: typ}}
	for _, p := range props {
		c.Props = append(c.Props, &kitProp{Name: p.Name, Field: p.Field, Kind: p.Kind, Args: p.Args})
	}
	c.props = indexProps(c.Props)
	c.state = reflect.PointerTo(typ).Implements(reflect.TypeFor[ui.Stateful]())
	kit()[name] = c
}
