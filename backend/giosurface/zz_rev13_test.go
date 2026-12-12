package giosurface

import "testing"

// rev13, under the platform's truth (d-truth). A press's settle is queued;
// the host's Blur is applied before it runs, then the host's Focus is
// refused (the window will not hand the keyboard over). The view never had
// the keyboard when a settle read it: nothing is told.
func TestRev13RefusedFocusDoesNotLiftHold(t *testing.T) {
	var l causeLog
	v, p, m := truthView(t, true, l.on)
	p.press() // its settle is queued
	v.Blur()  // applied now
	p.refuse = true
	v.Focus() // applied now, refused
	drain(m)
	if len(l.has) != 0 {
		t.Errorf("told %v %v: a gain for a take the blur overtook, after a refused focus", l.has, l.cause)
	}
}

// Same, but the Focus succeeds after the blur was settled: the keyboard is
// the host's Focus's, and the gain told says FocusHost, not the overtaken
// press.
func TestRev13RetakeCauseAfterHold(t *testing.T) {
	var l causeLog
	v, p, m := truthView(t, true, l.on)
	p.press()
	v.Blur()
	drain(m) // blur applied, both settles find no owner
	v.Focus()
	drain(m)
	if len(l.has) != 1 || !l.has[0] || l.cause[0] != FocusHost {
		t.Errorf("told %v %v, want one gain (FocusHost)", l.has, l.cause)
	}
}
