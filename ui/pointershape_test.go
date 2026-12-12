package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// The pointer's shape (pointershape.go): an arrow by default, an I-beam
// only over text a press selects or edits, a hand over what a press acts
// on; the shape of what the frame painted under a still pointer, in that
// frame.

const (
	arrow = port.CursorDefault
	beam  = port.CursorText
	hand  = port.CursorPointer
)

func shapeName(c port.Cursor) string {
	return map[port.Cursor]string{arrow: "arrow", beam: "I-beam", hand: "hand"}[c]
}

// hover moves the pointer to p with no button held.
func (s *surface) hover(p port.Point) {
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerMove, Pos: p})
}

// wantShape fails unless the host was last given shape c.
func (s *surface) wantShape(what string, c port.Cursor) {
	s.t.Helper()
	if got := s.h.cursor; got != c {
		s.t.Fatalf("%s: the pointer is %s, want %s", what, shapeName(got), shapeName(c))
	}
}

// rowY is the middle of the file pane's row n (from 0, the pane's top).
func (s *surface) rowY(n int) float32 {
	r := s.w.fileRect()
	h := s.w.th.RowHeight(s.w.th.Code)
	return r.Min.Y + (float32(n)+0.5)*h
}

// textX is a point well inside the text column of the file pane.
func (s *surface) textX() float32 { return s.w.fileRect().Min.X + s.w.fileRect().Dx()/2 }

func lines(n int, f string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, f, i+1)
	}
	return b.String()
}

func shapeWorkspace(t *testing.T, files map[string]string, open string) (*Workspace, *surface) {
	t.Helper()
	w, _, s := newMemWorkspace(t, files, open, nil)
	s.settle()
	return w, s
}

// paintedText reports whether the file pane's last frame painted a row
// of text at window y (its painted-rows record, R84).
func (s *surface) paintedText(y float32) bool {
	_, painted := s.w.cur.ed.PaintedRows()
	ly, h := y-s.w.fileRect().Min.Y, s.w.th.RowHeight(s.w.th.Code)
	for _, l := range painted {
		if ly >= l.Y && ly < l.Y+float32(l.Rows)*h {
			return true
		}
	}
	return false
}

// Over text: an I-beam. The text shrinks under a still pointer: the frame
// that paints the blank row gives an arrow, and the frame that paints text
// there again an I-beam, with no move between.
func TestShapeFollowsTextUnderAStillPointer(t *testing.T) {
	w, s := shapeWorkspace(t, map[string]string{"a.go": lines(10, "line %d\n")}, "a.go")
	p := port.Point{X: s.textX(), Y: s.rowY(5)}
	s.hover(p)
	s.wantShape("over line 6", beam)
	ed := w.cur.ed
	ed.ReplaceText(0, len(ed.Text()), "one\ntwo\n") // the rows under the pointer go
	s.frame()
	if s.paintedText(p.Y) {
		t.Fatal("premise: text is still painted under the pointer")
	}
	s.wantShape("below the end, after the text shrank", arrow)
	ed.SelectRange(paneHost{s.h}, 0, 0)
	ed.ReplaceText(0, 0, lines(20, "again %d\n"))
	ed.SelectRange(paneHost{s.h}, 0, 0)
	s.frame()
	s.frame()
	if !s.paintedText(p.Y) {
		t.Fatal("premise: no text painted under the pointer")
	}
	s.wantShape("over text again, the pointer still", beam)
}

// A wheel scroll that brings the blank below the end under the pointer:
// an arrow in the frame that paints it; scrolled back, an I-beam.
func TestShapeAfterAWheelScroll(t *testing.T) {
	w, s := shapeWorkspace(t, map[string]string{"a.go": lines(400, "line %d\n")}, "a.go")
	rows := int(w.fileRect().Dy()/w.th.RowHeight(w.th.Code)) - 2
	p := port.Point{X: s.textX(), Y: s.rowY(rows)}
	s.hover(p)
	s.wantShape("over a row near the bottom", beam)
	for range 200 { // to the end, and as far past it as the view goes
		s.w.Event(s.h, port.ScrollEvent{Delta: port.Point{Y: 400}, Pos: p})
		s.frame()
	}
	if s.paintedText(p.Y) { // the view scrolls till the last row is at its top
		t.Fatal("premise: scrolled to the end, text is still under the pointer")
	}
	s.wantShape("below the end after a wheel scroll", arrow)
	for range 200 {
		s.w.Event(s.h, port.ScrollEvent{Delta: port.Point{Y: -400}, Pos: p})
		s.frame()
	}
	s.wantShape("scrolled back to the top", beam)
}

