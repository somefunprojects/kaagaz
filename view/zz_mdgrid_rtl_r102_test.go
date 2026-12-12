package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Open question 4 (R102): is any frame heavier than on editor?
// On editor, a table whose wide RTL words don't fit returns nil from fitCols
// after shaping each cell once (~94 shapes for a 30x2 table). On this branch,
// fitCols succeeds with cut=true and buildGrid runs fitRowsFont + cutRows +
// cutEnd + fitRowsFrom, triggering thousands of uncounted ShapeLine calls in
// one frame and bypassing gridShapes (1024).
func TestZZMdgridRTLCutBypassesShapeBudget(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("| כותרת | ערך |\n|---|---|\n")
	// 60 rows x 2 cols: gridCost = 61*2 + 62 = 184 (well under gridShapes=1024).
	// Each row's col 0 has 10 distinct long Hebrew words; col 1 has a long
	// Latin token so both columns shrink and col 0's RTL words break & cut.
	for i := range 60 {
		var words []string
		for j := range 10 {
			// Distinct RTL words (varying with i, j, k via a simple mix) so each
			// wrapped sub-row across the 60 rows is distinct, like real prose.
			var wb strings.Builder
			seed := uint32(i*997 + j*101 + 1)
			for range 70 {
				seed = seed*1664525 + 1013904223
				wb.WriteRune(rune('א' + (seed>>16)%22))
			}
			words = append(words, wb.String())
		}
		fmt.Fprintf(&sb, "| %s | %s |\n", strings.Join(words, " "), strings.Repeat("x", 80))
	}
	sb.WriteString("\nafter\n")
	r := newProse1bRig(t, sb.String(), 320, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	clear(r.shaper.seen)
	r.frame()
	shaped := r.ed.grid.shaped
	var totalShapes int
	for _, fonts := range r.shaper.seen {
		totalShapes += len(fonts)
	}
	gb := gridOf(r, 0)
	if gb == nil || !gb.boxed {
		t.Fatalf("premise: boxed grid, got %+v", gb)
	}
	// Budget is gridShapes (1024) for grid work plus a handful of visible source
	// lines and UI strings; anything far above gridShapes blows R102.
	if totalShapes > gridShapes+200 {
		t.Fatalf("single frame ran %d ShapeLine calls for a 60x2 RTL table (grid.shaped=%d, budget=%d)",
			totalShapes, shaped, gridShapes)
	}
}

// Small: a cut or wrapped RTL header cell is measured and drawn in regular
// weight (400) instead of header bold (700), because buildGrid and
// paintGridBox pass e.gridFont() (weight 400) for row 0.
func TestZZMdgridRTLHeaderCutKeepsBoldWeight(t *testing.T) {
	head := strings.Repeat("ש", 60)
	src := "| " + head + " | " + strings.Repeat("x", 60) + " |\n|---|---|\n| א | b |\n\nafter\n"
	r := newProse1bRig(t, src, 400, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	clear(r.shaper.seen)
	r.settle()
	gb := gridOf(r, 0)
	if gb == nil || !gb.boxed {
		t.Fatal("premise: boxed grid")
	}
	cl := gb.rows[0][0]
	if cl.cut == nil || cl.cut[0].end <= 0 {
		t.Fatalf("premise: RTL header cell is cut, got %+v", cl.cut)
	}
	cutPrefix := cl.text[:cl.cut[0].end]
	fonts := r.shaper.seen[cutPrefix]
	if len(fonts) == 0 {
		t.Fatalf("premise: expected cut RTL header prefix %q to be shaped", cutPrefix)
	}
	for _, f := range fonts {
		if f.Weight != 700 {
			t.Fatalf("cut RTL header prefix shaped with Weight=%d, want bold 700", f.Weight)
		}
	}
}
