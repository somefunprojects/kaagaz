package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Between frames, when side 0's last tab closes, roles() collapses side 1 into
// w.sides[paneLeft] and clears w.sides[paneRight], while w.lay.body[paneLeft]
// still holds the closed side 0's painted rectangle and w.lay.body[paneRight]
// still holds the surviving side 1's painted rectangle. Before the next frame,
// sideAt (and therefore right-click menu, scroll, and pointer shape) must not
// route events on the closed side 0's rect to the surviving tab, nor drop
// events on the surviving tab's actual painted rect.
func TestZZRevRoles6CollapseSide0BetweenFrames(t *testing.T) {
	setup := func(t *testing.T) (w *Workspace, h port.Host, leftBody, rightBody port.Rect, filePtLocal port.Point) {
		t.Helper()
		r := newDefRig(t)
		w, h = r.w, r.h

		// Give the file enough lines so vertical scrolling visibly moves TopLine.
		lines := make([]string, 80)
		for i := range lines {
			lines[i] = "var x = Helper() // line of code for scroll and menu hit-testing"
		}
		ed := w.cur.ed
		ed.SelectRange(paneHost{h}, 0, len(ed.Text()))
		ed.Event(paneHost{h}, port.PasteEvent{Text: strings.Join(lines, "\n") + "\n"})
		// Put caret at end so any unexpected move to line 1 is obvious.
		ed.SelectRange(paneHost{h}, len(ed.Text()), len(ed.Text()))
		// Reset scroll to top so TopLine() starts at 0.
		ed.PutBack(len(ed.Text()), 0)

		// Put review in side 0 and the file in side 1:
		// move file to side 1, then move review to side 0.
		w.focusSide(h, paneLeft)
		w.moveTab(h, paneRight) // moves file from side 0 to side 1; side 0 empties and collapses to side 0
		r.frame()
		// Now side 0 has both review and file. Focus file and move it to side 1.
		w.focusSide(h, paneLeft)
		if w.sides[paneLeft].cur.kind != kindFile {
			for _, v := range w.sides[paneLeft].tabs {
				if v.kind == kindFile {
					w.switchTo(h, paneLeft, v)
					break
				}
			}
		}
		w.moveTab(h, paneRight)
		r.frame()

		if !w.twoSides() || w.sides[paneLeft].cur.kind != kindReview || w.sides[paneRight].cur.kind != kindFile {
			t.Fatalf("setup want review|file, got twoSides=%v left=%v right=%v",
				w.twoSides(), w.sides[paneLeft].cur.kind, w.sides[paneRight].cur.kind)
		}
		leftBody = w.lay.body[paneLeft]
		rightBody = w.lay.body[paneRight]
		if !visible(leftBody) || !visible(rightBody) {
			t.Fatalf("setup bodies not visible: left=%v right=%v", leftBody, rightBody)
		}

		// Pick a local point over text on line 1 of the file.
		filePtLocal = port.Point{X: w.th.Space.Side + 60, Y: w.th.RowHeight(w.th.Code) / 2}
		if off, ok := w.sides[paneRight].cur.ed.OffsetAt(filePtLocal); !ok || off <= 0 {
			t.Fatalf("setup: filePtLocal %v did not hit text (ok=%v off=%d)", filePtLocal, ok, off)
		}

		// Between frames (no frame() after this): close review in side 0 so side 0 collapses.
		w.closeReviewNow(h, paneLeft, w.sides[paneLeft].cur)
		if w.twoSides() || w.sides[paneLeft].cur == nil || w.sides[paneLeft].cur.kind != kindFile {
			t.Fatalf("setup after collapse: twoSides=%v left=%v", w.twoSides(), w.sides[paneLeft].cur)
		}
		return w, h, leftBody, rightBody, filePtLocal
	}

	t.Run("RightClickMenu", func(t *testing.T) {
		w, h, leftBody, rightBody, local := setup(t)
		ed := w.sides[paneLeft].cur.ed
		caretBefore := ed.Selections().Main().Head

		// Right-click on the closed side 0's old rect must NOT open the surviving file's menu or move its caret.
		closedPt := port.Point{X: leftBody.Min.X + local.X, Y: leftBody.Min.Y + local.Y}
		w.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary, Clicks: 1, Pos: closedPt})
		w.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonSecondary, Pos: closedPt})
		if w.dropdown.isMenu() {
			t.Fatalf("right-click on closed side 0's old rect opened surviving file's menu")
		}
		if got := ed.Selections().Main().Head; got != caretBefore {
			t.Fatalf("right-click on closed side 0's old rect moved surviving file's caret from %d to %d", caretBefore, got)
		}

		// Right-click on the surviving file's actual painted rect (old side 1) must open its menu.
		livePt := port.Point{X: rightBody.Min.X + local.X, Y: rightBody.Min.Y + local.Y}
		w.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary, Clicks: 1, Pos: livePt})
		w.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonSecondary, Pos: livePt})
		if !w.dropdown.isMenu() {
			t.Fatalf("right-click on surviving file's painted rect did not open menu")
		}
	})

	t.Run("Scroll", func(t *testing.T) {
		w, h, leftBody, rightBody, local := setup(t)
		ed := w.sides[paneLeft].cur.ed
		topBefore := ed.TopLine()

		// Scrolling over the closed side 0's old rect must NOT scroll the surviving file.
		closedPt := port.Point{X: leftBody.Min.X + local.X, Y: leftBody.Min.Y + local.Y}
		w.Event(h, port.ScrollEvent{Pos: closedPt, Delta: port.Point{Y: 120}})
		if got := ed.TopLine(); got != topBefore {
			t.Fatalf("scroll on closed side 0's old rect scrolled surviving file from TopLine %d to %d", topBefore, got)
		}

		// Scrolling over the surviving file's actual painted rect must scroll it.
		livePt := port.Point{X: rightBody.Min.X + local.X, Y: rightBody.Min.Y + local.Y}
		w.Event(h, port.ScrollEvent{Pos: livePt, Delta: port.Point{Y: 120}})
		if got := ed.TopLine(); got == topBefore {
			t.Fatalf("scroll on surviving file's painted rect did not scroll it (TopLine stayed %d)", got)
		}
	})

	t.Run("PointerShape", func(t *testing.T) {
		w, _, leftBody, rightBody, local := setup(t)

		// Hovering over the closed side 0's old rect must NOT report I-beam from the surviving file.
		closedPt := port.Point{X: leftBody.Min.X + local.X, Y: leftBody.Min.Y + local.Y}
		if got := w.shapeAt(closedPt); got != port.CursorDefault {
			t.Fatalf("shapeAt on closed side 0's old rect = %v, want CursorDefault", got)
		}

		// Hovering over the surviving file's actual painted rect must report I-beam over its text.
		livePt := port.Point{X: rightBody.Min.X + local.X, Y: rightBody.Min.Y + local.Y}
		if got := w.shapeAt(livePt); got != port.CursorText {
			t.Fatalf("shapeAt on surviving file's painted rect = %v, want CursorText", got)
		}
	})
}