// The gutter (the comment column, the numbers, the marker column) and the
// scrollbar lane are arrows, but for the comment button.
func TestShapeGutterAndLane(t *testing.T) {
	w, s := shapeWorkspace(t, map[string]string{"a.go": lines(400, "line %d with some words\n")}, "a.go")
	r := w.fileRect()
	cw := w.th.RowHeight(w.th.Code) // the comment column is a row high wide
	s.hover(port.Point{X: r.Min.X + cw + 2, Y: s.rowY(3)})
	s.wantShape("over a line number", arrow)
	s.hover(port.Point{X: r.Max.X - 2, Y: s.rowY(3)})
	s.wantShape("over the scrollbar lane", arrow)
	s.hover(port.Point{X: r.Min.X + cw/2, Y: s.rowY(3)})
	s.frame()
	if _, at, _, ok := w.CommentButton(); ok {
		s.hover(at)
		s.wantShape("over the comment button", hand)
	} else {
		t.Fatal("premise: no comment button shows on the hovered line")
	}
	s.hover(port.Point{X: r.Min.X + cw + 2, Y: s.rowY(3)})
	s.wantShape("back over a line number", arrow)
}

// Off the panes: the tab strip's gap and the file header's plain parts
// are arrows; a tab, its close slot and a crumb are hands.
func TestShapeTabsAndCrumbs(t *testing.T) {
	w, s := newTabs(t, "dir/a.go", "dir/b.go")
	s.open("dir/b.go")
	s.frame()
	if len(w.lay.strips[0].tabStrip.Tabs) < 2 {
		t.Fatalf("premise: no strip of two tabs: %+v", w.lay.strips[0].tabStrip)
	}
	tr := w.lay.strips[0].tabs
	mid := tr.Min.Y + tr.Dy()/2
	for _, tb := range w.lay.strips[0].tabStrip.Tabs {
		s.hover(port.Point{X: tr.Min.X + tb.Box.X + tb.Box.W/2, Y: mid})
		s.wantShape("over a tab", hand)
		s.hover(port.Point{X: tr.Min.X + tb.Close.X + tb.Close.W/2, Y: mid})
		s.wantShape("over a tab's close", hand)
	}
	last := w.lay.strips[0].tabStrip.Tabs[len(w.lay.strips[0].tabStrip.Tabs)-1].Box
	s.hover(port.Point{X: tr.Min.X + last.X + last.W + 20, Y: mid})
	s.wantShape("over the strip's empty end", arrow)

	fr := w.fileTitleRect()
	var crumb bool
	for _, c := range w.lay.fileHead.Crumbs {
		s.hover(port.Point{X: fr.Min.X + c.X + c.W/2, Y: fr.Min.Y + fr.Dy()/2})
		s.wantShape("over crumb "+c.Text, hand)
		crumb = true
	}
	if !crumb {
		t.Fatal("premise: no crumb painted")
	}
	s.hover(port.Point{X: fr.Max.X - 2, Y: fr.Min.Y + fr.Dy()/2})
	s.wantShape("over the header's right end", arrow)
}

