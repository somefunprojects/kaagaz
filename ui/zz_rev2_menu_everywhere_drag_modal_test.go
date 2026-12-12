package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// P1 / lost secondary release: after a secondary press whose release never
// arrived, the next primary click on a close modal button clears menuPressHeld
// and acts cleanly. (Round 3 deleted PrimaryClickWhileSecondaryHeld, which
// depended on a two-button release order outside the narrowed promise.)
func TestZZRev2MenuEverywhereModalButtonSwallowedWhileMenuPressHeld(t *testing.T) {
	openModal := func(t *testing.T) (*defRig, port.Point) {
		t.Helper()
		r := newDefRig(t)
		r.openTab("b.go")
		r.typeText("x")
		r.frame()
		r.key("cmd-W")
		r.frame()
		if r.w.modal == nil {
			t.Fatalf("premise: close modal not open (%q)", r.w.ModalText())
		}
		cancelPt, ok := r.w.ModalButton(2)
		if !ok {
			t.Fatal("premise: Cancel button missing")
		}
		return r, cancelPt
	}

	t.Run("LostSecondaryRelease", func(t *testing.T) {
		r, cancelPt := openModal(t)
		// Secondary press whose release never arrives (e.g. pointer left window
		// or OS took it).
		r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 10, Y: 10}, Clicks: 1, Button: port.ButtonSecondary})
		if !r.w.menuPressHeld {
			t.Fatal("premise: menuPressHeld not set")
		}
		// Primary click on Cancel must dismiss the modal and leave no button armed.
		r.surface.click(cancelPt, 1)
		r.frame()
		if r.w.modal != nil {
			t.Fatalf("close modal stayed open after primary click on Cancel (m.down=%d, menuPressHeld=%v)", r.w.modal.down, r.w.menuPressHeld)
		}
	})
}

// P5: A secondary PRESS on code during an active primary list selection drag
// or split drag is ignored whole: no menu, drag/selection untouched, and the
// primary drag continues and finishes cleanly. (Round 3 withdrew the mid-drag
// secondary release and deleted CtrlClickReleaseDuringPrimaryDrag and
// SecondaryReleaseDisarmsMenuRow, which depended on two-button release order.)
func TestZZRev2MenuEverywhereSecondaryOnCodeDuringPrimaryDrag(t *testing.T) {
	t.Run("ListSelectionDrag", func(t *testing.T) {
		s, l, body, _ := meMenuReview(t)
		w := s.w
		pZero, _, edZero, _ := meCodeAt(t, s, l, body, "Zero()")
		pOther, _, _, _ := meCodeAt(t, s, l, body, "Edited")
		// Start primary selection drag across "Zero".
		midPt := port.Point{X: pZero.X + 20, Y: pZero.Y}
		endPt := port.Point{X: pZero.X + 44, Y: pZero.Y}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: pZero, Clicks: 1, Button: port.ButtonPrimary})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: midPt, Button: port.ButtonPrimary})
		if _, drag := l.Dragging(); !drag {
			t.Fatal("premise: list selection drag not active")
		}
		dragSel := edZero.Selections().Main()
		if dragSel.Empty() {
			t.Fatal("premise: drag made no selection")
		}
		// Secondary press on code in another excerpt during the drag (P5: ignored whole).
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: pOther, Clicks: 1, Button: port.ButtonSecondary})
		if meMenuOf(w) != nil || w.menuPressHeld || edZero.Selections().Main() != dragSel {
			t.Fatalf("secondary press on code affected active drag: menu=%q held=%v sel=%v/%v", meMenuOf(w), w.menuPressHeld, edZero.Selections().Main(), dragSel)
		}
		// Continue and finish the primary drag.
		w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: endPt, Button: port.ButtonPrimary})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: endPt, Button: port.ButtonPrimary})
		s.frame()
		if _, drag := l.Dragging(); drag {
			t.Fatalf("list left in stuck Dragging() state after secondary press on code during primary drag (menu=%q, capture=%v)", meMenuOf(w), w.capture)
		}
		if got := edZero.Selections().Main(); got.To() <= dragSel.To() {
			t.Fatalf("primary drag did not continue after ignored secondary press: got %v, mid was %v", got, dragSel)
		}
	})

	t.Run("SplitDrag", func(t *testing.T) {
		s, l, body, _ := meMenuReview(t)
		w := s.w
		pZero, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
		div := w.lay.divider
		if div.Dy() <= 0 {
			t.Fatal("premise: no vertical divider")
		}
		start := port.Point{X: (div.Min.X + div.Max.X) / 2, Y: div.Min.Y + div.Dy()/2}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: start, Clicks: 1, Button: port.ButtonPrimary})
		if !w.dragSplit {
			t.Fatal("premise: split drag did not start")
		}
		splitBefore := w.split
		// Secondary press on code during active split drag (P5: ignored whole).
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: pZero, Clicks: 1, Button: port.ButtonSecondary})
		if !w.dragSplit || w.menuPressHeld || meMenuOf(w) != nil || w.split != splitBefore {
			t.Fatalf("secondary press on code affected active split drag: dragSplit=%v held=%v menu=%q split=%v/%v", w.dragSplit, w.menuPressHeld, meMenuOf(w), w.split, splitBefore)
		}
		// Continue and release the split drag.
		w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: start.X + 120, Y: start.Y}, Button: port.ButtonPrimary})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: start.X + 120, Y: start.Y}, Button: port.ButtonPrimary})
		s.frame()
		if w.dragSplit {
			t.Fatalf("split drag left stuck (dragSplit=true) after secondary press on code (menu=%q)", meMenuOf(w))
		}
		if w.split == splitBefore {
			t.Fatalf("secondary press on code killed active split drag (split stayed %v)", w.split)
		}
	})
}
