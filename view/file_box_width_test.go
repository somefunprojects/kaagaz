package view

import "testing"

// TestFileBoxKeepsTheCountsRoom: the review's file head lost its "mark
// file" button for the items' box, first in the head (the owner's ask). At
// every width where the head with the button showed its +N −M counts
// whole, the head with the box does too (R114: the counts fit as before).
func TestFileBoxKeepsTheCountsRoom(t *testing.T) {
	tail := []HeadCell{
		{Role: CellDir, Text: "internal/some/deeper/"}, {Role: CellPath, Text: "geometry.go"},
		{Role: CellDim, Text: "modified"}, {Role: CellAdded, Text: "+1234"}, {Role: CellRemoved, Text: "−567"},
		{Role: CellFold, Action: "foldFile"},
	}
	button := headItem(1, HeadFile, append(append([]HeadCell{}, tail...),
		HeadCell{Role: CellSpring}, HeadCell{Role: CellButton, Text: "mark file", Action: "markFile"})...)
	box := headItem(2, HeadFile, append([]HeadCell{{Role: CellMark, Mark: MarkOpen, Action: "markFile"}}, tail...)...)
	x := newListHarness(t, button, box)
	whole := func(it Item, role CellRole) bool {
		hl := x.l.layHead(it)
		for _, p := range hl.pieces {
			cl := it.Head.Cells[p.cell]
			if cl.Role == role {
				return p.x+p.w <= p.end && p.w >= x.l.cellWidth(x.l.shaper, HeadFile, cl)
			}
		}
		return false
	}
	shown := 0
	for W := float32(40); W <= 600; W += 4 {
		x.W = W
		x.frame()
		for _, role := range []CellRole{CellAdded, CellRemoved, CellPath} {
			if whole(button, role) && !whole(box, role) {
				t.Errorf("at %v: cell %v whole with the button, not with the box", W, role)
			}
			if whole(box, role) {
				shown++
			}
		}
	}
	if shown == 0 {
		t.Fatal("premise: no width showed the counts")
	}
}
