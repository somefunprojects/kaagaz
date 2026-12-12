package view

import "testing"

// A folder and the file name after it read as one path: no gap between a
// CellDir and the CellPath that follows it; every other pair keeps CellGap.
func TestHeadFolderAndNameHaveNoGap(t *testing.T) {
	x := newListHarness(t,
		headItem(1, HeadFile,
			HeadCell{Role: CellDir, Text: "ui/"},
			HeadCell{Role: CellPath, Text: "review.go"},
			HeadCell{Role: CellPlace, Text: "lines 1-2"}),
		headItem(2, HeadFile,
			HeadCell{Role: CellDir, Text: "ui/"},
			HeadCell{Role: CellPlace, Text: "lines 1-2"}),
	)
	cg := float32(x.l.Style.CellGap)
	if cg == 0 {
		t.Fatal("style has no CellGap: the test proves nothing")
	}
	one := x.l.heads[1].pieces
	if len(one) != 3 {
		t.Fatalf("pieces = %d, want 3", len(one))
	}
	if got := one[1].x - (one[0].x + one[0].w); got != 0 {
		t.Errorf("gap between folder and name = %v, want 0", got)
	}
	if got := one[2].x - (one[1].x + one[1].w); got != cg {
		t.Errorf("gap after the name = %v, want CellGap %v", got, cg)
	}
	two := x.l.heads[2].pieces
	if got := two[1].x - (two[0].x + two[0].w); got != cg {
		t.Errorf("gap after a folder with no name next = %v, want CellGap %v", got, cg)
	}
}

// In a head that is cut short the name survives whole and the folder is
// what is shortened.
func TestHeadNarrowKeepsTheName(t *testing.T) {
	x := newListHarness(t, headItem(1, HeadFile,
		HeadCell{Role: CellDir, Text: "internal/very/long/folder/"},
		HeadCell{Role: CellPath, Text: "review.go"},
		HeadCell{Role: CellPlace, Text: "lines 1-2"}))
	x.W = 200 // folder 26 chars = 208 at 8 per char: more than the row
	x.frame()
	c := x.frame()
	var name, dir bool
	for _, g := range c.glyphs {
		name = name || g.text == "review.go"
		dir = dir || g.text == "internal/very/long/folder/"
	}
	if !name {
		t.Errorf("the name was cut: glyph runs %v", c.glyphs)
	}
	if dir {
		t.Errorf("the folder was shown whole in a row too narrow for it")
	}
}
