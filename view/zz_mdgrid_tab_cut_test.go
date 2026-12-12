package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Promise (mdtable-grid): cells wrap in their columns when every word fits;
// only a word wider than its column is cut with "…".
//
// In cutRows, a break before '\t' (inserted by breakRows because tabs do not
// hang past the column edge) has breakBefore(prev, '\t') == false for non-CJK
// text, so cutRows mistakes it for a mid-word break and cuts the preceding
// word with "…" even though its full width fits in the column.
func TestZZMdgridTabInCellCutsFittingWord(t *testing.T) {
	// Make a boxed table where column 0 has ordinary short words separated by a
	// tab, and column 1 has wrapping prose. Every word in both columns easily
	// fits its column, yet the tab crosses column 0's right edge.
	for _, tc := range []struct {
		name string
		cell string
	}{
		// Each word fits in the column, while the first tab on the row crosses
		// the column edge (so breakRows has no prior opp and breaks before '\t').
		{"word-fits-but-cut", "aaa\tbbb"},
		{"short-word-bogus-ellipsis", "a\tb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A 4-column boxed table where cols[0] is tight (~24-30 px for "a\tb",
			// ~32-44 px for "aaa\tbbb" with TabWidth=8 or tight cols[0]):
			// every word fits its column, yet the tab crosses cols[0].
			padCol := strings.Repeat("longtokenwithoutspaces", 6)
			src := "| A | B | C | D |\n|---|---|---|---|\n| " + tc.cell + " | " + padCol + " | " + padCol + " | " + padCol + " |\n\nafter\n"
			r := newProse1bRig(t, src, 360, 800)
			r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
			c := r.settle()
			gb := gridOf(r, 0)
			if gb == nil || !gb.boxed {
				t.Fatalf("premise: boxed grid, got %+v", gb)
			}
			cl := gb.rows[1][0]
			// Verify the premise: the word before the tab fits in cl.w.
			firstWord, _, _ := strings.Cut(cl.text, "\t")
			var wordW float32
			for _, k := range cl.ll.Clusters {
				if int(k.Byte) >= len(firstWord) {
					break
				}
				wordW += k.Adv
			}
			if wordW > cl.w {
				t.Fatalf("premise: first word %q width %v > col width %v", firstWord, wordW, cl.w)
			}
			if cl.cut != nil {
				t.Fatalf("cell %q cut (%+v) although every word fits in column width %v (first word %q is %v px)",
					cl.text, cl.cut, cl.w, firstWord, wordW)
			}
			if cl.wr.rows() < 2 {
				t.Fatalf("premise: expected tab cell to wrap, rows=%d colW=%v", cl.wr.rows(), cl.w)
			}
			_ = c
		})
	}
}
