package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// TestZZReplacedTriangleMidLineStartTopEdge checks the decor.Span.Dot contract:
// on a non-empty span (a replaced range) whose From is past the start of its
// first line (e.g. after a lone CR, or before a re-diff after typing at col 0),
// the closed triangle sits at the top edge of the range's first line, not its
// bottom edge (between lines of a multi-line replaced range).
func TestZZReplacedTriangleMidLineStartTopEdge(t *testing.T) {
	x := newHarness(t, "keep0\nkeep1\rnew1\nnew2\nkeep3\n")
	e := x.ed
	text := e.Doc.Buf.Snapshot().Text()
	// Non-empty span starting mid-line on line 1 (after "keep1\r") and running
	// across line 2, matching chgDiffBytes on a lone CR or chgState.at after
	// inserting at column 0 with Bias: rope.Right.
	from := text.LineStart(1) + len("keep1\r")
	to := text.LineStart(3)
	const key uint64 = 42
	e.Decor = func(*buffer.Snapshot, int, int) []decor.Span {
		return []decor.Span{{
			From:   from,
			To:     to,
			LineBg: e.Theme.Tints.AddedTint,
			Bar:    e.Theme.Added,
			Dot:    e.Theme.Removed,
			BarKey: key,
			Tick:   decor.TickChange,
		}}
	}
	fi := port.FrameInfo{Now: time.Unix(1_700_000_000, 0), Size: port.Point{X: testW, Y: testH}, Scale: 2}
	e.Frame(x.host, fi, nopCanvas{}, fakeShaper{W: testCW})

	pt, ok := e.ChangeHitPoint(key)
	if !ok {
		t.Fatal("no change hit point for mid-line replaced span")
	}
	top, bot, _, ok := e.RowInView(text.LineStart(1))
	if !ok {
		t.Fatal("line 1 not in view")
	}
	if pt.Y < top-e.LineHeight()*0.4 || pt.Y > top+e.LineHeight()*0.4 {
		t.Fatalf("mid-line replaced span triangle Y = %v (line 1 top=%v, bot=%v); want near top edge %v", pt.Y, top, bot, top)
	}
}
