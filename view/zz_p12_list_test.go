package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Attack (4): click 1 on file A's path followed by a fast click 2 (Clicks: 2)
// on file B's path suppresses B's open because List.pathClicked is a single bool
// rather than scoped to the clicked header.
func TestZZP12PathClickedSuppressedAcrossDifferentHeaders(t *testing.T) {
	h1 := headItem(1, HeadFile,
		HeadCell{Role: CellPath, Text: "alpha.go", Action: "openFile"},
		HeadCell{Role: CellFold, Action: "foldFile"},
	)
	h2 := headItem(2, HeadFile,
		HeadCell{Role: CellPath, Text: "beta.go", Action: "openFile"},
		HeadCell{Role: CellFold, Action: "foldFile"},
	)
	x := newListHarness(t, h1, h2)
	var opened []ItemID
	x.l.OnPathClick = func(_ port.Host, id ItemID, _ bool) {
		opened = append(opened, id)
	}
	x.frame()

	r1 := x.l.PathRects(1)
	r2 := x.l.PathRects(2)
	if len(r1) != 1 || len(r2) != 1 {
		t.Fatalf("premise: path rects r1=%v r2=%v", r1, r2)
	}
	p1 := port.Point{X: (r1[0].Min.X + r1[0].Max.X) / 2, Y: (r1[0].Min.Y + r1[0].Max.Y) / 2}
	p2 := port.Point{X: (r2[0].Min.X + r2[0].Max.X) / 2, Y: (r2[0].Min.Y + r2[0].Max.Y) / 2}

	// Click 1 on file A's path.
	pressAt(x.l, x.h, p1, port.ButtonPrimary, 0, 1)
	// Fast click 2 elsewhere — on file B's path.
	pressAt(x.l, x.h, p2, port.ButtonPrimary, 0, 2)

	if len(opened) != 2 || opened[0] != 1 || opened[1] != 2 {
		t.Fatalf("opened = %v, want [1 2] (click 2 on different header B was suppressed by A's pathClicked)", opened)
	}
}

// Attack (3): one-owner-per-pixel when MarkGap == 1 (e.g., host Space.Unit = 1
// at MinSize compact density): boxAt = max(pad, MarkGap + max(pad, FoldW) - 2)
// = 19 < FoldW (20), so CellFold [0, 20) and CellMark [19, ...) overlap and a
// click on CellMark's left edge triggers CellFold.
func TestZZP12FoldAndMarkOneOwnerPerPixelAtCompactZoom(t *testing.T) {
	it := headItem(1, HeadFile,
		HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markFile"},
		HeadCell{Role: CellDir, Text: "pkg/", Action: "openFile"},
		HeadCell{Role: CellPath, Text: "a.go", Action: "openFile"},
		HeadCell{Role: CellFold, Action: "foldFile"},
	)
	x := newListHarness(t, it)
	th := DefaultTheme(false)
	th.Density = DensityCompact
	th.Code.Size = MinSize
	th.Space.Unit = 1
	x.l.SetTheme(th)
	x.W = 240
	var gotAct string
	x.l.OnAction = func(_ port.Host, _ ItemID, act string) { gotAct = act }
	x.frame()

	var hits []headHit
	for _, h := range x.l.hits {
		if h.id == 1 {
			hits = append(hits, h)
		}
	}
	for i := range hits {
		for j := i + 1; j < len(hits); j++ {
			a, b := hits[i].r, hits[j].r
			if a.Min.X < b.Max.X && b.Min.X < a.Max.X && a.Min.Y < b.Max.Y && b.Min.Y < a.Max.Y {
				t.Errorf("overlapping header hit rects on same header: %s %v vs %s %v",
					hits[i].action, a, hits[j].action, b)
			}
		}
	}

	var markHit headHit
	for _, h := range hits {
		if h.action == "markFile" {
			markHit = h
			break
		}
	}
	if markHit.action == "" {
		t.Fatal("premise: no markFile hit rect")
	}
	leftOfMark := port.Point{X: markHit.r.Min.X + 0.25, Y: (markHit.r.Min.Y + markHit.r.Max.Y) / 2}
	pressAt(x.l, x.h, leftOfMark, port.ButtonPrimary, 0, 1)
	if gotAct != "markFile" {
		t.Fatalf("left edge of CellMark (%v) fired %q, want %q", leftOfMark, gotAct, "markFile")
	}
}
