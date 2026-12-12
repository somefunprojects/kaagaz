package view

import (
	"fmt"
	"strings"
	"testing"
)

// Finding 4: seenLines uses a single `own` boolean for the whole range [from, to).
// A person's edit on one painted line bypasses the per-line painted check for
// every other line in the range, so SeenAsIs(from, to, false) reports true even
// when dozens of lines in the range were never painted.
func TestZZNeonSeenAsIsOwnEditUnpaintedRange(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&b, "line %03d\n", i)
	}
	x := newHarness(t, b.String())
	// Viewport shows ~20 lines (lines 0..19). Line 50 is far off screen.
	if x.ed.SeenAsIs(0, x.ed.text.LineEnd(50), false) {
		t.Fatalf("precondition failed: unpainted lines 20..50 should not be SeenAsIs before edit")
	}

	// Person types one character on painted line 0 (no frame painted after).
	x.ed.ReplaceText(0, 0, "X")

	// Now ask SeenAsIs for lines 0..50 (non-selection range, e.g. gutter drag):
	// lines 20..50 were NEVER painted, yet SeenAsIs returns true.
	if x.ed.SeenAsIs(0, x.ed.text.LineEnd(50), false) {
		t.Fatalf("SeenAsIs returned true for lines 0..50 when lines 20..50 were never painted, because line 0 had a person edit")
	}
}
