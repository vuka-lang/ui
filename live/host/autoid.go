package host

import (
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
)

// AutoIDs (vuka-lang/vuka docs/design/host-engine.md, "Props"): a prop of
// kind AutoID a tag leaves out is the operation
//
//	{"op": "autoid", "args": [{"lit": "<the call's place>"}]}
//
// the id of that tag as the compiler names its place, rendered under the
// component instance and the loop items around it: the same in every
// render, whatever else the page shows, and unique on the page. The
// operation "suffix" is ID.Suffix(part): the id, a dash and the part, empty
// for an empty id.

// instanceID is the id of the embedded instance named id, of component
// comp: what an AutoID prop its tag left out is, for the instance's life.
func instanceID(comp, id string) string {
	h := fnv.New64a()
	fmt.Fprint(h, comp+"|"+id)
	return "vk-" + strconv.FormatUint(h.Sum64(), 36)
}

// withAutoIDs is state with each AutoID prop that is empty set to the
// instance's id; state itself when it has none to fill.
func (h *HostComponent) withAutoIDs(state map[string]any) map[string]any {
	if h.def == nil || !h.def.Embedded {
		return state
	}
	out, copied := state, false
	for name, f := range h.def.State {
		if !f.AutoID {
			continue
		}
		if s, _ := state[name].(string); s != "" {
			continue
		}
		if !copied {
			out, copied = make(map[string]any, len(state)+1), true
			for k, v := range state {
				out[k] = v
			}
		}
		out[name] = instanceID(h.def.Name, h.ID())
	}
	return out
}

// autoID is the id of the tag at site in this render.
func (r *renderer) autoID(site string) string {
	var b strings.Builder
	b.WriteString(site + "|" + r.id)
	for _, v := range r.vars {
		j, _ := marshal(v.item)
		b.WriteString("|" + v.name + "=" + string(j))
	}
	key := b.String()
	h := fnv.New64a()
	fmt.Fprint(h, key)
	id := "vk-" + strconv.FormatUint(h.Sum64(), 36)
	if r.got != nil {
		n, _ := r.got["$autoid:"+id].(int)
		r.got["$autoid:"+id] = n + 1
		if n > 0 {
			id += "-" + strconv.Itoa(n)
		}
	}
	return id
}
