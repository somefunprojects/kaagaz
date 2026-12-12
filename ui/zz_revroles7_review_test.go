package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG 1: PointerGone does not clear hover (the gutter comment button) on file
// tabs that were switched away on the same side.
//
// In hoverButton (ui/commentbutton.go), only each side's current tab (viewOf)
// receives PointerGone, whereas hover (ui/frame.go) sends PointerGone to every
// results list across all tabs. Hovering a file tab, switching to another tab
// on the same side, leaving the window (PointerLeave), and switching back via
// keyboard leaves a ghost comment button painted on the first tab.
func TestZZRevRoles7HoverPointerGoneOnSwitchedAwayFileTab(t *testing.T) {
	w, s, _ := newSearchIn(t, map[string]string{
		"a.go": "package p\nfunc a() {}\n",
		"b.go": "package p\nfunc b() {}\n",
	})
	s.open("b.go")
	var tabA, tabB *vtab
	for _, v := range w.sides[paneLeft].tabs {
		if v.kind == kindFile {
			if strings.HasSuffix(v.file.path, "a.go") {
				tabA = v
			} else if strings.HasSuffix(v.file.path, "b.go") {
				tabB = v
			}
		}
	}
	if tabA == nil || tabB == nil {
		t.Fatalf("setup: expected a.go and b.go tabs on paneLeft, got %v", w.sides[paneLeft].tabs)
	}

	// Switch to a.go on paneLeft and hover over line 1.
	w.switchTo(s.h, paneLeft, tabA)
	s.frame()
	aEd := tabA.ed

	pt := port.Point{
		X: w.lay.body[paneLeft].Min.X + 40,
		Y: w.lay.body[paneLeft].Min.Y + 6,
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: pt})
	s.frame()
	if _, _, _, ok := aEd.CommentButton(); !ok {
		t.Fatal("setup: hovering a.go did not show comment button")
	}

	// Switch to b.go on the same side, then leave the window.
	w.switchTo(s.h, paneLeft, tabB)
	s.frame()
	w.Event(s.h, port.PointerEvent{Kind: port.PointerLeave, Pos: port.Point{X: -1, Y: -1}})
	s.frame()

	// Switch back to a.go via keyboard without moving the pointer back in.
	w.switchTo(s.h, paneLeft, tabA)
	s.frame()
	if _, _, _, ok := aEd.CommentButton(); ok {
		t.Fatalf("a.go still shows comment button after switching away and PointerLeave")
	}
}

