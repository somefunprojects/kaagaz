package view

import (
	"fmt"
	"testing"
)

// The review's heads got shorter (2026-12-13: the owner's ask) without a
// head's box or chevron getting a smaller target. At 10, 13 and 32 px a
// box's target is at least as tall and as wide as the head's row was
// before (a file's or an item's: 32 at 13; a section's: 36) and as wide
// as the box and the room to its right, and a chevron's at least that tall
// and FoldW wide. No two of them overlap: a
// press reaches one control.
func TestHeadTargetsKeepTheirSize(t *testing.T) {
	was := func(px, size float32) float32 { return float32(int(px*size/noteSize + 0.5)) } // a length of note 14 at size, as defaultSpace scales it
	items := []Item{
		{ID: 1, Kind: Header, Head: &HeadRow{Kind: HeadLane, Cells: []HeadCell{
			{Role: CellMark, Action: "tick"}, {Role: CellTitle, Text: "Code"}, {Role: CellDim, Text: "0 of 5 reviewed"}}}},
		{ID: 2, Kind: Header, Head: &HeadRow{Kind: HeadFile, Cells: []HeadCell{
			{Role: CellFold, Action: "fold"}, {Role: CellMark, Action: "tick"}, {Role: CellPath, Text: "name.go"}, {Role: CellAdded, Text: "+8"}}}},
		{ID: 3, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{
			{Role: CellFold, Action: "fold"}, {Role: CellMark, Action: "tick"}, {Role: CellPlace, Text: "func Initials"}, {Role: CellAdded, Text: "+3"}}}},
		{ID: 4, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{
			{Role: CellFold, Action: "fold"}, {Role: CellMark, Action: "tick"}, {Role: CellPlace, Text: "func Name"}}}},
	}
	for _, size := range []float32{10, 13, 32} {
		l, _ := headFaceList(t, 900, size, items...)
		row := map[ItemID]float32{1: was(36, size), 2: was(32, size), 3: was(32, size), 4: was(32, size)}
		seen := map[string]bool{}
		var targets []headHit
		for _, h := range l.hits {
			if h.role != CellMark && h.role != CellFold {
				continue
			}
			what := fmt.Sprintf("size %v, item %d's %s", size, h.id, map[CellRole]string{CellMark: "box", CellFold: "chevron"}[h.role])
			seen[what] = true
			targets = append(targets, h)
			if h.r.Dy() < row[h.id] {
				t.Errorf("%s: target %v is %v tall, under the %v it was", what, h.r, h.r.Dy(), row[h.id])
			}
			wide := float32(2*l.Style.MarkR + l.Style.MarkGap) // a box's: it and the room to its right, up to the next cell (the name)
			if h.role == CellFold {
				wide = float32(l.Style.FoldW)
			}
			if h.r.Dx() < wide {
				t.Errorf("%s: target %v is %v wide, want at least %v", what, h.r, h.r.Dx(), wide)
			}
		}
		for _, id := range []ItemID{1, 2, 3, 4} {
			if what := fmt.Sprintf("size %v, item %d's box", size, id); !seen[what] {
				t.Errorf("%s: no target painted", what)
			}
		}
		for i, a := range targets {
			for _, b := range targets[i+1:] {
				if min(a.r.Max.X, b.r.Max.X) > max(a.r.Min.X, b.r.Min.X) && min(a.r.Max.Y, b.r.Max.Y) > max(a.r.Min.Y, b.r.Min.Y) {
					t.Errorf("size %v: item %d's target %v and item %d's %v overlap", size, a.id, a.r, b.id, b.r)
				}
			}
		}
	}
}
