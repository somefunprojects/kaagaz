package view

import (
	"strings"
	"testing"
)

// Must still be true: wrap width. A press on the last cell of a wrapped
// row puts the caret there. The wrap width leaves one cell at the right
// edge (wrap.go), so the last cell of a full row lies in the 16 px lane
// zone in part (DECISIONS doubt "~8 px"); the zone takes the press and the
// caret does not move. The wrap harness sets noLane, so its own click
// tests no longer see this.
func TestZZRevscrWrappedRowLastCellClicks(t *testing.T) {
	word := strings.Repeat("x", 400) // breaks at the wrap width: full rows
	x := newWrapHarness(t, strings.Repeat(word+"\n", 40), 400, 300)
	x.ed.noLane = false // a file pane's editor, as the workspace makes it
	x.frame()
	n := x.cells()
	if n < 10 {
		t.Fatalf("premise: wrap width %v cells", n)
	}
	p := x.rowAt(0, 0, float32(n)-0.3) // the right part of the row's last cell, on the glyph
	if !x.ed.InLane(p) {
		t.Skipf("the last cell (x %v) is out of the zone now", p.X)
	}
	x.clickRow(0, 3, 3) // the caret elsewhere first
	x.frame()
	x.clickRow(0, 0, float32(n)-0.3)
	x.frame()
	if l, r, c := x.caret(); l != 0 || r != 0 || c < float64(n-1) {
		t.Errorf("a press on the last cell (%d) of a wrapped row left the caret at line %d row %d cell %v", n-1, l, r, c)
	}
}