// BIG 2: w.capture is not cancelled when the captured tab is closed or switched
// away on a side that still has other tabs.
//
// With w.capture storing physical side (paneLeft/paneRight), closing or
// switching the captured tab while another tab remains on that side leaves
// w.capture set to that side without calling endPress()/CancelPress().
// Subsequent PointerDrag/PointerRelease events are routed to the new tab's
// view (which never received PointerPress), and the old view stays stuck in
// dragging state if still open.
func TestZZRevRoles7CaptureNotCancelledOnTabSwitchOrClose(t *testing.T) {
	makeLines := func(tag string) string {
		var sb strings.Builder
		for i := 0; i < 200; i++ {
			fmt.Fprintf(&sb, "%s line %d alpha beta\n", tag, i+1)
		}
		return sb.String()
	}

	t.Run("UnfocusedFileScrollbarDragThenCloseFile", func(t *testing.T) {
		w, s, _ := newSearchIn(t, map[string]string{
			"a.go": makeLines("a"),
			"b.go": makeLines("b"),
			"c.go": makeLines("c"),
		})
		s.size = port.Point{X: 1800, Y: 1000}
		s.frame()
		// Put b.go and c.go on paneRight, a.go on paneLeft.
		s.open("b.go")
		w.moveTab(s.h, paneRight)
		s.frame()
		s.open("c.go")
		var tabB *vtab
		for _, v := range w.sides[paneRight].tabs {
			if v.kind == kindFile && strings.HasSuffix(v.file.path, "b.go") {
				tabB = v
			}
		}
		if tabB == nil {
			t.Fatal("setup: b.go not on paneRight")
		}
		w.switchTo(s.h, paneRight, tabB)
		w.focusSide(s.h, paneLeft)
		s.frame()
		wantKinds(t, w, "file|file")

		// Start a scrollbar drag on unfocused paneRight (showing b.go).
		lanePt := port.Point{
			X: w.lay.body[paneRight].Max.X - 4,
			Y: (w.lay.body[paneRight].Min.Y + w.lay.body[paneRight].Max.Y) / 2,
		}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: lanePt})
		if w.capture != paneRight {
			t.Fatalf("setup: capture=%v want paneRight", w.capture)
		}

		// Close b.go mid-drag while c.go remains on paneRight.
		if err := w.CloseFile(s.h, "b.go"); err != nil {
			t.Fatalf("CloseFile b.go: %v", err)
		}
		if w.capture != paneNone {
			t.Fatalf("closing captured unfocused file tab left w.capture=%v (now pointing at %v), want paneNone",
				w.capture, w.sides[paneRight].cur.file.path)
		}
	})

	t.Run("ReviewDragThenSwitchToResultsOnSameSide", func(t *testing.T) {
		r := newR801(t)
		w := r.w
		if err := w.OpenMultibuffer(r.s.h, []string{"a.txt:1-3"}); err != nil {
			t.Fatalf("OpenMultibuffer: %v", err)
		}
		r.frames()
		revTab := w.reviewTab()
		if w.whereIs(revTab) != paneRight {
			t.Fatalf("setup: review on %v, want paneRight", w.whereIs(revTab))
		}
		var resTab *vtab
		for _, v := range w.sides[paneRight].tabs {
			if v.kind == kindResults {
				resTab = v
			}
		}
		if resTab == nil {
			t.Fatal("setup: no results tab on paneRight")
		}
		w.switchTo(r.s.h, paneRight, revTab)
		r.frames()

		// Start a press/drag in review on paneRight.
		pt := r.caretPoint()
		w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pt})
		if w.capture != paneRight {
			t.Fatalf("setup: capture=%v want paneRight", w.capture)
		}
		revList := w.rv.code.list

		// Switch paneRight to results mid-drag.
		w.switchTo(r.s.h, paneRight, resTab)
		if w.capture != paneNone {
			t.Fatalf("switching captured side from review to results left w.capture=%v, want paneNone", w.capture)
		}
		if _, dragging := revList.Dragging(); dragging {
			t.Fatalf("switching away from captured review left review list still Dragging()")
		}
	})

	t.Run("ResultsDragThenCloseResultsWithReviewRemaining", func(t *testing.T) {
		r := newR801(t)
		w := r.w
		if err := w.OpenMultibuffer(r.s.h, []string{"a.txt:1-3"}); err != nil {
			t.Fatalf("OpenMultibuffer: %v", err)
		}
		r.frames()
		var resTab *vtab
		for _, v := range w.sides[paneRight].tabs {
			if v.kind == kindResults {
				resTab = v
			}
		}
		if resTab == nil {
			t.Fatal("setup: no results tab on paneRight")
		}
		w.switchTo(r.s.h, paneRight, resTab)
		r.frames()

		pt := port.Point{
			X: (w.lay.body[paneRight].Min.X + w.lay.body[paneRight].Max.X) / 2,
			Y: w.lay.body[paneRight].Min.Y + 40,
		}
		w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: pt})
		if w.capture != paneRight {
			t.Fatalf("setup: capture=%v want paneRight", w.capture)
		}

		// Close results mid-drag while review remains on paneRight.
		w.closeResults(r.s.h, resTab, false)
		if w.capture != paneNone {
			t.Fatalf("closing captured results tab left w.capture=%v (now pointing at review), want paneNone", w.capture)
		}
	})
}

// BIG 3: inEdge in pointer (ui/frame.go) hardcodes sq == paneRight and checks
// e.Pos.X < w.lay.divider.Max.X + Unit without checking !w.bottom.
//
//  1. In review|file (review on paneLeft), clicking the divider's left grip
//     inside paneLeft's body fails to set OffText/Refused because inEdge checks
//     sq == paneRight.
//  2. In a top/bottom split (w.bottom == true, review on paneRight),
//     w.lay.divider.Max.X == W, so inEdge is true for EVERY click inside
//     paneRight's body, including clicks inside an open comment box!
func TestZZRevRoles7OffTextDividerEdgeAsymmetry(t *testing.T) {
	t.Run("ReviewOnLeftDividerGripSetsOffTextRefused", func(t *testing.T) {
		r := newR801(t)
		w := r.w
		w.focusSide(r.s.h, paneRight)
		w.moveTab(r.s.h, paneLeft)
		r.frames()
		for _, v := range w.sides[paneLeft].tabs {
			if v.kind == kindFile {
				w.switchTo(r.s.h, paneLeft, v)
				w.moveTab(r.s.h, paneRight)
				break
			}
		}
		r.frames()
		wantKinds(t, w, "review|file")
		if w.bottom {
			w.turnSplit(r.s.h)
			r.frames()
		}

		w.focusSide(r.s.h, paneLeft)
		r.frames()
		l := w.listOf(paneLeft)
		l.OffText, l.Refused = false, false

		gripPt := port.Point{
			X: w.lay.divider.Min.X - 2,
			Y: (w.lay.body[paneLeft].Min.Y + w.lay.body[paneLeft].Max.Y) / 2,
		}
		if !w.onDivider(gripPt) || !in(w.lay.body[paneLeft], gripPt) {
			t.Fatalf("setup: gripPt %v not in divider (%v) and paneLeft body (%v)", gripPt, w.lay.divider, w.lay.body[paneLeft])
		}
		w.Event(r.s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: gripPt})
		w.Event(r.s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: gripPt})
		if !l.OffText || !l.Refused {
			t.Fatalf("clicking divider grip in review|file (review on paneLeft) left OffText=%v Refused=%v, want true/true", l.OffText, l.Refused)
		}
	})
}
