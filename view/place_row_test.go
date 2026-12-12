package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// placeHead lays out one wrapping item head of cells at width w (8 px a
// rune) and returns its layout.
func placeHead(t *testing.T, w float32, cells ...HeadCell) *headLay {
	t.Helper()
	it := Item{ID: 1, Kind: Header, Head: &HeadRow{Kind: HeadItem, Wrap: true, Cells: cells}}
	l := NewList(&lazyPerfSource{items: []Item{it}}, port.FontSpec{Size: 13})
	t.Cleanup(l.Close)
	l.Frame(&nopHost{}, port.FrameInfo{Now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC), Size: port.Point{X: w, Y: 400}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	return l.layHead(it)
}

func pieceOf(hl *headLay, cell int) []headPiece {
	var out []headPiece
	for _, p := range hl.pieces {
		if p.cell == cell {
			out = append(out, p)
		}
	}
	return out
}

// A place that fits takes its own width: the cells after it go beside it
// on its row while they fit; a place too long for its row is cut at the
// row's end, on one row, and the cells after it go on the next rows.
func TestPlaceOneRowBesideItsCells(t *testing.T) {
	cells := func(place string) []HeadCell {
		return []HeadCell{{Role: CellMark}, {Role: CellPlace, Text: place}, {Role: CellRemoved, Text: "−1"},
			{Role: CellSuspicion, Text: "public API changed"}, {Role: CellSuspicion, Text: "declaration removed"}}
	}
	// short: the head is one row
	hl := placeHead(t, 800, cells("func Run")...)
	pl, rm := pieceOf(hl, 1), pieceOf(hl, 2)
	if len(pl) != 1 || pl[0].row != 0 || pl[0].w != 8*8 || len(rm) != 1 || rm[0].row != 0 || rm[0].x <= pl[0].x+pl[0].w-1 || rm[0].x > pl[0].x+pl[0].w+40 {
		t.Errorf("short place: place %+v, −1 %+v; want both on row 0, −1 just after the place", pl, rm)
	}
	if hl.rows != 1 || hl.cut {
		t.Errorf("short place: %d rows, cut %v; want 1, false", hl.rows, hl.cut)
	}

	// the owner's case at a medium width: the place whole on row 0, −1
	// beside it, the tags after on rows of their own
	const owner = "const CmdComment … 70 names"
	const ownerW = 26*8 + 16 // fakeShaper: "…" is two cells
	hl = placeHead(t, 340, cells(owner)...)
	pl, rm = pieceOf(hl, 1), pieceOf(hl, 2)
	if len(pl) != 1 || pl[0].row != 0 || pl[0].w != ownerW {
		t.Errorf("owner's case at 340: place %+v; want whole on row 0", pl)
	}
	if len(rm) != 1 || rm[0].row != 0 {
		t.Errorf("owner's case at 340: −1 %+v; want on row 0 beside the place", rm)
	}
	if hl.cut {
		t.Error("owner's case at 340: cut, want nothing cut")
	}

	// narrow: the place cut on row 0, nothing of it on another row
	hl = placeHead(t, 200, cells(owner)...)
	pl = pieceOf(hl, 1)
	if len(pl) != 1 || pl[0].row != 0 || pl[0].x+pl[0].w > pl[0].end || pl[0].w >= ownerW {
		t.Errorf("owner's case at 200: place %+v; want one piece on row 0 cut at its end", pl)
	}
	if rm = pieceOf(hl, 2); len(rm) != 1 || rm[0].row == 0 {
		t.Errorf("owner's case at 200: −1 %+v; want on a later row", rm)
	}
}
