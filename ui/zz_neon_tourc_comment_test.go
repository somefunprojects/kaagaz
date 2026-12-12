package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Calling Workspace.Run(h, CmdComment) while the tour comment box is already
// open with typed text closes the slot via !slotKeeps(CmdComment), wiping what
// the owner typed (and tourCommentHere's w.inp guard is unreachable behind
// w.target() != paneRight).
func TestZZNeonTourcRunCommentTwiceKeepsTypedText(t *testing.T) {
	x, _ := tourReady(t)
	w := x.l.W
	w.Run(x.s.h, CmdComment)
	x.s.frame()
	x.s.typ("half written")
	w.Run(x.s.h, CmdComment)
	x.s.frame()
	if w.inp == nil || w.inp.kind != inputTourComment {
		t.Fatalf("second Run(CmdComment) closed the tour comment box: inp=%v", w.inp)
	}
	if got := w.inp.ed.Text(); got != "half written" {
		t.Fatalf("second Run(CmdComment) wiped typed text: got %q, want %q", got, "half written")
	}
}

// When a file is entered in place inside a tour tab (mbEnterHere, e.g. undo
// outside an excerpt), the tab is showing the whole file, not the tour.
// CmdComment with nothing selected must comment on the file's code line, not
// open a tour comment box.
func TestZZNeonTourcEnteredFileCommentsAsCode(t *testing.T) {
	x, p := tourReady(t)
	w := x.l.W
	id, _ := p.m.ID(p.stops[0].code)
	if !w.mbEnterHere(x.s.h, p, id) {
		t.Fatal("setup: mbEnterHere returned false")
	}
	x.s.frame()
	if p.m.Entered() == "" {
		t.Fatal("setup: expected entered file in place")
	}
	w.Run(x.s.h, CmdComment)
	x.s.frame()
	if w.comp == nil || w.inp != nil {
		t.Fatalf("CmdComment on a file entered in place from a tour opened tour box instead of code comment: comp=%v inp=%v msg=%q", w.comp != nil, w.inp != nil, w.Message())
	}
}

// Replacing a tour in place with a new tour of the same title (same *mbPane
// pointer) while the tour comment input is open leaves the box open, and Enter
// quotes the replacement tour's sentence instead of either closing the box or
// quoting the tour the owner opened it on.
func TestZZNeonTourcSameTitleTourReplacesUnderOpenBox(t *testing.T) {
	x, _ := tourReady(t)
	w := x.l.W
	w.Run(x.s.h, CmdComment)
	x.s.frame()
	x.s.typ("why only once?")

	replaced := "# How c reaches d\n\nBrand new sentence the owner never saw.\npkg/c.go:2-3\n"
	if _, err := x.show(t, tourOf(t, x, replaced)); err != nil {
		t.Fatal(err)
	}
	x.s.frame()
	if w.inp != nil && w.inp.kind == inputTourComment {
		// If the box survived replacement, Enter must never attribute the
		// comment to the new tour's unseen sentence.
		x.s.press(port.KeyEnter, 0)
		x.s.frame()
		if strings.Contains(x.s.h.clip, "Brand new sentence") {
			t.Fatalf("tour comment box survived same-title tour replacement and quoted the replacement tour's sentence: %q", x.s.h.clip)
		}
		t.Fatalf("tour comment box outlived same-title tour replacement (clip %q)", x.s.h.clip)
	}
}
