package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL: CellFold's 20px floor hit rect (FoldW = max(20, Side)) starts at
// MarkGap and is matched before CellMark, so at small text sizes (R78) or
// compact density it covers the visual center of the file header's tick box:
// clicking the center of the checkbox fires foldFile instead of markFile.
func TestZZNeonFileTickHitTargetVsFoldChevron(t *testing.T) {
	cases := []struct {
		name    string
		size    float32
		density Density
		folded  bool
		width   float32
	}{
		{"normal_size9_open", 9, DensityNormal, false, 300},
		{"normal_size9_folded", 9, DensityNormal, true, 160},
		{"compact_size10_open", 10, DensityCompact, false, 300},
		{"compact_size10_folded", 10, DensityCompact, true, 160},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			it := headItem(1, HeadFile,
				HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markFile"},
				HeadCell{Role: CellDir, Text: "internal/pkg/"},
				HeadCell{Role: CellPath, Text: "geometry.go"},
				HeadCell{Role: CellDim, Text: "modified"},
				HeadCell{Role: CellAdded, Text: "+12"},
				HeadCell{Role: CellRemoved, Text: "−3"},
				HeadCell{Role: CellFold, Action: "foldFile"},
			)
			it.Head.Folded = tc.folded
			x := newListHarness(t, it)
			th := DefaultTheme(false)
			th.Code.Size = tc.size
			th.Density = tc.density
			x.l.SetTheme(th)
			x.W = tc.width
			var got string
			x.l.OnAction = func(_ port.Host, _ ItemID, act string) { got = act }
			x.frame()

			// Painted visual center of the CellMark checkbox (paintHead):
			// Checkbox is centered at (p.x + MarkR + 2, top + hh/2).
			hl := x.l.layHead(it)
			st := &x.l.Style
			gap, h := st.headSize(HeadFile)
			var boxCenter port.Point
			found := false
			for _, p := range hl.pieces {
				if it.Head.Cells[p.cell].Role == CellMark {
					boxCenter = port.Point{
						X: p.x + float32(st.MarkR) + 2,
						Y: float32(gap) + float32(p.row)*float32(h) + float32(h)/2,
					}
					found = true
					break
				}
			}
			if !found {
				t.Fatal("premise: no CellMark piece laid out")
			}
			x.l.pointer(x.h, port.PointerEvent{Kind: port.PointerPress, Pos: boxCenter, Clicks: 1})
			if got != "markFile" {
				t.Errorf("clicking visual center %+v of file tick box fired %q instead of \"markFile\" (FoldW=%v PadX=%v MarkGap=%v MarkR=%v)",
					boxCenter, got, st.FoldW, st.PadX, st.MarkGap, st.MarkR)
			}
		})
	}
}
