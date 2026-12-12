package giosurface

import (
	"reflect"
	"testing"
)

type causeLog struct {
	has   []bool
	cause []FocusCause
}

func (l *causeLog) on(has bool, c FocusCause) {
	l.has = append(l.has, has)
	l.cause = append(l.cause, c)
}

// gainLose has the platform give the view the keyboard and take it back,
// a settle after each: the cause told for the gain.
func gainLose(v *View, n *fakeNative, m *fakeMain, l *causeLog) FocusCause {
	n.own(true)
	v.focusMoved()
	m.turn()
	n.own(false)
	v.focusMoved()
	m.turn()
	return l.cause[len(l.cause)-2]
}

// R46: a report names the cause the platform noted before it moved the
// keyboard; a gain with none noted is a reactivation, a loss is FocusLost.
// A note is consumed by the settle after it, told or not.
func TestViewFocusCauseReported(t *testing.T) {
	var l causeLog
	v, n, m := testView(ViewOptions{OnFocus: l.on}, true)
	v.captured()
	gainLose(v, n, m, &l) // nothing noted: the window came back
	for _, c := range []FocusCause{FocusPress, FocusHost, FocusKeyboard} {
		v.noteCause(c)
		gainLose(v, n, m, &l)
	}
	gainLose(v, n, m, &l) // the keyboard noted earlier was taken by its own report
	want := causeLog{
		has:   []bool{true, false, true, false, true, false, true, false, true, false},
		cause: []FocusCause{FocusReactivate, FocusLost, FocusPress, FocusLost, FocusHost, FocusLost, FocusKeyboard, FocusLost, FocusReactivate, FocusLost},
	}
	if !reflect.DeepEqual(l, want) {
		t.Errorf("reports %v %v, want %v %v", l.has, l.cause, want.has, want.cause)
	}
	// A note followed by a settle that finds the view without the keyboard
	// (the take failed, unnoticed) is gone by the next gain.
	v.noteCause(FocusPress)
	v.focusMoved()
	m.turn()
	if c := gainLose(v, n, m, &l); c != FocusReactivate {
		t.Errorf("gain after a note the platform did not act on: %v, want reactivate", c)
	}
}

// A reactivation never replaces a press, host call or key noted before it
// (a click into an inactive window's view activates the window too); they
// replace it. undoNote puts back what a take that failed replaced, and
// clearCause forgets what a window that went away left noted.
func TestViewFocusCauseNotes(t *testing.T) {
	var l causeLog
	v, n, m := testView(ViewOptions{OnFocus: l.on}, true)
	v.captured()
	gain := func() FocusCause { return gainLose(v, n, m, &l) }
	v.noteCause(FocusPress)
	v.noteCause(FocusReactivate)
	if c := gain(); c != FocusPress {
		t.Errorf("press then reactivation: %v, want press", c)
	}
	v.noteCause(FocusReactivate)
	v.noteCause(FocusHost)
	if c := gain(); c != FocusHost {
		t.Errorf("reactivation then host: %v, want host", c)
	}
	prev := v.noteCause(FocusPress)
	v.undoNote(v.noteCause(FocusHost)) // a host take that failed
	if c := gain(); c != FocusPress || prev != FocusLost {
		t.Errorf("press, then a failed host take: %v (prev %v), want press", c, prev)
	}
	v.noteCause(FocusHost)
	v.clearCause()
	if c := gain(); c != FocusReactivate {
		t.Errorf("host noted, then the window went away: %v, want reactivate", c)
	}
}

// OnHostPress goes through the queue OnFocus reports go through, in the
// order the platform hands them over: a press on the host side that brings
// the window back is heard before the retake it caused (R46). Nothing is
// told once the view is closed.
func TestViewHostPressOrderedWithFocus(t *testing.T) {
	var got []string
	v, n, m := testView(ViewOptions{
		OnFocus:     func(has bool, c FocusCause) { got = append(got, c.String()) },
		OnHostPress: func() { got = append(got, "host-press") },
	}, true)
	v.captured()
	v.hostPressed()
	n.own(true)
	v.focusMoved()
	m.turn()
	n.own(false)
	v.focusMoved()
	v.hostPressed()
	m.turn()
	want := []string{"host-press", "reactivate", "lost", "host-press"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("told %v, want %v", got, want)
	}
	got = nil
	v.Close()
	v.hostPressed()
	m.turn()
	if len(got) != 0 {
		t.Errorf("after Close: told %v", got)
	}
	testView(ViewOptions{}, true) // no OnHostPress: nothing to call
}
