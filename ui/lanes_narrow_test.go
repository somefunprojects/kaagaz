package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// laneWordsCanvas keeps the words painted through it.
type laneWordsCanvas struct {
	*testCanvas
	words []string
}

func (c *laneWordsCanvas) Glyphs(line *port.ShapedLine, start, end int, at port.Point, col port.Color) {
	c.words = append(c.words, line.Text)
	c.testCanvas.Glyphs(line, start, end, at, col)
}

// A lane keeps its word at every width: the count is dropped only when word
// and count do not both fit the lane's segment, and a lane is never a bare
// number (front, 2026-12-14: the one-pane tabs read "Code" and
// "34").
func TestNarrowLaneKeepsItsWord(t *testing.T) {
	l, s, _ := codeSurface(t)
	defer l.Close()
	w := l.W
	segs := w.laneSegs()
	if len(segs) == 0 {
		t.Fatal("premise: no lanes")
	}
	name, count := segs[0].name, fmt.Sprintf("%d of %d", segs[0].done, segs[0].total)
	sp := w.th.Space
	both := w.cache.Get(w.shaper, name, w.th.UI(view.StepSmall, 600)).Width + sp.Gap + w.cache.Get(w.shaper, count, w.th.UI(view.StepSmall, 400)).Width
	paint := func(width float32) []string {
		w.lay.lanes = port.R(0, 0, width, sp.LaneStrip)
		c := &laneWordsCanvas{testCanvas: s.c}
		w.paintLanes(c)
		return c.words
	}
	n := float32(len(segs))
	// the strip's width at which each segment is seg wide (laneRects)
	strip := func(seg float32) float32 { return seg*n + sp.Gap*(n-1) + 2*sp.Side }
	if got := paint(strip(both + 40)); !slices.Contains(got, name) || !slices.Contains(got, count) {
		t.Errorf("a narrow pane with room for word and count painted %q, want %q and %q", got, name, count)
	}
	got := paint(strip(both - 4))
	if !slices.Contains(got, name) || slices.Contains(got, count) {
		t.Errorf("a pane with no room for both painted %q, want the word %q and no count", got, name)
	}
	for _, x := range got {
		if strings.Trim(x, "0123456789") == "" {
			t.Errorf("a lane is the bare number %q: %q", x, got)
		}
	}
	// no width is special any more (Space.Phone is gone): the same fit decides
	// in a wide strip
	if got := paint(900); !slices.Contains(got, name) || !slices.Contains(got, count) {
		t.Errorf("a wide pane painted %q, want %q and %q", got, name, count)
	}
}
