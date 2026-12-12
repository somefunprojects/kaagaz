package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A held cmd-enter or enter closing a box while an IME composition was open:
// the platform's late commit for the box's ended composition is dropped by
// HandOver and is not another key typed into the file, so it must not clear
// enterHeld and let the still-held key's repeats reach the file behind.
func TestZZHydHeldEnterWithIMECompositionInBox(t *testing.T) {
	w := keymapWorkspace(t, nil)
	s := newSurface(t, w)
	s.settle()
	if err := s.driver().GoTo("Point"); err != nil {
		t.Fatal(err)
	}
	before := w.cur.ed.Text()

	w.Run(s.h, CmdComment)
	s.settle()
	ti := w.TextInput()
	ti.ReplaceText(0, 0, "ab")
	ti.SetMarkedRange(0, 2) // active IME composition in the comment box

	// Press and hold cmd-enter to submit the comment and close the box while
	// composing (Cut B / R91: plain Enter belongs to the IME during composition).
	w.Event(s.h, port.KeyEvent{Key: port.KeyEnter, Mods: port.ModCmd})
	s.frame()
	if w.comp != nil {
		t.Fatal("premise: comment box did not close")
	}

	// Platform IME commits/ends the box's composition after the box closed;
	// HandOver drops it so it does not type into the file.
	ti.ReplaceText(0, 2, "あ")
	ti.SetMarkedRange(-1, -1)

	// The person is still holding enter (no KeyRelease yet): its repeat must
	// not insert a newline into the file behind.
	w.Event(s.h, port.KeyEvent{Key: port.KeyEnter, Repeat: true})
	s.settle()

	if got := w.cur.ed.Text(); got != before {
		t.Errorf("held enter after box IME commit edited the file:\n got %q\nwant %q", got, before)
	}
}
