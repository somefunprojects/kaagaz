package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The right-click menu is open; the person presses enter (to pick the row,
// as menus elsewhere let them) and holds it a moment. The press closes the
// menu and does nothing else (menu.go); its repeats, while enter is still
// down, are the same key pressed while a box was open and must not put
// blank lines into the file.
func TestZZRevHeldEnterThatClosedTheMenu(t *testing.T) {
	r := newDefRig(t)
	r.rpress(r.point("Helper"))
	r.frame()
	if r.menu() == nil {
		t.Fatal("premise: no menu")
	}
	text := r.text()
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEnter})
	r.frame()
	if r.menu() != nil {
		t.Fatal("premise: enter did not close the menu")
	}
	for range 3 {
		r.w.Event(r.h, port.KeyEvent{Key: port.KeyEnter, Repeat: true})
		r.frame()
	}
	if got := r.text(); got != text {
		t.Errorf("held enter after it closed the menu changed the file: %d bytes, was %d", len(got), len(text))
	}
}
