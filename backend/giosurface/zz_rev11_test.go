package giosurface

import "testing"

// Review 11 (d-rev11): Blur then Focus in one host turn. On Linux the
// view's ops are posted (onMain false), so the two coalesce into one focus
// op, the blur is never applied, and a view that holds the keyboard
// already is not moved (take returns at dtx_has_focus): no loss, no new
// gain. A gain posted before the Blur, from the take the person made, is
// then dropped as stale although the keyboard never went away and the
// host's later Focus asked for exactly this owner: the host is never told
// the view has the keyboard.
func TestRev11BlurFocusCoalescedKeepsGain(t *testing.T) {
	var l causeLog
	v, p, m := truthView(t, false, l.on)
	p.press() // the person's press in the view; its settle is queued
	v.Blur()  // the host, in one turn, before the settle
	v.Focus() //   runs
	drain(m)
	if !v.Focused() || !p.owning() {
		t.Fatal("view should hold the keyboard")
	}
	if len(l.has) != 1 || !l.has[0] {
		t.Errorf("view holds the keyboard (Focused) but the host heard %v %v; want one gain", l.has, l.cause)
	}
}
