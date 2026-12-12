package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review r3 (mdtable-grid, 2026-12-10), small. In a multi-row RTL cell
// (cl.wr.rtl == true), a cut row whose kept prefix has no RTL script (e.g. a
// Hebrew note followed by a long URL or identifier on row 1) takes paintCellRow's
// else branch: rowPartFont shapes the entire un-cut row with offsets relative
// to row start a (rr.from=0, rr.to=b-a), and then paintCellRow overwrites
// rr.to = ct.end (a cell-wide offset instead of ct.end-a). That draws a extra
// bytes of the cut word past ct.x / under "…" and shapes the whole un-cut row.
func TestZZMdgridR3RTLCellCutLatinRow(t *testing.T) {
	src := "| הערה | B |\n|---|---|\n| שלוםעולם " + strings.Repeat("a", 80) + " | " + strings.Repeat("b", 80) + " |\n\nafter\n"
	r := newProse1bRig(t, src, 400, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	clear(r.shaper.seen)
	c := r.settle()
	gb := gridOf(r, 0)
	if gb == nil || !gb.boxed {
		t.Fatalf("premise: boxed grid, got %+v", gb)
	}
	cl := &gb.rows[1][0]
	if !cl.wr.rtl || cl.wr.rows() < 2 {
		t.Fatalf("premise: multi-row RTL cell, rtl=%v rows=%d", cl.wr.rtl, cl.wr.rows())
	}
	a, b := cl.wr.span(1)
	ct := cl.cut[1]
	if ct.end <= a {
		t.Fatalf("premise: row 1 cut, a=%d b=%d ct=%+v", a, b, ct)
	}
	wantLen := ct.end - a
	// Locate the glyph call emitted for row 1 of the boxed cell (not the source line).
	for _, g := range c.glyphs {
		if g.text == cl.text[a:b] {
			if got := g.to - g.from; got != wantLen {
				t.Errorf("cut non-RTL row in RTL cell drew %d bytes (from=%d to=%d), want %d (ct.end=%d, row start a=%d)",
					got, g.from, g.to, wantLen, ct.end, a)
			}
		}
	}
	if n := len(r.shaper.seen[cl.text[a:b]]); n > 0 {
		t.Errorf("shaped entire un-cut row (%d bytes) %d time(s) instead of only its %d-byte kept prefix", b-a, n, wantLen)
	}
}

// Review r3 (mdtable-grid, 2026-12-10), small (open question 3, R102).
// paintGridBox skips off-screen grid rows k, but loops over every wrapped
// sub-row j inside a visible grid row without checking ry against vis. For a
// 14x1 RTL cut table (28 cells, 125 sub-rows) scrolled to its box in a 400 px
// viewport (~18 rows visible), one frame shapes all ~1,750 off-screen RTL
// sub-rows, exceeding gridShapes (1024) whereas editor refused the grid (~30
// shapes).
func TestZZMdgridR3RTLOffscreenSubrowsBudget(t *testing.T) {
	const ncols, nwords = 14, 125
	var hdr, del, body []string
	for c := range ncols {
		hdr = append(hdr, fmt.Sprintf("H%d", c))
		del = append(del, "---")
		var words []string
		for j := range nwords {
			var wb strings.Builder
			seed := uint32(c*7919 + j*101 + 3)
			for range 7 {
				seed = seed*1664525 + 1013904223
				wb.WriteRune(rune('א' + (seed>>16)%22))
			}
			words = append(words, wb.String())
		}
		body = append(body, strings.Join(words, " "))
	}
	src := "| " + strings.Join(hdr, " | ") + " |\n|" + strings.Join(del, "|") + "|\n| " + strings.Join(body, " | ") + " |\n\nafter\n"
	r := newProse1bRig(t, src, 900, 400)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	top, _, _, ok := r.ed.boxSpan("mdgrid:0")
	if !ok {
		t.Fatal("premise: boxed grid mdgrid:0 exists")
	}
	r.ed.setScrollU(top)
	// Expire previous frame's shape cache (first frame seeing the box).
	r.ed.cache.EndFrame()
	r.ed.cache.EndFrame()
	clear(r.shaper.seen)
	r.frame()
	var totalShapes int
	for _, fonts := range r.shaper.seen {
		totalShapes += len(fonts)
	}
	if totalShapes > gridShapes+200 {
		t.Fatalf("one frame painting top of a 14x1 RTL boxed grid ran %d ShapeLine calls (budget=%d); off-screen sub-rows were shaped",
			totalShapes, gridShapes)
	}
}
