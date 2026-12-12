package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// A tab that does not fit goes down to the next row (DECISIONS W4: it
// draws a mark, R48(2)); the caret goes over it by rows and a click finds
// it there.
func TestWrappedTabGoesDownCaretAndClick(t *testing.T) {
	// 9 cells: [aaaaaaaaa][<tab>bb]; the tab is 3 cells (col 9 to the stop at 12)
	x := newWrapHarness(t, "aaaaaaaaa\tbb\n", 56+8+9*8, 300)
	x.check("layout")
	if n := x.ed.tree.Line(0).Rows; n != 2 {
		t.Fatalf("line 0 takes %d rows, want 2", n)
	}
	x.setSel(0, selection.Caret(3))
	x.do("cursor.lineDown")
	x.wantCaret("down onto the tab's row: past the tab", 0, 1, 3)
	x.wantSel("10")
	x.do("cursor.lineUp")
	x.wantCaret("back up, goal kept", 0, 0, 3)
	x.wantSel("3")
	// a click on the left of the tab: before it, at the start of its row
	x.clickRow(0, 1, 0.5)
	x.frame()
	x.wantSel("9")
	x.wantCaret("clicked before the tab", 0, 1, 0)
	// on its right: after it
	x.clickRow(0, 1, 2.5)
	x.frame()
	x.wantSel("10")
	// selecting down by rows takes the tab in
	x.setSel(0, selection.Caret(9))
	x.do("select.lineDown")
	x.wantSel("9>13")
}