// A box (cmd-F) that opens and closes under a still pointer: the frame
// that paints it gives the shape of its text; the one that paints it gone
// gives the file's.
func TestShapeBoxOpensUnderAStillPointer(t *testing.T) {
	w, s := shapeWorkspace(t, map[string]string{"a.go": lines(60, "line %d\n")}, "a.go")
	s.key("cmd-F")
	s.frame()
	r := w.lay.inputText
	if r.Dy() <= 0 {
		t.Fatal("premise: cmd-F painted no slot")
	}
	p := port.Point{X: r.Min.X + r.Dx()/2, Y: r.Min.Y + r.Dy()/2}
	s.key("esc")
	s.frame()
	s.hover(p)
	under := w.shapeAt(p) // what the file under the slot gives
	if under == beam && in(w.lay.inputBox, p) {
		t.Fatal("premise: the slot is still there")
	}
	s.key("cmd-F")
	s.frame()
	s.wantShape("the find slot opened under the pointer", beam)
	s.key("esc")
	s.frame()
	s.wantShape("the find slot closed under the pointer", under)

	s.key("cmd-P")
	s.frame()
	if w.inp == nil || w.inp.open == nil {
		t.Fatal("premise: cmd-P opened no quick open")
	}
	s.typeText("a")
	s.settle()
	if w.lay.quickRows == 0 {
		t.Fatal("premise: quick open painted no row")
	}
	q := w.lay.quick
	row := port.Point{X: q.Min.X + q.Dx()/2, Y: q.Min.Y + w.th.Space.NoticeRow/2}
	s.hover(row)
	s.wantShape("over a quick open row", hand)
	below := port.Point{X: row.X, Y: q.Min.Y + float32(w.lay.quickRows)*w.th.Space.NoticeRow + 1}
	if in(q, below) && w.shapeAt(below) == hand {
		t.Fatal("past the rows painted: a hand")
	}
}

// The pointer leaves the window: the frames after give an arrow, never a
// stale I-beam.
func TestShapeLeaveThenFrame(t *testing.T) {
	_, s := shapeWorkspace(t, map[string]string{"a.go": lines(10, "line %d\n")}, "a.go")
	s.hover(port.Point{X: s.textX(), Y: s.rowY(2)})
	s.wantShape("over text", beam)
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerLeave})
	s.wantShape("left", arrow)
	s.frame()
	s.wantShape("a frame after it left", arrow)
}

// Long wrapped lines, non-ASCII text, a narrow window: an I-beam on every
// row of a wrapped line, an arrow below its last.
func TestShapeWrappedNarrowNonASCII(t *testing.T) {
	long := strings.Repeat("héllo wörld 世界 ", 40) + "\n"
	w, s := shapeWorkspace(t, map[string]string{"a.md": long}, "a.md")
	s.size.X = 500
	s.frame()
	_, painted := w.cur.ed.PaintedRows()
	if len(painted) == 0 || painted[0].Rows < 3 {
		t.Fatalf("premise: the line did not wrap: %+v", painted)
	}
	n := painted[0].Rows
	for row := range n {
		s.hover(port.Point{X: s.textX(), Y: s.rowY(row)})
		s.wantShape(fmt.Sprintf("over wrapped row %d", row), beam)
	}
	s.hover(port.Point{X: s.textX(), Y: s.rowY(n + 2)})
	s.wantShape("below the wrapped line", arrow)
	s.hover(port.Point{X: s.textX(), Y: s.rowY(n - 1)})
	s.wantShape("over the last wrapped row", beam)
	s.size.X = 2000 // the window widens: the line takes fewer rows; the pointer stays
	s.frame()
	_, painted = w.cur.ed.PaintedRows()
	if painted[0].Rows >= n-1 {
		t.Fatalf("premise: the line kept %d of %d rows", painted[0].Rows, n)
	}
	s.wantShape("below the line once it reflowed wider, the pointer still", arrow)
}

