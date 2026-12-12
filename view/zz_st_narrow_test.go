package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL: On hideable section rows (HeadLane with CellFold), CellFold's hit
// rect [MarkGap, MarkGap+max(PadX,FoldW)) overlaps the drawn checkbox starting
// at box.x+2 (and covers the checkbox's visual center when narrow widths wrap
// CellMark to row 1 at x=PadX); at narrow widths where boxAt==PadX (W=48 at
// size 12-13), CellMark fails to wrap and is clipped.
func TestZZStSectionBoxHitAndPointerNarrow(t *testing.T) {
	cases := []struct {
		name    string
		size    float32
		density Density
		width   float32
	}{
		{"normal_size9_300", 9, DensityNormal, 300},
		{"normal_size9_40", 9, DensityNormal, 40},
		{"compact_size10_300", 10, DensityCompact, 300},
		{"compact_size10_40", 10, DensityCompact, 40},
		{"normal_size12_48", 12, DensityNormal, 48},
		{"normal_size13_300", 13, DensityNormal, 300},
		{"normal_size13_48", 13, DensityNormal, 48},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			it := headItem(3, HeadLane,
				HeadCell{Role: CellTitle, Text: "Generated", Action: "section:3"},
				HeadCell{Role: CellFold, Action: "section:3"},
				HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markLane:3"},
				HeadCell{Role: CellDim, Text: "6 files", Action: "section:3"},
				HeadCell{Role: CellDim, Text: "hidden", Action: "section:3"},
			)
			it.Head.Wrap = true
			it.Head.Folded = true
			x := newListHarness(t, it)
			th := DefaultTheme(false)
			th.Code.Size = tc.size
			th.Density = tc.density
			x.l.SetTheme(th)
			x.W = tc.width
			var got string
			x.l.OnAction = func(_ port.Host, _ ItemID, act string) { got = act }
			x.frame()

			hl := x.l.layHead(it)
			st := &x.l.Style
			gap, h := st.headSize(HeadLane)
			var box headPiece
			found := false
			for _, p := range hl.pieces {
				if it.Head.Cells[p.cell].Role == CellMark {
					box = p
					found = true
					break
				}
			}
			if !found {
				t.Fatal("premise: no CellMark piece laid out")
			}
			if tc.width >= 48 && box.x+box.w > box.end {
				t.Errorf("box clipped at W=%v: box=%+v end=%v", tc.width, box, box.end)
			}
			cy := float32(gap) + float32(box.row)*float32(h) + float32(h)/2
			center := port.Point{X: box.x + float32(st.MarkR) + 2, Y: cy}
			leftEdge := port.Point{X: box.x + 2, Y: cy}
			for label, pt := range map[string]port.Point{"center": center, "leftEdge": leftEdge} {
				if pt.X >= min(box.x+box.w, box.end) {
					continue
				}
				got = ""
				x.l.pointer(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: pt, Clicks: 1})
				if got != "markLane:3" {
					t.Errorf("%s (%+v, box=%+v, end=%v): click fired %q, want %q (FoldW=%v PadX=%v MarkGap=%v MarkR=%v)",
						label, pt, box, box.end, got, "markLane:3", st.FoldW, st.PadX, st.MarkGap, st.MarkR)
				}
				if u := x.l.UnderAt(pt); u.Kind != UnderAction || u.Action != "markLane:3" {
					t.Errorf("%s (%+v): UnderAt = %+v, want UnderAction markLane:3", label, pt, u)
				}
			}
		})
	}
}
