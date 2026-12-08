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
