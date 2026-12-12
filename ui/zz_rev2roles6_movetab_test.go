package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Between frames, when moveTab (ctrl-cmd-right) moves side 0's only tab
// (a file) into side 1 and side 0 collapses, roles() shifts w.lay.body[paneRight]
// (where side 1's tab was painted) into w.lay.body[paneLeft] while
// w.sides[paneLeft].cur is now the moved file (which was painted in old side 0).
// Before the next frame, events on old side 1's painted rect must NOT scroll
// the moved file, report its I-beam cursor over old side 1, or trigger a
// right-click refusal/hold on old side 1.
func TestZZRev2Roles6MoveTabSide0CollapseBetweenFrames(t *testing.T) {
	setup := func(t *testing.T) (w *Workspace, h port.Host, leftBody, rightBody port.Rect, filePtLocal port.Point) {
		t.Helper()
		r := newDefRig(t)
		w, h = r.w, r.h

		// Fill the file in side 0 with 80 lines so scroll and I-beam hit-testing are clear.
		lines := make([]string, 80)
		for i := range lines {
			lines[i] = "var x = Helper() // line of code for moveTab hit-testing"
		}
		ed := w.cur.ed
		ed.SelectRange(paneHost{h}, 0, len(ed.Text()))
		ed.Event(paneHost{h}, port.PasteEvent{Text: strings.Join(lines, "\n") + "\n"})
		ed.PutBack(len(ed.Text()), 0)
		r.frame()

		// Confirm side 0 has only the file and side 1 has only the review.
		if !w.twoSides() || len(w.sides[paneLeft].tabs) != 1 || w.sides[paneLeft].cur.kind != kindFile || w.sides[paneRight].cur.kind != kindReview {
			t.Fatalf("setup want 1-tab file|review, got twoSides=%v leftLen=%d left=%v right=%v",
				w.twoSides(), len(w.sides[paneLeft].tabs), w.sides[paneLeft].cur.kind, w.sides[paneRight].cur.kind)
		}
		leftBody = w.lay.body[paneLeft]
		rightBody = w.lay.body[paneRight]
		if !visible(leftBody) || !visible(rightBody) {
			t.Fatalf("setup bodies not visible: left=%v right=%v", leftBody, rightBody)
		}

		filePtLocal = port.Point{X: w.th.Space.Side + 60, Y: w.th.RowHeight(w.th.Code) / 2}
		if off, ok := w.sides[paneLeft].cur.ed.OffsetAt(filePtLocal); !ok || off <= 0 {
			t.Fatalf("setup: filePtLocal %v did not hit text (ok=%v off=%d)", filePtLocal, ok, off)
		}

		// Between frames (no frame() after this): move side 0's file to side 1 via ctrl-cmd-right.
		w.focusSide(h, paneLeft)
		w.moveTab(h, paneRight)
		if w.twoSides() || w.sides[paneLeft].cur == nil || w.sides[paneLeft].cur.kind != kindFile {
			t.Fatalf("setup after moveTab: twoSides=%v left=%v", w.twoSides(), w.sides[paneLeft].cur)
		}
		return w, h, leftBody, rightBody, filePtLocal
	}

	t.Run("Scroll", func(t *testing.T) {
		w, h, _, rightBody, local := setup(t)
		ed := w.sides[paneLeft].cur.ed
		topBefore := ed.TopLine()

		// Scrolling over old side 1's rect (where review was painted, not the moved file)
		// must NOT scroll the moved file.
		oldReviewPt := port.Point{X: rightBody.Min.X + local.X, Y: rightBody.Min.Y + local.Y}
		w.Event(h, port.ScrollEvent{Pos: oldReviewPt, Delta: port.Point{Y: 120}})
		if got := ed.TopLine(); got != topBefore {
			t.Fatalf("scroll on old side 1 rect (where review was painted) scrolled moved file from TopLine %d to %d", topBefore, got)
		}
	})

	t.Run("PointerShape", func(t *testing.T) {
		w, _, _, rightBody, local := setup(t)

		// Hovering over old side 1's rect (where review was painted) must NOT report
		// I-beam from the moved file (which was painted in old side 0).
		oldReviewPt := port.Point{X: rightBody.Min.X + local.X, Y: rightBody.Min.Y + local.Y}
		if got := w.shapeAt(oldReviewPt); got != port.CursorDefault {
			t.Fatalf("shapeAt on old side 1 rect (where review was painted) = %v, want CursorDefault", got)
		}
	})

	t.Run("RightClickMenu", func(t *testing.T) {
		w, h, _, rightBody, local := setup(t)

		// Right-clicking on old side 1's rect (where review was painted) must NOT
		// route into the moved file and trigger a refusal / R84 hold.
		oldReviewPt := port.Point{X: rightBody.Min.X + local.X, Y: rightBody.Min.Y + local.Y}
		w.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary, Clicks: 1, Pos: oldReviewPt})
		w.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonSecondary, Pos: oldReviewPt})
		if w.dropdown.isMenu() {
			t.Fatalf("right-click on old side 1 rect opened moved file's menu")
		}
		if w.held() {
			t.Fatalf("right-click on old side 1 rect put workspace into R84 hold (%q)", w.Message())
		}
	})
}

