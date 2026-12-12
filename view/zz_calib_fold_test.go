package view

import (
	"testing"
)

// BIG: List.undo / List.showing pick folded items whose editor is nil, causing
// undo to fail even when another unfolded excerpt exposes the edited buffer.
//
// ev-calib: finding 15, at the list. The same by the review pane's keys:
// ui TestZZCalibFoldUndoInTheReviewPane.
func TestZZCalibFoldUndoIgnoresFoldedItems(t *testing.T) {
	t.Skip("listed, not fixed (front: only crashes, lost text/comments, wrong answers shown as right): calibration #15, undo picks a folded excerpt (eleventh manager, 2026-11-22; see notes/NEXT.md)")
	_, d1, d2 := twoFileList(t)
	ex1, _ := excerptOf(t, 10, d1, 0, offOfLine(d1, 3))
	ex3, _ := excerptOf(t, 30, d2, 0, offOfLine(d2, 20))
	spacer := headItem(40, HeadItem, HeadCell{Role: CellPlace, Text: "spacer"})
	ex2, _ := excerptOf(t, 20, d1, 0, offOfLine(d1, 3))
	x := newListHarness(t, ex1, ex3, spacer, ex2)
	var said string
	x.l.Say = func(s string) { said = s }
	x.l.ViewUndo = true
	x.H = 120
	x.frame()

	// Fold ex1, scroll down to open ex2 and edit d1 there, then return to ex3
	// so ex2 is out of view and folded ex1 is closer to ex3 than ex2.
	x.fold(true, ex1.ID)
	x.l.ScrollToItem(ex2.ID)
	x.frame()

	before := d1.Buf.Snapshot().Text().String()
	x.l.FocusItem(x.h, ex2.ID)
	x.typ("Z")
	x.frame()
	if d1.Buf.Snapshot().Text().String() == before {
		t.Fatalf("premise: typing into ex2 did not modify document")
	}

	x.l.FocusItem(x.h, ex3.ID)
	x.l.ScrollToItem(ex3.ID)
	x.frame()
	for _, id := range x.l.Visible() {
		if id == ex2.ID {
			t.Fatalf("premise: ex2 must be scrolled out of view while ex3 fills viewport")
		}
	}

	// First press should reveal ex2 and second undo, instead of picking folded ex1 ("not laid out yet").
	x.l.Event(x.h, cmdZ(false))
	x.frame()
	x.l.Event(x.h, cmdZ(false))
	x.frame()
	if d1.Buf.Snapshot().Text().String() != before {
		t.Fatalf("undo failed when folded item ex1 was nearer than open out-of-view ex2 (got len %d, want len %d; UndoPending=%v; Say=%q)",
			len(d1.Buf.Snapshot().Text().String()), len(before), x.l.UndoPending(), said)
	}
}

// SMALL: folding the last item clamps via scrollTo(last, max(0, hh-lineH)); when
// last is a wrapped HeadItem with hh > lineH, innerY becomes > 0 and clips its top row.
//
// ev-calib: finding 16, at the list. The same by cmd-alt-F:
// ui TestZZCalibFoldLastItemInTheReviewPane.
func TestZZCalibFoldLastItemKeepsHeadWhollyInView(t *testing.T) {
	t.Skip("listed, not fixed (front: only crashes, lost text/comments, wrong answers shown as right): calibration #16, folding the last item clips its head (eleventh manager, 2026-11-22; see notes/NEXT.md)")
	_, d1, _ := twoFileList(t)
	longTitle := "very long wrapping item title that forces multiple visual lines in narrow viewport for calibration test"
	head := headItem(100, HeadItem,
		HeadCell{Role: CellMark, Mark: MarkOpen},
		HeadCell{Role: CellPlace, Text: longTitle},
		HeadCell{Role: CellSpring},
		HeadCell{Role: CellButton, Text: "Show"},
	)
	head.Head.Wrap = true
	ex, _ := excerptOf(t, 101, d1, 0, offOfLine(d1, 20))

	x := newListHarness(t, head, ex)
	x.W, x.H = 260, 200
	x.frame()

	l := x.l
	if l.height(l.snap.Item(0)) <= ToUnits(float64(l.lineH)) {
		t.Fatalf("premise: wrapped HeadItem height (%v) must exceed 1 lineH (%v)",
			l.height(l.snap.Item(0)), ToUnits(float64(l.lineH)))
	}

	// Scroll down into the last excerpt, then fold it so head becomes the last visible item.
	x.l.ScrollToItemAt(ex.ID, ToUnits(float64(l.lineH*5)))
	x.frame()
	x.fold(true, ex.ID)
	x.frame()

	if got := l.inner(l.snap.Item(0)); got != 0 {
		t.Errorf("folding last excerpt clipped wrapped HeadItem top row: inner=%v, want 0", got)
	}
	if r, ok := l.ItemRect(head.ID); !ok || r.Min.Y < 0 {
		t.Errorf("folded last HeadItem rect clipped/missing: ok=%v rect=%v", ok, r)
	}
}
