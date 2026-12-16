package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestHydTours2SameTitleReplaceRebindsShiftedLines checks that replacing a tour
// with the same title after lines are inserted above a stop on disk rebinds
// that stop to the new lines at PATH:FIRST-LAST instead of keeping the old
// moved marker (and hashing the old text as the new baseline).
func TestHydTours2SameTitleReplaceRebindsShiftedLines(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	x.s.size = port.Point{X: 1100, Y: 6000}
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMarks(t, map[string]bool{row1: false, row2: false, row3: false}, "c line 6", "c line 7")

	// Insert 2 lines at the top of pkg/c.go on disk so c.go:6-7 is now c line 4..5,
	// while the old tour's stop 2 moved to lines 8-9 (c line 6..7).
	cPath := filepath.Join(x.root, "pkg", "c.go")
	old, err := os.ReadFile(cPath)
	if err != nil {
		t.Fatal(err)
	}
	writeTourFile(t, cPath, "added 1\nadded 2\n"+string(old))
	x.waitMarks(t, map[string]bool{row1: false, row2: false, row3: false}, "8\tc line 6", "9\tc line 7")

	// Agent updates and re-sends the same-title tour for the updated file at c.go:6-7.
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	d := x.waitMB(t, "d line 4")
	if !strings.Contains(d, "c line 4") || !strings.Contains(d, "c line 5") {
		t.Fatalf("same-title replace kept old moved lines instead of rebinding c.go:6-7:\n%s", d)
	}
	if strings.Contains(d, "c line 7") {
		t.Fatalf("same-title replace still shows old c line 7 at c.go:6-7:\n%s", d)
	}
}

// TestHydTours2SameTitleReplaceRebindsAfterDelete checks that replacing a tour
// with the same title after a stop's lines were deleted and new code was written
// at the same line numbers rebinds and hashes the new lines instead of staying
// stuck on "text deleted".
func TestHydTours2SameTitleReplaceRebindsAfterDelete(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	x.s.size = port.Point{X: 1100, Y: 6000}
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "6\tc line 6", "7\tc line 7")

	cPath := filepath.Join(x.root, "pkg", "c.go")
	old, err := os.ReadFile(cPath)
	if err != nil {
		t.Fatal(err)
	}
	// Delete stop 2's lines on disk -> Tour 1 shows "text deleted".
	without := strings.Replace(string(old), "c line 6\nc line 7\n", "", 1)
	writeTourFile(t, cPath, without)
	x.waitMB(t, "changed · was:")

	// Write new lines back at lines 6-7 on disk, then re-run same-title tour.
	rewritten := strings.Replace(string(old), "c line 6\nc line 7\n", "new six\nnew seven\n", 1)
	writeTourFile(t, cPath, rewritten)
	x.waitMB(t, "changed · was:")
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	d := x.waitMB(t, "d line 4")
	if strings.Contains(d, "changed · was:") || !strings.Contains(d, "new six") || !strings.Contains(d, "new seven") {
		t.Fatalf("same-title replace stayed on changed · was: instead of binding new lines 6-7:\n%s", d)
	}
}

// TestHydTours2UnsavedDeletionBeforeShow checks what happens when a user has
// unsaved edits in an open buffer that deleted a stop's lines before Show:
// the stop must not silently bind to an empty focus on the following line and
// hash that unrelated line with no "text deleted" or "code changed" mark.
func TestHydTours2UnsavedDeletionBeforeShow(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	x.s.size = port.Point{X: 1100, Y: 6000}
	if err := x.l.W.Open(x.s.h, "pkg/c.go", &wire.LineRange{From: 2, To: 2}); err != nil {
		t.Fatal(err)
	}
	x.s.settle()
	// Delete lines 2 and 3 in the open buffer (unsaved).
	d := x.l.W.tabs["pkg/c.go"].doc
	start := d.Buf.Snapshot().Text().LineStart(1)
	end := d.Buf.Snapshot().Text().LineStart(3)
	x.l.W.tabs["pkg/c.go"].ed.SelectRange(x.s.h, start, end)
	x.s.key("backspace")
	x.s.frame()
	if !d.Modified() {
		t.Fatal("setup: expected dirty buffer")
	}

	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	dump := x.waitMB(t, "c line 6", "d line 4")
	if !marked(t, dump, row1) && !strings.Contains(dump, "text deleted") {
		t.Fatalf("stop 1 deleted in unsaved buffer before Show showed unrelated text without mark or text deleted:\n%s", dump)
	}
}

// TestHydTours2NoTrailingNewlineAppendBelowFalseMark checks that appending a
// new line below a stop on the last line of a file without a trailing newline
// does not falsely mark that stop as "code changed since this was written".
func TestHydTours2NoTrailingNewlineAppendBelowFalseMark(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	x.s.size = port.Point{X: 1100, Y: 6000}
	noeol := filepath.Join(x.root, "pkg", "noeol.go")
	writeTourFile(t, noeol, "alpha\nbeta")

	tour := "# NoEOL\n\nLast line.\npkg/noeol.go:2-2\n"
	if _, err := x.show(t, tourOf(t, x, tour)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "2\tbeta")

	// Append a new line below stop 1 on disk.
	writeTourFile(t, noeol, "alpha\nbeta\ngamma")
	d := xcWaitMore(t, x, "↓ 1") // was the edge row "↓ 1 more line" (piece 9: the control's count)
	if marked(t, d, "item: 1 of 1 Last line.") {
		t.Fatalf("appending a line below last line without trailing newline falsely marked stop:\n%s", d)
	}
}
