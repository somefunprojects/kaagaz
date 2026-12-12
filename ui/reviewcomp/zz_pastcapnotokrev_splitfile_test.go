package reviewcomp

import (
	"fmt"
	"testing"
)

// Review of "a patch refuses wherever PatchCap is not ok" (reviewer,
// 2026-12-07): seeds of the walk (zz_pastcapnotokrev_walk_test.go) where a
// file with unsaved edits has two items, the first before the cap's
// boundary (not past) and the second after it (past by its place). A
// reload whose patch puts a newly counted file before the first item
// keeps that item "not past"; a rebuild calls it past (by its place).
// sameLive asks a file with unsaved edits once, and OverPlaced is the
// file's, already true for its second item, so the move is not seen.
func TestZZPastCapNotOkRevSplitFile(t *testing.T) {
	for _, seed := range []int64{645, 915, 1402, 1587} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { pnrWalk(t, seed, 8) })
	}
}
