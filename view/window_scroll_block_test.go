package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// TestWindowScrollIntoRemovedBlockAboveFirstLine verifies that setScrollU and
// normalizeScroll allow resting inside a removed RowBlock attached above
// Window.First when Window.First > 0 (e.g. a live excerpt with a neighbour
// removed block at First, or a past-cap copy with Context=0).
func TestWindowScrollIntoRemovedBlockAboveFirstLine(t *testing.T) {
	var b strings.Builder
	for i := range 40 {
		fmt.Fprintf(&b, "line %02d\n", i)
	}
	removed := make([]string, 20)
	for i := range removed {
		removed[i] = fmt.Sprintf("removed %02d", i)
	}
	x := newHarness(t, b.String())
	e := x.ed
	e.Window = func(*buffer.Snapshot) (Window, bool) {
		return Window{
			First: 15,
			Last:  25,
			Blocks: []RowBlock{{
				Key:      1,
				Line:     15,
				Lines:    removed,
				BaseLine: 15,
			}},
		}, true
	}
	e.syncWindow(false, 0)
	x.frame()

	wt, _ := e.winSpan()
	wantOffset := ToUnits(float64(5 * e.lineH))
	e.setInner(wantOffset)
	e.normalizeScroll()
	gotOffset := e.scrollYU() - wt
	if gotOffset < wantOffset-ToUnits(float64(e.lineH)) || gotOffset > wantOffset+ToUnits(float64(e.lineH)) {
		t.Fatalf("scroll inside removed block above win.First=15 snapped: got offset %v, want ~%v (wt=%v scrollY=%v)",
			gotOffset, wantOffset, wt, e.scrollYU())
	}
}
