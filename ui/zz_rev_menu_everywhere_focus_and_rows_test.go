package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG (P2, P3): A menu opened on a list (review pane / results) stays open when
// the OTHER side takes focus, because listMenu only checks w.viewOf(d.side) and
// l.Focused() == d.ed without checking w.kside == d.side. Clicking a menu row
// then runs the command on the other side's file tab instead of the pressed
// excerpt!
func TestZZRevMenuEverywhereOtherSideFocusRunsOnWrongSide(t *testing.T) {
	s, l, body, asked := meMenuReview(t)
	w := s.w

	// Put the file tab's caret on a distinct identifier ("Point") so we can
	// tell whether Go to definition ran on the file tab instead of "Zero".
	fs := w.fileSide()
	fileEd := w.sides[fs].cur.ed
	fileText := fileEd.TextView().Text.String()
	ptIdx := strings.Index(fileText, "Point")
	if ptIdx < 0 {
		t.Fatal("premise: Point not in file tab")
	}
	fileEd.SelectRange(s.h, ptIdx+1, ptIdx+1)
	s.frame()

	// Open the menu on "Zero()" in the review pane (paneRight).
	p, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
	meRclick(s, p, 0)
	if meMenuOf(w) == nil {
		t.Fatal("premise: no menu on review code")
	}

	// Before a row is chosen, the other side (the file tab) takes focus.
	w.focusSide(s.h, fs)
	s.frame()

	if meMenuOf(w) != nil {
		// If the stale menu is still open, clicking "Go to definition" must
		// NOT run on the file tab's caret ("Point").
		mePressRow(t, s, "Go to definition")
		select {
		case q := <-asked:
			t.Fatalf("menu opened on review excerpt 'Zero' ran Go to definition on the other side's file tab (%+v)", q)
		default:
		}
		t.Fatalf("menu opened on review pane stayed open after the other side took focus")
	}
}

// BIG (P1, P2): On a read-only excerpt in a results tab (paste == false), a
// secondary press where no lookup name and no selection apply (e.g. past the
// end of a line) produces zero rows, yet menuPress still opens an empty 0-row
// menu (and moves focus/caret) instead of doing nothing.
func TestZZRevMenuEverywhereReadOnlyZeroRowMenu(t *testing.T) {
	r := newDefRigOf(t, landFiles())
	r.openMb("x.go:1-8", "a.go:1-6")
	w := r.w
	l := w.MultibufferList()
	body := w.reviewRect()

	// Make x.go read-only so Paste does not apply in its excerpt.
	xTab := w.tabs["x.go"]
	if xTab == nil {
		t.Fatal("premise: x.go tab missing")
	}
	xTab.doc.SetFixed("read-only")
	r.frame()

	p, _, _, _ := meCodeAt(t, r.surface, l, body, "Helper()")
	// Focus the other excerpt first so we also see if focus/caret moves.
	meCodeAt(t, r.surface, l, body, "Y()")
	r.frame()

	// Right-click past the end of the line in read-only x.go (no name, no
	// selection, no Paste -> 0 rows).
	pastPt := port.Point{X: body.Max.X - body.Dx()/4, Y: p.Y}
	before := mePressState(r.surface, l)
	meRclick(r.surface, pastPt, 0)

	if w.dropdown.isMenu() {
		t.Fatalf("read-only excerpt with 0 applicable rows opened an empty menu (rows=%v, dropR=%v)", w.dropdown.rows, w.lay.dropR)
	}
	if after := mePressState(r.surface, l); after != before {
		t.Fatalf("read-only excerpt with 0 applicable rows changed state:\n%s\nto\n%s", before, after)
	}
}

// BIG (P2): "Comment on selection" must appear only where the comment key can
// make a comment there. On a read-only file excerpt in a results tab, the
// comment key refuses ("Comment: file is read-only"), yet menuRows still offers
// "Comment on selection".
func TestZZRevMenuEverywhereCommentOnSelectionReadOnly(t *testing.T) {
	r := newDefRigOf(t, landFiles())
	r.openMb("x.go:1-8", "a.go:1-6")
	w := r.w
	l := w.MultibufferList()
	body := w.reviewRect()

	xTab := w.tabs["x.go"]
	if xTab == nil {
		t.Fatal("premise: x.go tab missing")
	}
	xTab.doc.SetFixed("read-only")
	r.frame()

	p, _, ed, off := meCodeAt(t, r.surface, l, body, "Helper()")
	ed.SelectRange(r.h, off-1, off+5) // select "Helper"
	r.frame()

	// Confirm premise: the comment key itself refuses on this read-only file.
	w.Run(r.h, CmdComment)
	r.frame()
	if w.comp != nil {
		t.Fatal("premise: comment key opened composer on read-only file")
	}

	// Re-select and open the right-click menu on the selection.
	ed.SelectRange(r.h, off-1, off+5)
	r.frame()
	meRclick(r.surface, p, 0)
	got := meMenuOf(w)
	if got == nil {
		t.Fatal("premise: no menu on read-only selection")
	}
	commentRow := meRowOf(w, "Comment on selection", CmdComment)
	if slices.Contains(got, commentRow) {
		t.Fatalf("menu on read-only excerpt offered %q even though CmdComment refuses (%q); rows=%q", commentRow, w.Message(), got)
	}
}

// SMALL: Menu opened on excerpt A of the review pane; before a row is chosen,
// focus moves away to excerpt B (as after a reload removing/folding excerpt A)
// and a frame paints. The menu must not remain painted open over a view/excerpt
// it no longer belongs to.
func TestZZRevMenuEverywhereStaleMenuStaysOpenAfterItemGone(t *testing.T) {
	s, l, body, _ := meMenuReview(t)
	w := s.w

	p, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
	meRclick(s, p, 0)
	if meMenuOf(w) == nil {
		t.Fatal("premise: no menu on review code")
	}

	// Focus moves to another excerpt and a frame paints.
	_, other, _, _ := meCodeAt(t, s, l, body, "Edited")
	if id, _ := l.Focused(); id != other {
		t.Fatal("premise: focus did not move")
	}
	s.frame()

	if meMenuOf(w) != nil {
		t.Fatalf("stale menu stayed open after its excerpt lost focus and a frame painted: %q", meMenuOf(w))
	}
}
