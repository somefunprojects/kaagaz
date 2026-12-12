//go:build darwin && !ios

package giosurface

import (
	"reflect"
	"testing"
)

// macOS's notes (R46), without a display: a press in a view is noted before
// AppKit moves the first responder (dtvGoPressed), a window that resigns
// key forgets what was noted (dtvGoKey), a host Focus in a key window is
// noted and undone if AppKit refuses it, Blur and hiding forget.
func TestDarwinFocusCauseNotes(t *testing.T) {
	var l causeLog
	v, n, m := testView(ViewOptions{OnFocus: l.on}, true)
	v.captured()
	d := darwinView{v}
	last := func() FocusCause { return gainLose(v, n, m, &l) }

	pressed(v)
	keyChanged(v, true) // the press activated the window
	if c := last(); c != FocusPress {
		t.Errorf("press into an inactive window's view: %v, want press", c)
	}
	keyChanged(v, true)
	if c := last(); c != FocusReactivate {
		t.Errorf("window became key: %v, want reactivate", c)
	}
	pressed(v)
	keyChanged(v, false)
	if c := last(); c != FocusReactivate {
		t.Errorf("press noted, window resigned key: %v, want reactivate", c)
	}
	// dtv_focus refuses a view it does not know (here: every view): the
	// note it made is undone, what was noted before stays.
	pressed(v)
	d.focus(false)
	if c := last(); c != FocusPress {
		t.Errorf("press, then a refused Focus: %v, want press", c)
	}
	pressed(v)
	d.blur()
	if c := last(); c != FocusReactivate {
		t.Errorf("press noted, then Blur: %v, want reactivate", c)
	}
	pressed(v)
	d.setHidden(true)
	if c := last(); c != FocusReactivate {
		t.Errorf("press noted, then hidden: %v, want reactivate", c)
	}
	pressed(nil) // a view already gone
	keyChanged(nil, true)
}

// A press outside every view reaches OnHostPress (dtvGoHostPressed, through
// the main queue); one for a view already gone is dropped.
func TestDarwinHostPressReported(t *testing.T) {
	n := 0
	v, _, m := testView(ViewOptions{OnHostPress: func() { n++ }}, true)
	views.Lock()
	if views.byID == nil {
		views.byID, views.byPtr = map[uint64]*View{}, map[uintptr]*View{}
	}
	views.byID[v.id] = v
	views.Unlock()
	defer func() {
		views.Lock()
		delete(views.byID, v.id)
		views.Unlock()
	}()
	hostPressedID(v.id)
	hostPressedID(v.id + 1000)
	m.turn()
	if n != 1 {
		t.Errorf("host presses told %d, want 1", n)
	}
}

// A click on a host widget takes the keyboard from the view (blurred by the
// host), and a press in the view gives it back, both before the main loop
// reads the platform (it was busy drawing): the host hears the loss and the
// press, not nothing (macOS guest, miniharness "zz2 quick click"). Without a
// press between, a read that finds the view owning as told stays silent.
func TestDarwinPressAfterUnreadLossIsTold(t *testing.T) {
	var l causeLog
	v, n, m := testView(ViewOptions{OnFocus: l.on}, true)
	v.captured()
	n.own(true)
	v.focusMoved()
	m.turn()     // told: has it
	n.own(false) // the host's blur: not read yet
	v.focusMoved()
	pressed(v) // the press, before AppKit makes the view first responder
	n.own(true)
	m.turn()
	want := causeLog{has: []bool{true, false, true}, cause: []FocusCause{FocusReactivate, FocusLost, FocusPress}}
	if !reflect.DeepEqual(l, want) {
		t.Errorf("reports %v %v, want %v %v", l.has, l.cause, want.has, want.cause)
	}
	v.focusMoved()
	m.turn()
	if len(l.has) != 3 {
		t.Errorf("an unchanged read after it reported %v %v", l.has[3:], l.cause[3:])
	}
	// The press did not give it back (refused): the loss alone.
	n.own(false)
	pressed(v)
	m.turn()
	if len(l.has) != 4 || l.has[3] || l.cause[3] != FocusLost {
		t.Errorf("press that did not take: reports %v %v, want one more loss", l.has, l.cause)
	}
}
