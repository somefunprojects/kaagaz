package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// SMALL (regression from editor): When a primary click outside an open menu
// dismisses it, the press runs notePointer (setting w.ptr.down = true) and
// menuPress sets w.menuPressHeld = true; secondary() then swallows the primary
// release before notePointer sees it, leaving w.ptr.down stuck true until the
// next PointerMove. Holding Cmd without moving the mouse then shows no
// cmd-hover underline or pointing-hand cursor (both worked on editor).
func TestZZRev3MenuEverywhereDismissMenuLeavesPtrDownStuck(t *testing.T) {
	r := newDefRig(t)
	w := r.w
	pOther := r.point("Other")
	pHelper := r.point("Helper")
	// Open the menu on "Other" (one button at a time).
	meRclick(r.surface, pOther, 0)
	if r.menu() == nil {
		t.Fatal("premise: menu did not open")
	}
	if in(w.lay.dropR, pHelper) {
		t.Fatalf("premise: target %v inside dropR %v", pHelper, w.lay.dropR)
	}
	// Move pointer to "Helper" and primary-click to dismiss the menu.
	w.Event(r.h, port.PointerEvent{Kind: port.PointerMove, Pos: pHelper})
	w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: pHelper, Clicks: 1, Button: port.ButtonPrimary})
	w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: pHelper, Button: port.ButtonPrimary})
	r.frame()
	if r.menu() != nil || w.menuPressHeld {
		t.Fatalf("premise: menu=%v held=%v", r.menu(), w.menuPressHeld)
	}
	// Hold Cmd without moving the mouse: cmd-hover must underline "Helper" and
	// show the pointing-hand cursor, as on editor.
	w.Event(r.h, port.Stroke{Key: port.KeyNone, Mods: port.ModCmd})
	r.frame()
	if w.ptr.down || w.defHover.ed == nil || r.h.cursor != port.CursorPointer {
		t.Fatalf("after primary click dismissed menu, ptr.down=%v defHover=%v cursor=%v (want down=false, hover active, CursorPointer)", w.ptr.down, w.defHover.ed != nil, r.h.cursor)
	}
}

// SMALL: Because secondary() returns at the top of Event before notePointer,
// updateDefHover, and setShape, a drag-less right-click jump to blank space
// leaves the old cmd-hover underline and pointing-hand cursor showing even
// after a frame paints. A following cmd-click at blank space does NOT act on
// the old place (confirming SMALL, not BIG).
func TestZZRev3MenuEverywhereDraglessRightClickLeavesStaleHoverAndCursor(t *testing.T) {
	s, l, body, asked := meMenuReview(t)
	w := s.w
	pZero, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
	w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: pZero, Mods: port.ModCmd})
	s.frame()
	if w.defHover.ed == nil || s.h.cursor != port.CursorPointer {
		t.Fatalf("premise: cmd-hover not active at %v (defHover=%v, cursor=%v)", pZero, w.defHover.ed != nil, s.h.cursor)
	}

	// Drag-less jump: right-click on blank space below review rows with Mods=0
	// and no preceding PointerMove.
	blank := port.Point{X: body.Min.X + body.Dx()/2, Y: body.Max.Y - 3}
	meRclick(s, blank, 0)
	if meMenuOf(w) != nil {
		t.Fatalf("premise: unexpected menu on blank space: %q", meMenuOf(w))
	}
	// Confirm a following cmd-press at blank space does NOT act on the old place.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: blank, Mods: port.ModCmd, Clicks: 1, Button: port.ButtonPrimary})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: blank, Mods: port.ModCmd, Button: port.ButtonPrimary})
	select {
	case q := <-asked:
		t.Fatalf("BIG: cmd-press on blank space acted on old place: %+v", q)
	default:
	}

	// Repeat the drag-less right-click jump and check what the person sees.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: pZero, Mods: port.ModCmd})
	s.frame()
	meRclick(s, blank, 0)
	if w.defHover.ed != nil || s.h.cursor != port.CursorDefault {
		t.Fatalf("drag-less right-click on blank space left stale hover=%v cursor=%v (want no hover, CursorDefault)", w.defHover.ed != nil, s.h.cursor)
	}
}

// SMALL: secondary() returns before w.changed() at the end of Event, so a menu
// press that moves focus and the caret does not fire OnChange at the end of
// Event (unlike a primary press and unlike editor, contrary to SetOnChange's
// contract in ui/hooks.go:131).
func TestZZRev3MenuEverywhereMenuPressSkipsOnChange(t *testing.T) {
	s, l, body, _ := meMenuReview(t)
	w := s.w
	fs := w.fileSide()
	pZero, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
	w.focusSide(s.h, fs)
	s.frame()

	calls := 0
	w.SetOnChange(func() { calls++ })
	s.frame() // settle lastSeen
	calls = 0

	// Control: primary press on review code moves focus and fires OnChange in Event.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: pZero, Clicks: 1, Button: port.ButtonPrimary})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: pZero, Button: port.ButtonPrimary})
	if calls == 0 {
		t.Fatal("premise: primary press moving focus did not fire OnChange during Event")
	}

	// Reset focus back to file side and settle.
	w.focusSide(s.h, fs)
	s.frame()
	calls = 0

	// Secondary press on review code opens menu and moves focus/caret.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: pZero, Clicks: 1, Button: port.ButtonSecondary})
	if meMenuOf(w) == nil || w.kside == fs {
		t.Fatalf("premise: menu=%q kside=%v (fileSide=%v)", meMenuOf(w), w.kside, fs)
	}
	if calls == 0 {
		t.Fatalf("secondary press that opened menu and moved focus/caret skipped OnChange during Event")
	}
}
