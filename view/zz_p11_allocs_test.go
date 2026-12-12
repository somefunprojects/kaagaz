package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// TestP11ClosedChangeMarksPerFrameAllocs verifies that a file editor with
// closed change marks (nothing open) does not allocate per visible mark row in
// recordChgHit / Triangle on every frame.
func TestP11ClosedChangeMarksPerFrameAllocs(t *testing.T) {
	run := func(withDecor bool) float64 {
		x := newHarness(t, "line0\nline1\nline2\nline3\nline4\n")
		e := x.ed
		e.RowBlocks = func(*buffer.Snapshot) []RowBlock { return nil }
		spans := []decor.Span{
			{From: 6, To: 6, Dot: e.Theme.Removed, BarKey: 42, Tick: decor.TickChange},
			{From: 12, To: 24, LineBg: e.Theme.Tints.AddedTint, Bar: e.Theme.Added, BarKey: 43, Tick: decor.TickChange},
		}
		if withDecor {
			e.Decor = func(*buffer.Snapshot, int, int) []decor.Span { return spans }
		}
		fi := port.FrameInfo{Now: time.Unix(1_700_000_000, 0), Size: port.Point{X: testW, Y: testH}, Scale: 2}
		sh := fakeShaper{W: testCW}
		for range 5 {
			e.Frame(x.host, fi, nopCanvas{}, sh)
		}
		return testing.AllocsPerRun(20, func() {
			e.Frame(x.host, fi, nopCanvas{}, sh)
		})
	}
	base := run(false)
	withMarks := run(true)
	if withMarks > base {
		t.Fatalf("closed change marks with nothing open add %.1f allocs/frame (base=%.1f, withMarks=%.1f)", withMarks-base, base, withMarks)
	}
}
