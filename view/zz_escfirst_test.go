package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review of be-esc. An input-method commit with several cursors (accents by
// dead key, CJK) must not change which cursor is first: cursors added above
// the one the person started from, a composition committed, then esc keeps
// the bottom one (the first), not the newest.
func TestZZEscFirstAfterIMECommit(t *testing.T) {
	x := newHarness(t, "aa\nbb\ncc\n")
	x.setSel(0, selection.Caret(8)) // the person starts on line 3
	x.do("select.addCursorAbove")
	x.do("select.addCursorAbove")
	if rs := x.ed.Selections().Ranges(); len(rs) != 3 {
		t.Fatalf("setup: %s", x.sel())
	}
	if f := x.ed.Selections().First(); f != selection.Caret(8) {
		t.Fatalf("setup: first %v, want the caret at 8", f)
	}
	x.pause(2e9)
	imeStart(x, "e")
	imeUpdate(t, x, "é")
	x.ed.SetMarkedRange(0, 0) // commit
	x.wantText("aaé\nbbé\nccé\n")
	if f, want := x.ed.Selections().First(), selection.Caret(len("aaé\nbbé\nccé")); f != want {
		t.Errorf("after the commit the first cursor is %v, want %v (line 3); %s", f, want, x.sel())
	}
	x.do("select.collapse")
	if rs := x.ed.Selections().Ranges(); len(rs) != 1 || rs[0] != selection.Caret(len("aaé\nbbé\nccé")) {
		t.Errorf("esc after an IME commit kept %v, want the caret on line 3 (the first cursor)", rs)
	}
}
