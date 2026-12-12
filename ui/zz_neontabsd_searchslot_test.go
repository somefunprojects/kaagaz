package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev-tabs-d (BIG): role/side crossing in openSearch (cmd-shift-F).
// When the Review is moved into side 0 and shown there (one side, no file
// currently shown: w.fs == noSide), pressing cmd-shift-F falls back to
// paneLeft (the file role). openInput sets inp.at = roleSide(paneLeft) =
// noSide, so doLayout lays inputBox out nowhere (0x0) while Focus() is
// "search" and takes every keystroke invisibly.
func TestNeonTabsDSearchFromReviewOnlyLaidOut(t *testing.T) {
	w, s, _ := newSearch(t)
	s.key("cmd-alt-R")
	s.key("ctrl-cmd-left") // Review moves into side 0; side 1 empties and goes
	s.frame()
	if w.twoSides() || w.Focus() != "review" {
		t.Fatalf("setup: twoSides=%v focus=%q", w.twoSides(), w.Focus())
	}
	s.key("cmd-shift-F")
	s.frame()
	if w.Focus() != "search" {
		t.Fatalf("expected search focus, got %q (msg %q)", w.Focus(), w.Message())
	}
	if ib := w.lay.inputBox; ib.Dx() <= 0 || ib.Dy() <= 0 {
		t.Fatalf("search box has the keyboard but is laid out nowhere: inputBox=%v body[0]=%v", ib, w.lay.body[paneLeft])
	}
	s.press(port.KeyEscape, 0)
	s.frame()
	if w.Focus() != "review" {
		t.Fatalf("esc from search should return keys to review, got %q", w.Focus())
	}
}
