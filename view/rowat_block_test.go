package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/rowtree"
)

// Ruling R21 (rowtree DECISIONS 27): RowAt names only rows that exist; At
// names blocks. A widget standing in for a range of lines is a block Above
// the first of them, all of them without rows. The editor's two callers of
// RowAt, Editor.hit and setScrollU, index the row they are given, so for a
// y inside such a block they must get a row that exists.
//
// The view has no widget click dispatch (it adds no blocks of its own), so
// the widget side is checked as At naming the block; the tree is given the
// widget here by hand.
func TestRowAtInsideBlockOverRowlessLines(t *testing.T) {
	x := newHarness(t, numbered(200))
	e := x.ed
	if e.wrapW != 0 {
		t.Fatalf("test assumes no soft wrap (wrapW %v): a wrap would lay the hidden lines out again", e.wrapW)
	}
	const first, last = 5, 9
	var id rowtree.BlockID
	e.tree = e.tree.SetWraps(first, last, 0)
	e.tree, id = e.tree.AddBlock(first, rowtree.Above, 0, 3.5*float64(e.lineH))
	if err := e.tree.Err(); err != nil {
		t.Fatal(err)
	}
	for i := first; i <= last; i++ {
		if e.tree.HasRow(i, 0) {
			t.Fatalf("line %d still has a row", i)
		}
	}
	blockTop := e.tree.RowTop(first-1, 0) + float64(e.lineH)
	blockH := 3.5 * float64(e.lineH)
	ys := []float64{blockTop, blockTop + 1, blockTop + blockH/2, blockTop + blockH - 1.0/64}

	validOff := func(what string, off int) {
		t.Helper()
		if off < 0 || off > e.text.Len() {
			t.Fatalf("%s: offset %d outside [0, %d]", what, off, e.text.Len())
		}
		if l := e.pt(off).Line; !e.tree.HasRow(l, 0) {
			t.Fatalf("%s: offset %d is on line %d, which has no row", what, off, l)
		}
	}

	for _, y := range ys {
		// The widget: At names the block.
		if p := e.tree.At(y); p.Block != id || p.Line != first {
			t.Fatalf("At(%v) = %+v, want block %d on line %d", y, p, id, first)
		}
		// The row: RowAt names one that exists.
		if l, r := e.heights().RowAt(treeUnits(y)); !e.tree.HasRow(l, r) {
			t.Fatalf("Heights.RowAt(%v) = %d,%d: no such row", y, l, r)
		}
		if l := e.heights().LineAt(treeUnits(y)); !e.tree.HasRow(l, 0) {
			t.Fatalf("Heights.LineAt(%v) = %d: line has no row", y, l)
		}

		// hit, with the viewport at the top of the document.
		e.placeAnchor(0, 0)
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("hit at y %v panicked: %v", y, r)
				}
			}()
			off, _ := e.hit(port.Point{X: e.textLeft() + 3*testCW, Y: float32(y)})
			validOff("hit", off)
		}()

		// setScrollU to a y inside the block.
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("setScrollU(%v) panicked: %v", y, r)
				}
			}()
			e.setScrollU(treeUnits(y))
			validOff("setScrollU anchor", e.anchorOff)
			al, ar, _ := e.anchorRow()
			if !e.tree.HasRow(al, ar) {
				t.Fatalf("setScrollU(%v): anchor on line %d row %d, which does not exist", y, al, ar)
			}
		}()
	}
}
