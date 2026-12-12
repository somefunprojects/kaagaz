package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev-tabs-d (SMALL): role/side crossing in frame(): noteOpened() runs
// between paintSide(paneLeft) and paintSide(paneRight), assuming the file
// role is always in side 0. When the file is in side 1 (e.g. Review left,
// file right) and the person opens a comment box on line 1 (right at the top
// of the viewport), noteOpened() inspects BoxRect before side 1 has painted
// the box and falsely says "the comment is open under its line: scroll down
// to read it".
func TestNeonTabsDNoteOpenedRightSideNotFalseScroll(t *testing.T) {
	w, s, _ := newSearch(t)
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	// Put Review in side 0 and a.go in side 1.
	s.key("cmd-alt-R")
	s.key("ctrl-cmd-left") // side 0: [a.go, Review]
	s.key("cmd-shift-[")   // a.go
	s.key("ctrl-cmd-right")
	s.frame()
	if w.kside != paneRight || w.Focus() != "file" {
		t.Fatalf("setup: kside=%v focus=%q", w.kside, w.Focus())
	}
	// Add a comment on line 1 of a.go (visible at the top of side 1).
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.frame()
	w.Run(s.h, CmdComment)
	if w.comp == nil {
		t.Fatalf("setup: comment box did not open: %q", w.Message())
	}
	s.typeText("note on top line")
	s.press(port.KeyEnter, 0)
	s.frame()
	// Open the comment box with cmd-shift-K and paint one frame.
	w.Run(s.h, CmdCommentBox)
	s.frame()
	if strings.Contains(w.Message(), "scroll down to read it") {
		t.Fatalf("false off-screen warning for a box at line 1 in side 1: %q", w.Message())
	}
}