// The review pane: a folded file's head is a hand (a press opens it), and
// once it opens under the still pointer an arrow (a press on an open head
// does nothing); a header's button is a hand; the code is an I-beam; a
// removed row is a hand (a press comments on it).
func TestShapeReviewPane(t *testing.T) {
	l, _, s := foldSurface(t, 0)
	w := l.W
	_, head, text := onlyItem(t, w)
	if p, ok := w.ReviewList().ActionPoint(head, reviewcomp.ActMark); ok {
		s.hover(reviewPoint(w, p))
		s.wantShape("over the head's mark button", hand)
	} else {
		t.Fatal("premise: no mark button painted")
	}
	hp := headPoint(t, w, head)
	s.hover(hp)
	s.wantShape("over an open head", arrow)
	w.codeAction(s.h, head, reviewcomp.ActMark)
	for range 3 {
		s.frame()
	}
	folded := func() bool { return w.rv.code.fold[w.ReviewComposite().Doc.Items[0].Content] }
	if !folded() { // R69a may have folded it on the mark
		w.setFocus(s.h, paneRight)
		w.Run(s.h, CmdFoldReviewed)
		for range 3 {
			s.frame()
		}
	}
	if !w.rv.code.fold[w.ReviewComposite().Doc.Items[0].Content] {
		t.Fatal("premise: not folded")
	}
	hp = headPoint(t, w, head)
	s.hover(hp)
	s.wantShape("over a folded head", hand)
	s.click(hp, 1)
	for range 3 {
		s.frame()
	}
	if folded() {
		t.Fatal("premise: the press did not open it")
	}
	if r, ok := w.ReviewList().ItemRect(head); !ok || !in(r, port.Point{X: hp.X - w.reviewRect().Min.X, Y: hp.Y - w.reviewRect().Min.Y}) {
		t.Fatal("premise: the head moved from under the pointer")
	}
	s.wantShape("over the head it opened, the pointer still", arrow)
	tr, ok := w.ReviewList().ItemRect(text)
	if !ok {
		t.Fatal("premise: the item's code not painted")
	}
	s.hover(reviewPoint(w, port.Point{X: tr.Dx() / 2, Y: tr.Min.Y + w.th.RowHeight(w.th.Code)/2}))
	s.wantShape("over the item's code", beam)
}

// A removed row in the review is a hand: a press opens a comment on it.
func TestShapeRemovedRow(t *testing.T) {
	l, o := newLoop(t)
	s := newSurface(t, l.W)
	s.settle()
	d := s.driver()
	if err := d.GoTo("// Point is"); err != nil {
		t.Fatal(err)
	}
	ed := l.W.cur.ed
	a, _ := ed.Selection()
	txt := ed.Text()
	end := strings.IndexByte(txt[a:], '\n')
	gone := txt[a : a+end]
	ed.ReplaceText(a, a+end+1, "") // the line goes
	d.Chord('S', 0)
	s.until("the review of the removed line", func() bool { return !l.W.Document().Modified() && !l.W.Busy() && len(l.W.ReviewItems()) == 1 })
	s.frame()
	s.frame()
	_ = o
	w := l.W
	// R115: found through the removed row's point, as the scripts do (the
	// frame's record of block rows is gone)
	p, ok := w.CodeRemovedPoint(gone)
	if !ok {
		t.Fatal("premise: no removed row painted")
	}
	p.X = w.reviewRect().Min.X + w.reviewRect().Dx()/2 // on the row's text, as before
	s.hover(p)
	s.wantShape("over a removed row", hand)
}

