package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// A boxed grid whose first column holds right-to-left words, one far wider
// than its column (cut with "…").
func rtlCutRig(t *testing.T) (*prose1bRig, *colorCanvas, *gridCell, int) {
	t.Helper()
	src := "| א | B |\n|---|---|\n| שלום " + strings.Repeat("ש", 90) + " עוד | " + strings.Repeat("x", 70) + " |\n\nafter\n"
	r := newProse1bRig(t, src, 600, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	clear(r.shaper.seen)
	c := r.frame()
	gb := gridOf(r, 0)
	if gb == nil || !gb.boxed {
		t.Fatalf("premise: a boxed grid, got %+v", gb)
	}
	cl := &gb.rows[1][0]
	for j := range cl.cut {
		if cl.cut[j].end >= 0 {
			return r, c, cl, j
		}
	}
	t.Fatalf("premise: a cut row in the RTL cell, got %+v", cl.cut)
	return nil, nil, nil, 0
}

// Review r2 (mdtable-grid, 2026-12-10), small (open question 3). A cut row
// of right-to-left text is shaped twice in the frame that paints it:
// paintCellRow calls rowPartFont first, which lays out the whole row (the
// whole over-wide word, never drawn), then lays out the cut prefix it draws.
// One cell row, two shapes, the first wasted and as long as the word.
func TestZZMdgridR2RTLCutRowShapedOnce(t *testing.T) {
	r, _, cl, j := rtlCutRig(t)
	a, b := cl.wr.span(j)
	if b == cl.cut[j].end {
		t.Fatal("premise: the cut ends inside the row")
	}
	if n := len(r.shaper.seen[cl.text[a:b]]); n > 0 {
		t.Fatalf("the whole text of a cut RTL row (%d bytes) was shaped %d time(s) though only its prefix is drawn", b-a, n)
	}
}

// Review r2 (mdtable-grid, 2026-12-10), small. In a row of right-to-left
// text the text read last is on the left: a cut there is shown by "…" on
// the left of what is kept. paintCellRow puts it at x+ct.x, right of the
// kept text, where the reader meets it first, as if the start were cut.
func TestZZMdgridR2RTLCutEllipsisAtVisualEnd(t *testing.T) {
	_, c, cl, j := rtlCutRig(t)
	a, _ := cl.wr.span(j)
	kept := cl.text[a:cl.cut[j].end]
	var textX, textY float32
	found := false
	for _, g := range c.glyphs {
		if g.text == kept {
			textX, textY, found = g.origin.X, g.origin.Y, true
		}
	}
	if !found {
		t.Fatalf("premise: the kept text %q drawn", kept)
	}
	for _, g := range c.glyphs {
		if g.text == "…" && g.origin.Y == textY && g.origin.X < textX+cl.w {
			if g.origin.X >= textX {
				t.Fatalf("RTL cut: \"…\" drawn at x=%g, right of the kept text at x=%g (its visual start)", g.origin.X, textX)
			}
			return
		}
	}
	t.Fatal("premise: an ellipsis on the cut row")
}
