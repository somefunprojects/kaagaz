package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A held esc closing a breadcrumb or outline dropdown must do nothing once the
// dropdown is gone until key-up or another key: it must not clear the file's
// selection behind it.
func TestZZHydHeldEscClosingDropdownLeavesSelection(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(5) // inside func Width()
	pos := w.cur.ed.Selections().Main().Head
	w.cur.ed.SelectRange(paneHost{s.h}, pos, pos+4)
	s.settle()
	sel := w.cur.ed.Selections().Main()
	if sel.Empty() {
		t.Fatal("premise: expected non-empty selection")
	}

	if !w.Run(s.h, CmdOutline) || !w.dropdown.open() {
		t.Fatal("premise: outline dropdown did not open")
	}
	s.frame()

	// Press and hold esc: the first closes the dropdown; the repeat must not
	// reach the file and clear its selection.
	w.Event(s.h, port.KeyEvent{Key: port.KeyEscape})
	s.frame()
	if w.dropdown.open() {
		t.Fatal("premise: esc did not close dropdown")
	}
	w.Event(s.h, port.KeyEvent{Key: port.KeyEscape, Repeat: true})
	s.settle()

	if got := w.cur.ed.Selections().Main(); got != sel {
		t.Errorf("held esc after closing dropdown cleared selection: got %+v, want %+v", got, sel)
	}
}
