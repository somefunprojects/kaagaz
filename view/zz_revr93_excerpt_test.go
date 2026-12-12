package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// R93 attack: an excerpt taller than the multibuffer's view, scrolled so
// its first lines are above the top and its last below the bottom. A
// selection in the excerpt's editor over lines the list did not show is
// never all seen; one on lines the list showed is.
func TestZZRevR93ExcerptClippedByList(t *testing.T) {
	a := NewDocument(lines(60, "alpha"), buffer.Options{})
	ia, _ := excerptOf(t, 11, a, offOfLine(a, 1), offOfLine(a, 60))
	x := newListHarness(t, headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}), ia)
	x.H = 200
	x.frame()
	x.l.Event(x.h, port.ScrollEvent{Delta: port.Point{Y: 300}})
	x.frame()
	x.frame()
	ed := x.l.EditorOf(11)
	if ed == nil {
		t.Fatal("setup: no editor for the excerpt")
	}
	_, pls := ed.PaintedRows()
	if len(pls) == 0 {
		t.Fatal("setup: the excerpt painted nothing")
	}
	first, last := pls[0].Line, pls[len(pls)-1].Line
	tx := a.Buf.Snapshot().Text()
	if first < 3 {
		t.Skipf("setup: the list did not scroll the excerpt's top away (first painted line %d)", first)
	}
	if ed.SeenAsIs(tx.LineStart(0), tx.LineEnd(1), true) {
		t.Errorf("lines 1-2 of an excerpt scrolled above the list's top count as seen (painted lines %d..%d)", first, last)
	}
	if ed.SeenAsIs(tx.LineStart(58), tx.LineEnd(59), true) {
		t.Errorf("lines 59-60 below the list's bottom count as seen (painted lines %d..%d)", first, last)
	}
	if ed.SeenAsIs(tx.LineStart(first), tx.LineEnd(last), true) && last-first > 14 {
		t.Errorf("%d lines painted in a 200-px list count as seen", last-first+1)
	}
	mid := (first + last) / 2
	if !ed.SeenAsIs(tx.LineStart(mid), tx.LineEnd(mid), true) {
		t.Errorf("control: line %d, painted in the middle of the list, does not count as seen", mid+1)
	}
}
