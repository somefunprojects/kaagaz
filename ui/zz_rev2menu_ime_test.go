package ui

// Round 2 review of the right-click menu: the input method's range record
// (imeMark) and a composition in the comment box.

import (
	"strings"
	"testing"
)

// composeInBox opens a comment box on "Helper" and leaves "ni" marked in it.
func composeInBox(t *testing.T, r *defRig) {
	t.Helper()
	at := strings.Index(r.text(), "Helper")
	r.w.cur.ed.SelectRange(r.h, at, at+6)
	r.frame()
	r.w.Run(r.h, CmdComment)
	r.frame()
	if r.w.comp == nil || r.w.target() != paneComposer {
		t.Fatal("no comment box")
	}
	ti := r.w.TextInput()
	ti.ReplaceText(0, 0, "ni")
	ti.SetMarkedRange(0, 2)
	r.frame()
}

// A composition in the comment box, then a right-click on the file's text:
// the box is parked and the file gets the keys; the input method's commit
// (replacing the range it marked, in the box's offsets) is let through by
// menuText as "the composition under way at the press", and lands in the
// code at the box's offsets (R84: words never typed into the code).
func TestRev2MenuBoxCompositionCommitLandsInCode(t *testing.T) {
	r := newDefRig(t)
	before := r.text()
	composeInBox(t, r)
	r.rpress(r.point("Other"))
	r.frame()
	if r.menu() == nil {
		t.Fatal("no menu")
	}
	ti := r.w.TextInput()
	ti.ReplaceText(0, 2, "に") // the input method commits what it marked
	ti.SetMarkedRange(-1, -1)
	r.frame()
	if got := r.text(); got != before {
		t.Fatalf("the comment box's composition landed in the code: starts %q, was %q", got[:12], before[:12])
	}
}

// The same with a primary press instead of the menu: the base line, so the
// class above can be told apart from what a press already did before this
// branch (reported as pre-existing if this one fails too).
func TestRev2PressBoxCompositionCommitLandsInCode(t *testing.T) {
	r := newDefRig(t)
	before := r.text()
	composeInBox(t, r)
	r.press(r.point("Other"), 0)
	r.frame()
	ti := r.w.TextInput()
	ti.ReplaceText(0, 2, "に")
	ti.SetMarkedRange(-1, -1)
	r.frame()
	if got := r.text(); got != before {
		t.Fatalf("after a press, the comment box's composition landed in the code: starts %q", got[:12])
	}
}