// Between frames, when moveTab (ctrl-cmd-left) moves side 1's only tab
// (a file) into side 0 and side 1 closes, w.sides[paneLeft].cur becomes
// the moved file while w.lay.body[paneLeft] still holds old side 0's rect
// (where the review was painted). Before the next frame, events on old side 0's
// rect must NOT scroll the moved file, report its I-beam cursor, or trigger a
// right-click refusal/hold.
func TestZZRev2Roles6MoveTabSide1CollapseBetweenFrames(t *testing.T) {
	r := newDefRig(t)
	w, h := r.w, r.h

	// Fill the file with 80 lines, then place review in side 0 and file in side 1.
	lines := make([]string, 80)
	for i := range lines {
		lines[i] = "var x = Helper() // line of code for moveTab side-1 collapse"
	}
	ed := w.cur.ed
	ed.SelectRange(paneHost{h}, 0, len(ed.Text()))
	ed.Event(paneHost{h}, port.PasteEvent{Text: strings.Join(lines, "\n") + "\n"})
	ed.PutBack(len(ed.Text()), 0)

	// Move file to side 1 (collapses side 0 -> side 0 has [review, file]), then focus file and move to side 1 -> review|file.
	w.focusSide(h, paneLeft)
	w.moveTab(h, paneRight)
	r.frame()
	w.focusSide(h, paneLeft)
	for _, v := range w.sides[paneLeft].tabs {
		if v.kind == kindFile {
			w.switchTo(h, paneLeft, v)
			break
		}
	}
	w.moveTab(h, paneRight)
	r.frame()

	if !w.twoSides() || w.sides[paneLeft].cur.kind != kindReview || w.sides[paneRight].cur.kind != kindFile {
		t.Fatalf("setup want review|file, got twoSides=%v left=%v right=%v",
			w.twoSides(), w.sides[paneLeft].cur.kind, w.sides[paneRight].cur.kind)
	}
	leftBody := w.lay.body[paneLeft]
	if !visible(leftBody) {
		t.Fatalf("setup leftBody not visible: %v", leftBody)
	}
	filePtLocal := port.Point{X: w.th.Space.Side + 60, Y: w.th.RowHeight(w.th.Code) / 2}

	// Between frames: move file from side 1 into side 0 via ctrl-cmd-left.
	w.focusSide(h, paneRight)
	w.moveTab(h, paneLeft)
	if w.twoSides() || w.sides[paneLeft].cur == nil || w.sides[paneLeft].cur.kind != kindFile {
		t.Fatalf("setup after moveTab: twoSides=%v left=%v", w.twoSides(), w.sides[paneLeft].cur)
	}

	oldReviewPt := port.Point{X: leftBody.Min.X + filePtLocal.X, Y: leftBody.Min.Y + filePtLocal.Y}
	ed = w.sides[paneLeft].cur.ed
	topBefore := ed.TopLine()
	w.Event(h, port.ScrollEvent{Pos: oldReviewPt, Delta: port.Point{Y: 120}})
	if got := ed.TopLine(); got != topBefore {
		t.Fatalf("scroll on old side 0 rect (where review was painted) scrolled moved file from TopLine %d to %d", topBefore, got)
	}
	if got := w.shapeAt(oldReviewPt); got != port.CursorDefault {
		t.Fatalf("shapeAt on old side 0 rect (where review was painted) = %v, want CursorDefault", got)
	}
}
