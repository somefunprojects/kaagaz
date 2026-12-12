package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The Keys tab takes the keys (its filter, scroll and esc). With nothing
// typed in its filter, esc goes back to the file it came from (keystab.go).
// Held, that esc's repeats then land in the file: they must not clear the
// selection the person had there (the same rule as a box: a key pressed
// while a surface that takes the keys was showing does nothing once it is
// gone, until its key-up or another key).
func TestZZRevHeldEscThatLeftTheKeysTab(t *testing.T) {
	r := newDefRig(t)
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: r.point("Helper"), Clicks: 2})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: r.point("Helper")})
	r.frame()
	sel := r.selected()
	if sel == "" {
		t.Fatal("premise: no selection")
	}
	r.w.openKeys(r.h)
	r.frame()
	if r.w.keysFocused() == nil {
		t.Fatal("premise: the Keys tab does not have the keys")
	}
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	r.frame()
	if r.w.keysFocused() != nil {
		t.Fatal("premise: esc did not leave the Keys tab")
	}
	if got := r.selected(); got != sel {
		t.Fatalf("premise: back in the file, selection %q, was %q", got, sel)
	}
	for range 3 {
		r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape, Repeat: true})
		r.frame()
	}
	if got := r.selected(); got != sel {
		t.Errorf("held esc after it left the Keys tab changed the selection: %q, was %q", got, sel)
	}
}