// A multibuffer (search results show in one): an excerpt's code is an
// I-beam; its head's fold chevron is a hand (changed, job B: the one-line
// folded row is retired); folded, the whole head is a hand, and when the
// press opens it under the still pointer, the head's words are an arrow.
func TestShapeMultibufferFoldedRow(t *testing.T) {
	w, s := shapeWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": lines(30, "c%d\n")}, "a.go")
	if err := w.OpenMultibuffer(s.h, []string{"c.go:3-12"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	l := w.listResults().list
	var id, head view.ItemID
	for _, it := range l.PaintedItems() {
		if !it.Head { // a text item is listed once its editor painted
			id = it.ID
		}
		if it.Head && head == 0 {
			head = it.ID
		}
	}
	if id == 0 || head == 0 {
		t.Fatal("premise: no excerpt and head painted")
	}
	top, _ := l.TextOrigin(id)
	_, pl := l.EditorOf(id).PaintedRows()
	s.hover(reviewPoint(w, port.Point{X: w.reviewRect().Dx() / 2, Y: top + pl[0].Y + 2}))
	s.wantShape("over an excerpt's code", beam)
	cp, ok := l.ActionPoint(head, mbuf.ActFold+w.listResults().keyOf(head))
	if !ok {
		t.Fatalf("premise: no fold chevron painted:\n%s", w.MultibufferDump())
	}
	s.hover(reviewPoint(w, cp))
	s.wantShape("over the fold chevron", hand)
	w.listResults().m.FoldItem(id)
	s.settle()
	wp := reviewPoint(w, port.Point{X: cp.X + 30, Y: cp.Y}) // on its file name (path)
	s.hover(wp)
	s.wantShape("over the folded head's path", hand)
	rest := reviewPoint(w, port.Point{X: w.reviewRect().Dx() / 2, Y: cp.Y}) // rest of folded file header (between path and right buttons)
	s.hover(rest)
	s.wantShape("over the folded file head's rest of row", arrow)
	s.click(reviewPoint(w, cp), 1)
	s.settle()
	if w.listResults().m.Folded(w.listResults().keyOf(head)) {
		t.Fatal("premise: the chevron press did not open it")
	}
	s.hover(wp)
	s.wantShape("over the open head's path", hand)
	s.hover(rest)
	s.wantShape("over the open head's rest of row", arrow)
}

// The comment button's click opens the comment box: its text is an
// I-beam. Parked as a draft (esc), its tray row and its gutter mark are
// hands, and the mark's press opens it again: an I-beam on its text.
func TestShapeCommentBoxAndDraft(t *testing.T) {
	w, s := shapeWorkspace(t, map[string]string{"a.go": lines(40, "line %d with words\n")}, "a.go")
	r := w.fileRect()
	s.hover(port.Point{X: r.Min.X + w.th.RowHeight(w.th.Code)/2, Y: s.rowY(4)})
	s.frame()
	_, at, _, ok := w.CommentButton()
	if !ok {
		t.Fatal("premise: no comment button")
	}
	s.hover(at)
	s.wantShape("over the comment button", hand)
	s.click(at, 1)
	s.settle()
	if w.comp == nil {
		t.Fatal("premise: the click opened no comment box")
	}
	s.wantShape("the box opened, the pointer still", w.shapeAt(at))
	c := w.lay.comp
	s.hover(port.Point{X: c.Min.X + c.Dx()/2, Y: c.Min.Y + c.Dy()/2})
	s.wantShape("over the comment box's text", beam)
	s.typeText("a draft that wraps a little or not")
	s.settle()
	s.key("esc")
	s.settle()
	if w.comp != nil {
		t.Fatal("premise: esc left the box open")
	}
	if len(w.lay.rows) == 0 {
		t.Fatal("premise: no tray row for the draft")
	}
	tr := w.lay.rows[0].r
	s.hover(port.Point{X: tr.Min.X + tr.Dx()/2, Y: tr.Min.Y + tr.Dy()/2})
	s.wantShape("over a tray row", hand)
	mp, ok := w.cur.ed.MarkPoint(string(w.lay.rows[0].id))
	if !ok {
		t.Fatal("premise: no gutter mark for the draft")
	}
	mp = port.Point{X: mp.X + r.Min.X, Y: mp.Y + r.Min.Y}
	s.hover(mp)
	s.wantShape("over the draft's gutter mark", hand)
	s.click(mp, 1) // a parked draft's mark opens it again in the comment box
	s.settle()
	if w.comp == nil {
		t.Fatal("premise: the mark did not open the draft")
	}
	c = w.lay.comp
	s.hover(port.Point{X: c.Min.X + 4, Y: c.Min.Y + 4})
	s.wantShape("over the reopened draft's text", beam)
}

// Beside the split's divider a press drags the split, inside a pane's
// edge too: an arrow there, never the text's I-beam.
func TestShapeDivider(t *testing.T) {
	l, _, s := foldSurface(t, 0)
	w := l.W
	d := w.lay.divider
	if d.Dy() <= 0 {
		t.Fatal("premise: no divider")
	}
	for _, x := range []float32{d.Min.X - w.th.Space.Unit + 0.5, d.Min.X, d.Max.X + w.th.Space.Unit - 0.5} {
		p := port.Point{X: x, Y: d.Min.Y + d.Dy()/3}
		s.hover(p)
		s.wantShape(fmt.Sprintf("beside the divider at x %.1f", x), arrow)
	}
}

// Drags that own their release, carried over things a click acts on: the
// comment button's drag stays a hand (its release comments), the split's
// drag an arrow; neither takes the shape of a tab under it.
func TestShapeOtherDragsOverClickables(t *testing.T) {
	w, s := newTabs(t, "dir/a.go", "dir/b.go")
	b := s.open("dir/b.go")
	b.ed.ReplaceText(0, len(b.ed.Text()), lines(40, "line %d with words\n"))
	s.settle()
	r := w.fileRect()
	// row 3: the view rests at the end, row 4 is the empty line past the last break, which takes no comment (no +)
	s.hover(port.Point{X: r.Min.X + w.th.RowHeight(w.th.Code)/2, Y: s.rowY(3)})
	s.frame()
	_, at, _, ok := w.CommentButton()
	if !ok {
		t.Fatal("premise: no comment button")
	}
	s.hover(at)
	s.wantShape("over the comment button", hand)
	tr := w.lay.strips[0].tabs
	tb := w.lay.strips[0].tabStrip.Tabs[0].Box
	tab := port.Point{X: tr.Min.X + tb.X + tb.W/2, Y: tr.Min.Y + tr.Dy()/2}
	textAt := port.Point{X: s.textX(), Y: s.rowY(8)}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: textAt})
	s.frame()
	s.wantShape("the comment button's drag over text", hand)
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: tab})
	s.frame()
	s.wantShape("the comment button's drag over a tab", hand)
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: textAt})
	s.settle()
	if w.comp == nil {
		t.Fatal("premise: the button's drag opened no comment box")
	}
	s.key("esc")
	s.settle()
}

