package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL (70aaab4ae): view/list.go:2380 only absorbs the gap above a head row
// when CellMark lands on p.row == 0. On a wrapped folded head with right-side
// cells (CellSpring + "120 lines") in a narrow pane (300 px at 32 pt),
// layHead wraps CellMark onto row 1, shrinking its target from 79 px to 57 px.
func TestZZRHeadsR1WrappedBoxTargetShrinks(t *testing.T) {
	was := func(px, size float32) float32 { return float32(int(px*size/noteSize + 0.5)) }
	it := Item{
		ID: 1, Kind: Header,
		Head: &HeadRow{
			Kind: HeadItem, Wrap: true, Folded: true,
			Cells: []HeadCell{
				{Role: CellFold, Action: "fold"},
				{Role: CellMark, Action: "tick"},
				{Role: CellPlace, Text: "func Initials"},
				{Role: CellSpring},
				{Role: CellDim, Text: "120 lines"},
			},
		},
	}
	const size = MaxSize
	l := NewList(&lazyPerfSource{items: []Item{it}}, port.FontSpec{Size: size})
	t.Cleanup(l.Close)
	l.SetTheme(Theme{Code: port.FontSpec{Family: "Go Mono", Weight: 400, Size: size}})
	c := &recCanvas{}
	l.Frame(&nopHost{}, port.FrameInfo{Now: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC), Size: port.Point{X: 300, Y: 400}, Scale: 1}, c, sizeShaper{})

	want := was(32, size)
	for _, h := range l.hits {
		if h.id == 1 && h.role == CellMark {
			if h.r.Dy() < want {
				t.Errorf("wrapped folded HeadItem box target %v is %v tall at %v pt (W=300), under the %v it was",
					h.r, h.r.Dy(), size, want)
			}
			return
		}
	}
	t.Fatal("premise: no CellMark hit painted")
}

// SMALL (70aaab4ae): view/theme.go:232,241 rounds ItemHead (23) and ItemGap (9)
// independently when scaling with the code face, so at 12 pt (21+8=29 vs 30)
// and 25 pt (44+17=61 vs 62) in MinSize..MaxSize, a file/item checkbox target
// is 1 px shorter than the row was before.
func TestZZRHeadsR1BoxTargetRoundingInHostRange(t *testing.T) {
	was := func(px, size float32) float32 { return float32(int(px*size/noteSize + 0.5)) }
	items := []Item{
		{ID: 1, Kind: Header, Head: &HeadRow{Kind: HeadFile, Cells: []HeadCell{
			{Role: CellFold, Action: "fold"}, {Role: CellMark, Action: "tick"}, {Role: CellPath, Text: "name.go"}}}},
		{ID: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{
			{Role: CellFold, Action: "fold"}, {Role: CellMark, Action: "tick"}, {Role: CellPlace, Text: "func Name"}}}},
	}
	for size := float32(MinSize); size <= MaxSize; size++ {
		l, _ := headFaceList(t, 900, size, items...)
		want := was(32, size)
		for _, h := range l.hits {
			if h.role == CellMark && h.r.Dy() < want {
				t.Errorf("size %v, item %d box target %v is %v tall, under the %v it was",
					size, h.id, h.r, h.r.Dy(), want)
			}
		}
	}
}
