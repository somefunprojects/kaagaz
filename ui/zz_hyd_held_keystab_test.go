package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A held esc leaving the Keys tab must do nothing once back in the file until
// key-up or another key: it must not clear the file's selection behind it.
func TestZZHydHeldEscClosingKeysTabLeavesSelection(t *testing.T) {
	w, s, _ := newSearch(t)
	s.settle()
	w.cur.ed.SelectRange(paneHost{s.h}, 0, 5)
	sel := w.cur.ed.Selections().Main()
	if sel.Empty() {
		t.Fatal("premise: expected non-empty selection")
	}

	s.key("cmd-shift-/")
	s.settle()
	if w.keysFocused() == nil {
		t.Fatal("premise: Keys tab did not focus")
	}

	// Press and hold esc: the first leaves the Keys tab back to the file;
	// the repeat must not clear the file's selection.
	w.Event(s.h, port.KeyEvent{Key: port.KeyEscape})
	s.frame()
	if w.keysFocused() != nil {
		t.Fatal("premise: esc did not leave Keys tab")
	}
	w.Event(s.h, port.KeyEvent{Key: port.KeyEscape, Repeat: true})
	s.settle()

	if got := w.cur.ed.Selections().Main(); got != sel {
		t.Errorf("held esc after leaving Keys tab cleared selection: got %+v, want %+v", got, sel)
	}
}
