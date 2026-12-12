package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG (P4 / R84 regression from editor, added by fix 874f6a62c): moving
// secondary() to the top of Event bypasses frame.go:787's guard for a just-
// closed dropdown (!d.open() && in(w.lay.dropR, e.Pos)). Before the next frame
// paints, a secondary press inside the still-painted dropdown rect opens the
// menu on unseen code underneath instead of doing nothing as on editor.
func TestZZRev2MenuEverywhereSecondaryThroughClosedDropdown(t *testing.T) {
	r := newDefRig(t)
	// Open the crumbs dropdown so lay.dropR covers the upper part of the file.
	r.w.openDrop(r.h, r.w.cfg.Root)
	r.settle()
	if !r.w.dropdown.open() || r.w.lay.dropR.Dy() <= 0 {
		t.Fatalf("premise: crumbs dropdown not open/painted (open=%v, dropR=%v)", r.w.dropdown.open(), r.w.lay.dropR)
	}
	// Find a code point covered by lay.dropR.
	covered := r.point("package")
	if !in(r.w.lay.dropR, covered) {
		// Fall back to a point inside the intersection of dropR and file body.
		fr := r.w.fileRect()
		covered = port.Point{X: max(r.w.lay.dropR.Min.X, fr.Min.X+80), Y: max(r.w.lay.dropR.Min.Y, fr.Min.Y+8)}
		if !in(r.w.lay.dropR, covered) || !in(fr, covered) {
			t.Fatalf("premise: dropR %v does not overlap file body %v", r.w.lay.dropR, fr)
		}
	}
	// Close the dropdown WITHOUT painting a new frame: the screen still shows
	// the dropdown covering the code under lay.dropR.
	r.w.Event(r.h, port.KeyEvent{Key: port.KeyEscape})
	if r.w.dropdown.open() || !in(r.w.lay.dropR, covered) {
		t.Fatalf("premise: open=%v in(dropR)=%v", r.w.dropdown.open(), in(r.w.lay.dropR, covered))
	}
	caretBefore := r.caretAt()
	r.rpress(covered)
	r.frame()
	if r.menu() != nil || r.caretAt() != caretBefore {
		t.Fatalf("secondary press through just-closed dropdown opened menu %q / moved caret %d->%d on unseen code", r.menu(), caretBefore, r.caretAt())
	}
}

// BIG (P2, already so at 542f0471d): "Comment on selection" must appear only
// where the comment key can make a comment there. On a list excerpt, menuRows
// only checks ed.Doc.ReadOnlyReason() == "", so it offers "Comment on selection"
// even when CmdComment refuses for multiple selections or an off-screen
// selection.
func TestZZRev2MenuEverywhereCommentRowRefusedByKey(t *testing.T) {
	t.Run("MultipleSelections", func(t *testing.T) {
		r := newDefRigOf(t, map[string]string{
			"a.go": "package p\nfunc F() { Helper(); Helper() }\n",
			"b.go": "package p\nfunc Helper() {}\n",
		})
		r.openMb("a.go:1-2")
		w := r.w
		l := w.MultibufferList()
		body := w.reviewRect()
		p, _, ed, off := meCodeAt(t, r.surface, l, body, "Helper()")
		// Select the first "Helper" and add the second occurrence with cmd-D
		// (real user multi-selection gesture).
		ed.SelectRange(r.h, off-1, off+5)
		r.frame()
		r.key("cmd-D")
		r.frame()
		if len(ed.Selections().Ranges()) != 2 {
			t.Fatalf("premise: expected 2 selections after cmd-D, got %v", ed.Selections().Ranges())
		}

		// Confirm premise: CmdComment refuses on multiple selections.
		w.Run(r.h, CmdComment)
		r.frame()
		if w.comp != nil {
			t.Fatal("premise: CmdComment opened composer on multiple selections")
		}

		// Right-click inside the first selection.
		meRclick(r.surface, p, 0)
		got := meMenuOf(w)
		if got == nil {
			t.Fatal("premise: no menu on selection")
		}
		commentRow := meRowOf(w, "Comment on selection", CmdComment)
		if slices.Contains(got, commentRow) {
			t.Fatalf("menu offered %q with multiple selections even though CmdComment refuses (%q); rows=%q", commentRow, w.Message(), got)
		}
	})

	t.Run("SelectionOffScreen", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString("package p\n")
		for i := range 120 {
			sb.WriteString("func F() { Helper() }\n")
			_ = i
		}
		r := newDefRigOf(t, map[string]string{"a.go": sb.String(), "b.go": "package p\nfunc Helper() {}\n"})
		r.openMb("a.go:1-120")
		w := r.w
		l := w.MultibufferList()
		r.size = port.Point{X: 1100, Y: 400}
		r.frame()
		body := w.reviewRect()
		p, _, ed, off := meCodeAt(t, r.surface, l, body, "Helper()")
		// Select from line 2 down to near the end of the 120-line excerpt so
		// the selection extends off screen (R93).
		txtLen := ed.TextView().Text.Len()
		ed.SelectRange(r.h, off-1, txtLen-2)
		r.frame()

		// Confirm premise: CmdComment refuses when part of selection is off screen.
		w.Run(r.h, CmdComment)
		r.frame()
		if w.comp != nil {
			t.Fatal("premise: CmdComment opened composer on partially off-screen selection")
		}

		// Re-select and right-click on the visible part of the selection.
		ed.SelectRange(r.h, off-1, txtLen-2)
		r.frame()
		meRclick(r.surface, p, 0)
		got := meMenuOf(w)
		if got == nil {
			t.Fatal("premise: no menu on visible part of selection")
		}
		commentRow := meRowOf(w, "Comment on selection", CmdComment)
		if slices.Contains(got, commentRow) {
			t.Fatalf("menu offered %q on partially off-screen selection even though CmdComment refuses (%q); rows=%q", commentRow, w.Message(), got)
		}
	})
}

// SMALL (P3, added by fix 874f6a62c): when a list menu's excerpt loses focus
// before the next frame paints, clicking a row in the menu refuses to run the
// row (menuRelease checks !w.menuLost(d)), but menuRelease never calls
// w.closeDrop(h) or h.Invalidate(), leaving the lost menu open instead of
// closing it.
func TestZZRev2MenuEverywhereLostMenuRowClickStaysOpen(t *testing.T) {
	s, l, body, asked := meMenuReview(t)
	w := s.w
	pZero, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
	_, otherID, _, _ := meCodeAt(t, s, l, body, "Edited")
	meRclick(s, pZero, 0)
	if meMenuOf(w) == nil {
		t.Fatal("premise: no menu on review code")
	}
	// Move focus to another excerpt WITHOUT painting a frame yet.
	l.FocusItem(s.h, otherID)
	if !w.menuLost(w.dropdown) {
		t.Fatal("premise: menu not lost")
	}
	// Click "Go to definition" on the lost menu without an intervening frame.
	rr := w.lay.dropRows
	rowPt := port.Point{X: rr.Min.X + 4, Y: rr.Min.Y + 0.5*w.th.Space.NoticeRow}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: rowPt, Clicks: 1, Button: port.ButtonPrimary})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: rowPt, Button: port.ButtonPrimary})
	select {
	case q := <-asked:
		t.Fatalf("lost menu ran row on another excerpt: %+v", q)
	default:
	}
	if w.dropdown.isMenu() {
		t.Fatalf("clicking a row of a lost list menu left the menu open (rows=%q)", meMenuOf(w))
	}
}