// A hand is a click that acts: a tab's click shows it; a quick open row's
// opens its file.
func TestShapeHandMeansTheClickActs(t *testing.T) {
	w, s := newTabs(t, "dir/a.go", "dir/b.go")
	s.open("dir/b.go")
	s.frame()
	tr := w.lay.strips[0].tabs
	var other port.Point
	for _, tb := range w.lay.strips[0].tabStrip.Tabs {
		if w.lay.strips[0].tabsOf[tb.Of].file != w.cur {
			other = port.Point{X: tr.Min.X + tb.Box.X + 4, Y: tr.Min.Y + tr.Dy()/2}
		}
	}
	s.hover(other)
	s.wantShape("over the other tab", hand)
	was := w.cur
	s.click(other, 1)
	s.settle()
	if w.cur == was {
		t.Fatal("a hand over a tab whose click did nothing")
	}
	s.key("cmd-P")
	s.frame()
	s.typeText("b.go")
	s.settle()
	if w.lay.quickRows == 0 {
		t.Fatal("premise: no quick open row")
	}
	q := w.lay.quick
	row := port.Point{X: q.Min.X + q.Dx()/2, Y: q.Min.Y + w.th.Space.NoticeRow/2}
	s.hover(row)
	s.wantShape("over a quick open row", hand)
	was = w.cur
	s.click(row, 1)
	s.settle()
	if w.inp != nil || w.cur == was {
		t.Fatalf("a hand over a quick open row whose click did nothing: open %v, %s", w.inp != nil, w.cur.path)
	}
}

// The split's drag carried over the tab strip: an arrow, the release the
// split's.
func TestShapeSplitDragOverATab(t *testing.T) {
	l, _, s := foldSurface(t, 0)
	w := l.W
	d := w.lay.divider
	if d.Dy() <= 0 {
		t.Fatal("premise: no divider")
	}
	p := port.Point{X: (d.Min.X + d.Max.X) / 2, Y: d.Min.Y + d.Dy()/3}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	if !w.dragSplit {
		t.Fatal("premise: the press is not the split's")
	}
	text := port.Point{X: s.textX(), Y: s.rowY(2)}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: text})
	s.frame()
	s.wantShape("the split's drag over text", arrow)
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: text})
	s.frame()
	if w.dragSplit {
		t.Fatal("premise: the release did not end the split's drag")
	}
}
