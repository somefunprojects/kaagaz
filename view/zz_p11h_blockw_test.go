package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Reviewer (piece 11, 61335d9a0, small): maxBlockW resets when the set of
// open blocks changes or a block loses lines, not when a block keeps its key
// and its line count but its text changes. A block whose one long line
// becomes short keeps the old width as the sideways bound, so the view stays
// scrolled right over nothing. Not reachable from a file tab today (the key
// is the base range, and a new base closes every block); any other RowBlocks
// caller can reach it.
func TestP11hBlockTextShrinksSameKeyClampsX(t *testing.T) {
	long := strings.Repeat("removed ", 25) + "TAIL"
	x := newHarness(t, "a\nb\n"+strings.Repeat("s\n", 300))
	e := x.ed
	e.Blocks = e.Theme.ListStyle().Blocks
	lines := []string{long}
	e.RowBlocks = func(*buffer.Snapshot) []RowBlock {
		return []RowBlock{{Key: 7, Line: 1, Lines: lines, BaseLine: 1, Toggle: true}}
	}
	x.frame()
	x.frame()
	e.Event(x.host, port.ScrollEvent{Pos: port.Point{X: e.textLeft() + 20, Y: 20}, Delta: port.Point{X: 50000}, Precise: true})
	x.frame()
	if e.scrollX <= 0 {
		t.Fatalf("premise: scrollX = %v, want > 0 with the long block line in view", e.scrollX)
	}
	lines = []string{"short"}
	x.frame()
	x.frame()
	if e.scrollX != 0 {
		t.Errorf("the block's only line became short (same key, same line count): scrollX stays %v, maxBlockW %v", e.scrollX, e.maxBlockW)
	}
}
