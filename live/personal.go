package live

// PersonalRead records that the instance's render read a value of one
// viewer alone (ui.ReadPersonal): like a form, it makes the render the
// session's own, which no broadcast render shares (broadcastKey) and no
// session takes from another's (renderShared).
func (sc *scope) PersonalRead() {
	sc.in.effects++
	if sc.push {
		return
	}
	sc.in.private = true
	if sc.in.s.frag != nil {
		sc.in.s.refuseShared("a personal template variable")
	}
}
