package view

// Reviewer tests, round 8 (frame-is). Not run: no Go toolchain on the
// reviewer's machine; the manager runs them.

import "testing"

// fis8In says whether line i is in rs (sorted, apart, inclusive).
func fis8In(rs [][2]int, i int) bool {
	for _, r := range rs {
		if r[0] <= i && i <= r[1] {
			return true
		}
	}
	return false
}

// TestZZFis8WalkNearestTheScreenFirst: the promise is that the walk lays
// out the off-screen lines nearest the window (the screen) first. It does
// not: measureWraps walks each kept editor's lines from its window's first
// line to its last (listwrap.go, "the window's lines not in got, first to
// last"), and the editors in map order (range over l.eds). With the view
// at the end of a 10000-line item, the lines just above the screen are
// laid out last, ~150 frames later, so the rows the reader scrolls into
// next keep their estimates longest, and the scrollbar near the thumb is
// the last part to come right.
//
// not run: no Go toolchain
func TestZZFis8WalkNearestTheScreenFirst(t *testing.T) {
	const n = 10000
	r := newWalkRig(t, n, Window{}, false)
	r.frame() // the view at the item's top: its walk lays out lines 0-63
	r.l.ScrollToItem(2)
	r.frame()
	r.frame()
	le := r.l.eds[1]
	if le == nil {
		t.Fatal("setup: the long item's editor is not kept after the scroll")
	}
	got := le.wrap.got
	near := false
	for i := n - 200; i < n; i++ {
		if fis8In(got, i) {
			near = true
			break
		}
	}
	if !near {
		t.Fatalf("view at the end of a %d-line item, two frames after the scroll: the walk holds %v, none of the 200 lines next to the screen (want the lines nearest the screen first)", n, got)
	}
}
