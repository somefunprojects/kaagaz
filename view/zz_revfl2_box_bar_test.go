package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// Reviewer (rev-fl2-box): a comment on one whole line, its line break
// included (home, shift-down: the range ends at the next line's start),
// has no range bar in an LF file (TestMarkRangeBarOnItsLinesOnly). In a
// CRLF file the same selection draws a bar on its one line: multiLine
// takes LineEnd+1 as the line's end, and LineEnd stops before "\r\n".
func TestZZRevFl2BoxCRLFWholeLineNoBar(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		text := "l0" + nl + "l1" + nl + "l2" + nl + "l3" + nl
		x := newBtnRig(t, text, false)
		x.ed.Marks = func(snap *buffer.Snapshot, from, to int) []decor.Mark {
			tx := snap.Text()
			return []decor.Mark{{From: tx.LineStart(1), To: tx.LineStart(2), Shape: decor.MarkDot, Color: colC, ID: "one"}}
		}
		x.sf = textsurface.New(x.ed, textsurface.Options{Cols: 30, Rows: 6})
		x.frame()
		if got := barRows(x, colC); len(got) != 0 {
			t.Errorf("line break %q: a one-line comment has a range bar on rows %v", nl, got)
		}
	}
}
