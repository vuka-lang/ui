package host

import "testing"

// What a host hands back as Kept comes back with the next call's revision,
// and an idle page lets go of it.
func TestKeptTravelsWithTheRevision(t *testing.T) {
	h := &HostComponent{def: &Component{Name: "p"}}
	h.tookRev(7, "kept")
	if r := h.revision(); r.Rev != 7 || r.Kept != "kept" {
		t.Fatalf("revision: %+v", r)
	}
	h.TrimKept()
	if r := h.revision(); r.Rev != 0 || r.Kept != nil {
		t.Fatalf("after trim: %+v", r)
	}
}
