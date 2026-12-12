package view

import "testing"

// Clicking an outline entry goes where it says by the one jump rule:
// off screen -> centred; on screen -> no scroll.
// When a Go declaration's first line is the top row of the viewport, no sticky
// header is painted over it (it is wholly on screen). Calling Jump to that
// line must not scroll the viewport, but usableView unconditionally reserves
// one row for a sticky band even when none is painted, causing JumpScroll to
// treat the visible top line as off screen and scroll to centre it.
func TestZZNeonJumpToVisibleTopDeclDoesNotScroll(t *testing.T) {
	x := newSticky(t, stickySrc())

	// Scroll so type T (lnT = 49) is the very top row of the viewport.
	x.top(lnT, 0)
	x.wantBand(-1) // no sticky header painted; line lnT is wholly on screen

	before := x.ed.scrollYU()
	off := x.ed.text.LineStart(lnT)

	// Jump to lnT (the exact call ui/outline.go jumpOutline makes via w.jumpTo -> ed.Jump).
	x.ed.Jump(x.host, off, off)
	x.frame()

	after := x.ed.scrollYU()
	if after != before {
		t.Fatalf("Jump to on-screen declaration at top row (line %d, no sticky band) scrolled from %v to %v",
			lnT, before, after)
	}
}
