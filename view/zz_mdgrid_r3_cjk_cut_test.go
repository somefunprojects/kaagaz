package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review r3 (mdtable-grid, 2026-12-10), small. Promise: text that fits is
// never cut. cellWidths resets its word width only on ' ' and '\t', ignoring
// wideBreak (CJK ideographs wrap between characters in breakCell). A CJK
// sentence in column 0 therefore inflates word[0] to the whole sentence width,
// pushing fitCols into the cut branch and cutting a fitting Latin word in
// column 1 with "…".
func TestZZMdgridR3CJKDoesNotCutFittingLatin(t *testing.T) {
	src := "| 日本語 | Code |\n|---|---|\n| " + strings.Repeat("日本語", 15) + " | " + strings.Repeat("x", 24) + " |\n\nafter\n"
	r := newProse1bRig(t, src, 400, 800)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	gb := gridOf(r, 0)
	if gb == nil {
		t.Fatal("premise: grid built")
	}
	cl1 := gb.rows[1][1]
	if cl1.cut != nil {
		t.Fatalf("fitting Latin word (%.1f px) cut in column 1 (w=%.1f px, cut=%+v) because CJK in column 0 inflated word[0]",
			cl1.ll.Width, cl1.w, cl1.cut)
	}
}
