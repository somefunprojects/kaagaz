package view

import "testing"

func rowSlice(e *Editor, line, row int) string {
	rr := e.ln(line).row(row)
	ls := e.text.LineStart(line)
	return e.text.Slice(ls+rr.c0(), ls+rr.c1()).String()
}

func TestZZHydFisWrappedWideCharBeforeTab(t *testing.T) {
	// Width 4 cells (testCW=8 -> 32px): "aa日" is 4 cells and fits on row 0;
	// only "\t" overflows. Compare with "aa日a" which takes 2 rows ("aa日", "a").
	xChar := newWrapHarness(t, "aa日a\n", 56+8+4*8, 300)
	xChar.ed.WrapIndent = -1
	xChar.check("wide before char")

	xTab := newWrapHarness(t, "aa日\t\n", 56+8+4*8, 300)
	xTab.ed.WrapIndent = -1
	xTab.check("wide before tab")

	if got, want := xTab.ed.tree.Line(0).Rows, xChar.ed.tree.Line(0).Rows; got != want {
		t.Fatalf("aa日\\t took %d rows (row 0=%q, row 1=%q), want %d rows like aa日a (\"aa日\" fits on row 0)",
			got, rowSlice(xTab.ed, 0, 0), rowSlice(xTab.ed, 0, 1), want)
	}
}
