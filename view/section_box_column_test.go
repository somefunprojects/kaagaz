package view

import "testing"

// TestSectionBoxInTheBoxColumn: a section row (HeadLane) lost its "mark
// section" button for a box (the front, 2026-12-02), listed after its name
// (and a hidden section's chevron), which the row's readers find by place,
// and drawn first wherever it is listed. At every width its box is in the
// column of the file head's box (which sits past the fold's chevron), with
// a chevron or without, on the first row, whole wherever the file's box
// is, its name after it; and its target is the box: nothing left of it on
// the row presses it, nor its name after it.
func TestSectionBoxInTheBoxColumn(t *testing.T) {
	code := headItem(1, HeadLane,
		HeadCell{Role: CellTitle, Text: "Code"},
		HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markLane:1"},
		HeadCell{Role: CellDim, Text: "3 of 12 reviewed"})
	hidden := headItem(3, HeadLane,
		HeadCell{Role: CellTitle, Text: "Generated", Action: "section:3"},
		HeadCell{Role: CellFold, Action: "section:3"},
		HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markLane:3"},
		HeadCell{Role: CellDim, Text: "6 files", Action: "section:3"},
		HeadCell{Role: CellDim, Text: "hidden", Action: "section:3"})
	file := headItem(2, HeadFile,
		HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markFile"},
		HeadCell{Role: CellDir, Text: "internal/"}, HeadCell{Role: CellPath, Text: "geometry.go"},
		HeadCell{Role: CellFold, Action: "foldFile"})
	x := newListHarness(t, code, hidden, file)
	box := func(it Item) headPiece {
		for _, p := range x.l.layHead(it).pieces {
			if it.Head.Cells[p.cell].Role == CellMark {
				return p
			}
		}
		t.Fatalf("no box on %v", it.Head.Kind)
		return headPiece{}
	}
	for W := float32(40); W <= 600; W += 4 {
		x.W = W
		x.frame()
		fb := box(file)
		for _, lane := range []Item{code, hidden} {
			lb := box(lane)
			name := lane.Head.Cells[0].Text
			if lb.x != fb.x {
				t.Errorf("at %v: the %s box at x %v, the file box at %v", W, name, lb.x, fb.x)
			}
			if lb.row != 0 {
				t.Errorf("at %v: the %s box is not on the first row: %+v", W, name, lb)
			}
			// whole wherever the file head's box is (below some 56 points
			// neither is: the row's right-hand room comes first)
			if fb.x+fb.w <= fb.end && lb.x+lb.w > lb.end {
				t.Errorf("at %v: the file box is whole, the %s box is not: %+v", W, name, lb)
			}
			if W >= 56 && lb.x+lb.w > lb.end {
				t.Errorf("at %v: the %s box is not whole: %+v", W, name, lb)
			}
			for _, p := range x.l.layHead(lane).pieces {
				if lane.Head.Cells[p.cell].Role == CellTitle && p.row == 0 && p.x < lb.x+lb.w {
					t.Errorf("at %v: the %s title (x %v) is under its box (to %v)", W, name, p.x, lb.x+lb.w)
				}
			}
		}
		// no target of a row covers another cell of it: a press on the
		// section's name is not a press on its box
		for _, it := range []Item{code, hidden, file} {
			pieces := x.l.layHead(it).pieces
			for _, h := range x.l.hits {
				if h.id != it.ID || h.action == "foldFile" || h.action == "section:3" {
					continue
				}
				for _, p := range pieces {
					c := it.Head.Cells[p.cell]
					if c.Action == h.action || p.row != 0 || p.w <= 0 || c.Role == CellFold {
						continue
					}
					if p.x < h.r.Max.X && h.r.Min.X < p.x+p.w {
						t.Errorf("at %v: %v's target %q (%v..%v) covers its cell %v (%v..%v)", W, it.Head.Kind, h.action, h.r.Min.X, h.r.Max.X, c.Role, p.x, p.x+p.w)
					}
				}
			}
		}
		for _, lane := range []Item{code, hidden} {
			act := lane.Head.Cells[0].Action
			act = map[string]string{"": "markLane:1", "section:3": "markLane:3"}[act]
			at, ok := x.l.ActionPoint(lane.ID, act)
			if !ok {
				if W >= 56 {
					t.Errorf("at %v: the %s box has no target", W, lane.Head.Cells[0].Text)
				}
				continue
			}
			lb := box(lane)
			for _, h := range x.l.hits {
				if h.id != lane.ID {
					continue
				}
				if h.action == act && h.r.Min.X < lb.x {
					t.Errorf("at %v: the box's target starts left of it: %v < %v", W, h.r.Min.X, lb.x)
				}
				if h.action != act && h.r.Min.X <= at.X && at.X < h.r.Max.X && h.r.Min.Y <= at.Y && at.Y < h.r.Max.Y {
					t.Errorf("at %v: the box's middle is also %q's target", W, h.action)
				}
			}
		}
	}
}
