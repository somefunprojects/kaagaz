package giosurface

import "testing"

// D fix 11, under the platform's truth (d-truth): after any host sequence
// in one turn, posted off the main thread, the host was last told what the
// platform holds once the queue is drained, and never the same state twice.
func TestDFix11StaleKeysOnApplied(t *testing.T) {
	type step func(v *View)
	blur, focus := (*View).Blur, (*View).Focus
	hide := func(v *View) { v.SetHidden(true) }
	show := func(v *View) { v.SetHidden(false) }
	for _, c := range []struct {
		name  string
		steps []step
		owns  bool // the platform owns the keyboard at the end
	}{
		{"Blur Focus", []step{blur, focus}, true},
		{"Blur Restore", []step{blur, (*View).Restore}, true},
		{"Blur Focus Blur", []step{blur, focus, blur}, false},
		{"hide show", []step{hide, show}, true},
		{"hide show Focus", []step{hide, show, focus}, true},
		{"hide Focus", []step{hide, focus}, false},
		{"Close", []step{(*View).Close}, false},
	} {
		var l causeLog
		v, p, m := truthView(t, false, l.on)
		p.press() // the person's take; its settle is queued
		for _, s := range c.steps {
			s(v)
		}
		drain(m)
		for i := 1; i < len(l.has); i++ {
			if l.has[i] == l.has[i-1] {
				t.Errorf("%s: told %v: the same state twice", c.name, l.has)
			}
		}
		last := len(l.has) > 0 && l.has[len(l.has)-1]
		if p.owning() != c.owns || last != c.owns {
			t.Errorf("%s: platform owns %v (want %v), host last told %v %v", c.name, p.owning(), c.owns, l.has, l.cause)
		}
	}
}
