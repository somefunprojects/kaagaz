package view

import (
	"math"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// rev11e (fix11b): a comment's tick on a soft-wrapped line is placed by
// the comment's share of the line's BYTES over the line's rows; the
// DECISIONS say it "may be off by a row". Bytes are not columns: a line
// whose head is wide multi-byte text (CJK, emoji: 4 bytes, 2 cells) and
// whose tail is ASCII puts a comment at the join tens of rows below where
// it is. In a file that is mostly that line (minified JSON with emoji, a
// long paragraph in a doc), the lane's tick for a comment that is on screen,
// on the caret's row, lies far from the caret's tick. Cause:
// view/scrollbar.go rowTopOf, n*(off-ls)/(end-ls).
func TestZZRev11eCommentTickByBytesIsRowsOff(t *testing.T) {
	head := strings.Repeat("\U0001F600", 1500) // 6000 bytes, 3000 cells
	tail := strings.Repeat("word ", 1200)      // 6000 bytes, 6000 cells
	x := newWrapHarness(t, head+tail+"\nend\n", 400, 20*21+statusH)
	at := len(head) // the join: a comment here, the caret here too
	x.ed.Marks = func(snap *buffer.Snapshot, from, to int) []decor.Mark {
		return []decor.Mark{{From: at, To: at + 4, Shape: decor.MarkDiamond, Color: port.Color(0x12345678), ID: "c"}}
	}
	x.ed.SelectRange(x.host, at, at)
	x.frame()
	e := x.ed
	e.sync()
	hs := e.heights()
	var caret, comment float64 = -1, -1
	for _, a := range e.scrollTicks(hs) {
		switch a.Role {
		case TickCaret:
			caret = a.Y
		case TickComment:
			comment = a.Y
		}
	}
	if caret < 0 || comment < 0 {
		t.Fatalf("ticks missing: caret %v comment %v", caret, comment)
	}
	row := hs.Top(1).Px() / float64(hs.Rows(0)) // px of one row of the long line
	if d := math.Abs(caret - comment); d > 1.5*row {
		t.Errorf("comment and caret on the same byte: caret tick at %.0f px, comment tick at %.0f px, %.0f rows apart (promise: off by at most a row)",
			caret, comment, d/row)
	}
}
