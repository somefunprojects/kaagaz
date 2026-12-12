package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer's attacks on the pointer's shape (branch tf-pointer).

// With a selection, the comment button sits at the selection's line
// (btnWant), whatever line the pointer is over. The comment cell of
// another line is empty: no button is painted there, and a press there
// does not comment (btnPress: the caret goes to the line, as on the line
// numbers). A hand over that empty cell promises a button that is not
// there: it must be the arrow the line numbers beside it give.
func TestZZRevPtrCommentCellOffTheSelectionLine(t *testing.T) {
	w, s := shapeWorkspace(t, map[string]string{"a.go": lines(40, "line %d with words\n")}, "a.go")
	ed := w.cur.ed
	txt := ed.Text()
	a := len(lines(2, "line %d with words\n")) // the start of line 3
	ed.SelectRange(paneHost{s.h}, a, a+4)
	s.settle()
	if sa, sb := ed.Selection(); sa == sb {
		t.Fatalf("premise: no selection (%d %d) in %d bytes", sa, sb, len(txt))
	}
	r := w.fileRect()
	cell := port.Point{X: r.Min.X + w.th.RowHeight(w.th.Code)/2, Y: s.rowY(10)}
	s.hover(cell)
	s.frame()
	line, at, sel, ok := w.CommentButton()
	if !ok || !sel || line != 3 {
		t.Fatalf("premise: the button is not the selection's on line 3: line %d sel %v ok %v", line, sel, ok)
	}
	if at.Y >= cell.Y-1 && at.Y <= cell.Y+1 {
		t.Fatal("premise: the button is painted under the pointer")
	}
	s.wantShape("over the empty comment cell of line 11 (the button is at the selection, line 3)", arrow)
	// and the press there indeed does not comment: the caret goes to the line
	s.click(cell, 1)
	s.settle()
	if w.comp != nil {
		t.Fatal("premise broken the other way: the press opened a comment box")
	}
}

// A selection drag that passes over the tab strip: the button is held from
// the text, and its release there goes to the text (capture), never to a
// tab. A hand over a tab the release will not touch is a false hand.
func TestZZRevPtrSelectionDragOverTabs(t *testing.T) {
	w, s := newTabs(t, "dir/a.go", "dir/b.go")
	b := s.open("dir/b.go")
	b.ed.ReplaceText(0, len(b.ed.Text()), lines(40, "line %d with words\n"))
	s.settle()
	if len(w.lay.strips[0].tabStrip.Tabs) < 2 {
		t.Fatal("premise: no tab strip")
	}
	start := port.Point{X: s.textX(), Y: s.rowY(3)}
	s.hover(start)
	s.wantShape("over text", beam)
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: start, Clicks: 1})
	tr := w.lay.strips[0].tabs
	tb := w.lay.strips[0].tabStrip.Tabs[0].Box
	over := port.Point{X: tr.Min.X + tb.X + tb.W/2, Y: tr.Min.Y + tr.Dy()/2}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: over})
	s.frame()
	if s.h.cursor == hand {
		t.Errorf("dragging a selection over a tab: a hand, but the release there goes to the text")
	}
	cur := w.cur
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: over})
	s.settle()
	if w.cur != cur {
		t.Fatal("premise: the release over the tab switched tabs")
	}
}

// The crumb whose list is open: a press on it closes the list (pressDrop),
// as a press on it opened it. It is a hand before the press; with its list
// open under the still pointer it turns to an arrow, though a click there
// still acts on it (a toggle). Other crumbs stay hands.
func TestZZRevPtrOpenCrumbStaysAHand(t *testing.T) {
	w, s := newTabs(t, "dir/sub/a.go", "dir/sub/b.go")
	var c *struct{ x, y float32 }
	fr := w.fileTitleRect()
	for _, cr := range w.lay.fileHead.Crumbs {
		if cr.Text == "sub" {
			c = &struct{ x, y float32 }{fr.Min.X + cr.X + cr.W/2, fr.Min.Y + fr.Dy()/2}
		}
	}
	if c == nil {
		t.Fatalf("premise: no crumb sub: %+v", w.lay.fileHead.Crumbs)
	}
	p := port.Point{X: c.x, Y: c.y}
	s.hover(p)
	s.wantShape("over crumb sub", hand)
	s.click(p, 1)
	s.settle()
	if !w.dropdown.open() {
		t.Fatal("premise: the press opened no list")
	}
	if in(w.lay.dropR, p) {
		t.Fatal("premise: the list covers its crumb")
	}
	s.wantShape("over crumb sub with its list open (a press closes it)", hand)
	s.click(p, 1)
	s.settle()
	if w.dropdown.open() {
		t.Fatal("premise: the press on the open crumb did not close its list")
	}
}
