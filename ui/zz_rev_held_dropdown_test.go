package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A breadcrumb dropdown is open over the file, which has a selection. The
// person presses esc and holds it a moment: the press closes the dropdown
// "and nothing else that esc does" (frame.go); its repeats are the same key
// pressed while a list was open and must not then clear the selection (as
// esc held through the comment box's close keeps it: keys_held_test.go).
func TestZZRevHeldEscThatClosedADropdown(t *testing.T) {
	r := newDefRig(t)
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: r.point("Helper"), Clicks: 2})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: r.point("Helper")})
	r.frame()
	sel := r.selected()
	if sel == "" {
		t.Fatal("premise: no selection")
	}
	r.w.openDrop(r.h, r.w.cfg.Root)
	r.frame()
	if !r.w.dropdown.open() {
		t.Fatal("premise: no dropdown")
	}
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	r.frame()
	if r.w.dropdown.open() {
		t.Fatal("premise: esc did not close the dropdown")
	}
	for range 3 {
		r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape, Repeat: true})
		r.frame()
	}
	if got := r.selected(); got != sel {
		t.Errorf("held esc after it closed the dropdown changed the selection: %q, was %q", got, sel)
	}
}
