package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/rowtree"
)

// Promise (R21: "RowAt names only rows that exist"; the view's callers
// Editor.hit and setScrollU index the row they are given). Repro: a widget
// block stands in for EVERY line of the document (SetWraps(0, last, 0) +
// AddBlock(0, Above)), the case a whole-file preview widget makes; RowAt at
// a y inside the block answers line 0 row 0 (rowNear's "Rows() == 0"
// branch), a row that does not exist, and hit/setScrollU are handed it.
func TestZZReview4RowAtWhenNoLineHasARow(t *testing.T) {
	x := newHarness(t, numbered(20))
	e := x.ed
	last := e.tree.Count() - 1
	e.tree = e.tree.SetWraps(0, last, 0)
	var id rowtree.BlockID
	e.tree, id = e.tree.AddBlock(0, rowtree.Above, 0, 5*float64(e.lineH))
	if err := e.tree.Err(); err != nil {
		t.Fatal(err)
	}
	y := 2 * float64(e.lineH)
	if p := e.tree.At(y); p.Block != id {
		t.Fatalf("At(%v) = %+v, want the block", y, p)
	}
	if l, r := e.heights().RowAt(treeUnits(y)); !e.tree.HasRow(l, r) {
		t.Errorf("Heights.RowAt(%v) = %d,%d: no such row (no line has a row)", y, l, r)
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("hit at y %v panicked: %v", y, r)
			}
		}()
		e.placeAnchor(0, 0)
		e.hit(port.Point{X: e.textLeft() + 3*testCW, Y: float32(y)})
	}()
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("setScrollU(%v) panicked: %v", y, r)
			}
		}()
		e.setScrollU(treeUnits(y))
		if al, ar, _ := e.anchorRow(); !e.tree.HasRow(al, ar) {
			t.Errorf("setScrollU(%v): anchor on line %d row %d, which does not exist", y, al, ar)
		}
	}()
}
