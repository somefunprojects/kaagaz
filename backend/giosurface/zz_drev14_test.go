package giosurface

import "testing"

// d-rev14, under the platform's truth (d-truth): a Blur (or hide) of a view
// that does not have the keyboard, then Focus while the window is inactive
// (first responder only, no cause noted), then the window becomes key: the
// view has the keyboard, and the host is told so, as a FocusReactivate.
func TestDRev14FocusInInactiveWindowAfterBlurIsTold(t *testing.T) {
	for _, away := range []string{"blur", "hide"} {
		var l causeLog
		v, p, m := truthView(t, true, l.on)
		if away == "blur" {
			v.Blur()
		} else {
			v.SetHidden(true)
			v.SetHidden(false)
		}
		drain(m)
		v.Focus() // window not key: first responder only
		drain(m)
		if !p.first || p.owning() || len(l.has) != 0 {
			t.Fatalf("%s: focus not applied (first %v), or told %v", away, p.first, l.has)
		}
		p.setKey(true) // the window becomes key: the view has the keyboard
		drain(m)
		if len(l.has) != 1 || !l.has[0] || l.cause[0] != FocusReactivate {
			t.Errorf("%s: view has the keyboard, host told %v %v", away, l.has, l.cause)
		}
	}
}
