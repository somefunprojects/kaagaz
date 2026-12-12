package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/selection"
)

// Piece A (t3/table-cells) findings.

// A, BIG: a column whose cells are only markers (` ` or [](http://u) or
// ![](http://u)) strips to blank or empty text, giving word[c] == 0. When
// another column has a word wider than the available width, fitCols assigns
// cols[c] = min(word[c], level) = 0, collapsing the column's content width to
// nothing (cl.w == 0). Before t3/table-cells those cells kept their markup
// glyphs so word[c] > 0.
func TestZZTablesNeonMarkerOnlyColCollapse(t *testing.T) {
	wide := strings.Repeat("superlongunbreakableword", 6)
	for _, cell := range []string{"` `", "[](http://u)", "![](http://u)"} {
		t.Run(cell, func(t *testing.T) {
			src := fmt.Sprintf("| %s | Wide |\n|---|---|\n| %s | %s |\n\nafter\n", cell, cell, wide)
			r := newProse1bRig(t, src, 400, 600)
			r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
			r.settle()
			b := gridOf(r, 0)
			if b == nil {
				t.Fatal("premise: grid built")
			}
			if len(b.rows) != 2 || len(b.rows[0]) != 2 || len(b.rows[1]) != 2 {
				t.Fatalf("column count broken: rows=%d cols=%d,%d", len(b.rows), len(b.rows[0]), len(b.rows[1]))
			}
			if w := b.rows[0][0].w; w <= 0 {
				t.Fatalf("marker-only column %q collapsed to width %v (boxX=%v, text=%q)", cell, w, b.boxX, b.rows[0][0].text)
			}
		})
	}
}

// A, SMALL: a body row with more cells than the header has its extra cells
// merged into the last column by gridCells ("so no text is dropped"), but
// mdstyle.Doc.Spans marks the extra cell's pipe as mdstyle.Marker, so gridText
// deletes the pipe and collapses "2 | 3" into "2  3".
func TestZZTablesNeonMergedExtraCellDropsPipe(t *testing.T) {
	src := "| A | B |\n|---|---|\n| 1 | 2 | 3 |\n\nafter\n"
	r := gridRig(t, src)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	tb := r.ed.gridShown(0)
	if tb == nil {
		t.Fatal("premise: in-place grid shown")
	}
	if got := tb.b.rows[1][1].text; got != "2 | 3" {
		t.Fatalf("merged extra cell lost its pipe separator: got %q, want %q", got, "2 | 3")
	}
}

// A, SMALL: on a table row longer than maxInlineUnitBytes (16 KB), a short cell
// well under gridCellMax still shows raw backticks in the boxed grid because
// mdstyle.Doc.Spans skips inline parsing and returns blockSpans.
func TestZZTablesNeonLongRowKeepsBackticks(t *testing.T) {
	src := "| `h` | Big |\n|---|---|\n| `x` | " + strings.Repeat("word ", 4000) + "|\n\nafter\n"
	r := newProse1bRig(t, src, 600, 600)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	b := gridOf(r, 0)
	if b == nil || !b.boxed {
		t.Fatal("premise: boxed grid")
	}
	if got := b.rows[1][0].text; got != "x" {
		t.Fatalf("short cell on >16KB row kept backticks: got %q, want %q", got, "x")
	}
}
