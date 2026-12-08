package host

import "github.com/vuka-lang/ui/v2"

// TIcon is a built-in icon, rendered by ui.Icon (vuka-lang/vuka
// docs/design/host-engine.md, "Icons"), so the markup is the Go kit's:
//
//	{"t":"icon", "name":"x", "class":"size-4"}   (class optional)
const TIcon = "icon"

func init() {
	nodeFields[TIcon] = struct{ required, optional []string }{[]string{"t", "name"}, []string{"class"}}
}

func (r *renderer) icon(d *Dyn) (any, error) {
	var class []string
	if d.Class != "" {
		class = []string{d.Class}
	}
	t, err := ui.BuildTree(r.context(), ui.Icon(d.Name, class...), false)
	if err != nil {
		return nil, &RenderError{"icon " + d.Name, err}
	}
	return t, nil
}
