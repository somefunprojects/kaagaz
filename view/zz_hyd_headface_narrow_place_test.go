package view

import (
	"strings"
	"testing"
)

// SMALL: at narrow or zoomed widths where CellPlace in CodeFont sits on row 0
// with 0 < limit()-x < width("…"), layHead keeps it on row 0 instead of
// wrapping to row 1; Fit returns "" and the declaration name disappears while
// counts wrap to row 1.
func TestZZHydHeadfaceNarrowFoldedPlaceVanishes(t *testing.T) {
	item := Item{ID: 1, Kind: Header, Head: &HeadRow{Kind: HeadItem, Wrap: true, Folded: true, Cells: []HeadCell{
		{Role: CellFold, Action: "fold"},
		{Role: CellMark, Mark: MarkOpen, Action: "mark"},
		{Role: CellPlace, Text: "func ChangedLines"},
		{Role: CellAdded, Text: "+13"},
		{Role: CellSpring},
		{Role: CellDim, Text: "15 lines"},
		{Role: CellSuspicion, Text: "unsaved"},
	}}}
	_, c := headFaceList(t, 228, 18, item)
	for _, g := range c.glyphs {
		if strings.HasPrefix(g.text, "f") || strings.Contains(g.text, "…") {
			return
		}
	}
	t.Fatalf("at w=228 size=18: CellPlace vanished completely while other cells painted %+v", c.glyphs)
}
