package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A dropdown's closing click must do nothing else: a secondary click
// (right-click) on the file text outside an open crumbs or outline dropdown
// must close the dropdown without also moving the caret or opening the
// right-click context menu.
func TestZZNeonRightClickOutsideDropClosesOnly(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(5) // inside func Width
	beforeSel := w.FileEditor().Selections().Main()

	// Open the outline dropdown.
	s.pressDecl()
	if !w.dropdown.open() || w.dropdown.isMenu() {
		t.Fatalf("expected outline dropdown open, got %+v", w.dropdown)
	}

	// Pick a point on the file text outside dropR, on a different line (line 13).
	pt := port.Point{
		X: w.lay.dropR.Max.X + 40,
		Y: w.fileRect().Min.Y + 13*w.th.RowHeight(w.th.Code) + 2,
	}
	if !in(w.fileRect(), pt) || in(w.lay.dropR, pt) {
		t.Fatalf("bad test point %v (file=%v dropR=%v)", pt, w.fileRect(), w.lay.dropR)
	}

	// Right-click outside the dropdown.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonSecondary, Pos: pt, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonSecondary, Pos: pt})
	s.frame()

	if w.dropdown.open() {
		t.Fatalf("right-click outside outline dropdown opened another dropdown/menu (menu=%v, rows=%d)",
			w.dropdown.menu, len(w.dropdown.rows))
	}
	if got := w.FileEditor().Selections().Main(); got != beforeSel {
		t.Fatalf("right-click outside outline dropdown moved caret from %+v to %+v", beforeSel, got)
	}
}

// Opening Find (or Go to line) while a crumbs/outline dropdown is open leaves
// both open; a primary click outside the dropdown then closes BOTH the
// dropdown and the Find bar instead of only closing the dropdown.
func TestZZNeonDropClosingClickDoesNotAlsoCloseFind(t *testing.T) {
	w, _, s := newOutline(t, outlineGo)
	s.caretTo(5)

	// Open the outline dropdown, then open Find (Cmd+F).
	s.pressDecl()
	if !w.dropdown.open() {
		t.Fatal("outline dropdown did not open")
	}
	w.Run(s.h, CmdFind)
	s.frame()

	if w.inp == nil {
		t.Fatal("Find bar did not open")
	}
	// Either opening Find should have closed the dropdown, or if both are open,
	// clicking outside the dropdown must not also close the Find bar.
	if !w.dropdown.open() {
		return
	}
	pt := port.Point{
		X: w.lay.dropR.Max.X + 40,
		Y: w.fileRect().Min.Y + 120,
	}
	s.click(pt, 1)
	s.frame()

	if w.inp == nil {
		t.Fatal("the dropdown's closing click also closed the open Find bar")
	}
}
