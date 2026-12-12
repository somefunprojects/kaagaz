package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// headPoint is a point in the window on the head row id as the last frame
// painted it, at its right end (the "N lines" words), away from its
// mark control.
func headPoint(t *testing.T, w *Workspace, id view.ItemID) port.Point {
	t.Helper()
	r, ok := w.ReviewList().ItemRect(id)
	if !ok {
		t.Fatalf("premise: head %d was not painted", id)
	}
	// right of its cells, and left of the list's scrollbar zone (Lane+Unit,
	// which grows with the code face)
	return reviewPoint(w, port.Point{X: r.Max.X - max(24, w.th.Space.Lane+w.th.Space.Unit+8), Y: (r.Min.Y + r.Max.Y) / 2})
}

// R69, note 14 step 4: a press (a click, or a tap: one press with no
// pointer move or hover before it) on a folded item's head opens it. The
// press opens and nothing more: the item stays reviewed, and its rows,
// none painted in this run, count as seen only once frames paint them
// (RISK row 9). A press on an open head does not fold it.
func TestPressOnAFoldedHeadOpensIt(t *testing.T) {
	l, o, s := foldSurface(t, 0)
	w := l.W
	it, head, _ := onlyItem(t, w)
	w.codeAction(s.h, head, reviewcomp.ActMark)
	s.frame()
	if w.Summary().Reviewed != 1 {
		t.Fatal("premise: not reviewed")
	}
	l.Close()

	// a new run: the mark is kept, the record of what was painted is not;
	// folded before a frame paints its rows
	l2, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	w = l2.W
	s = newSurface(t, w)
	full := s.size
	s.size.Y = 40
	s.settle()
	w.setFocus(s.h, paneRight)
	unfoldByKey(t, w, s) // Changed (R69a): the load folded it; opened by key before a frame, as this test folds it itself
	w.Run(s.h, CmdFoldReviewed)
	s.size = full
	for range 3 {
		s.frame()
	}
	snap := w.ReviewComposite()
	head, _ = snap.Head(it.Content)
	if len(foldedItems(snap)) == 0 {
		t.Fatal("premise: not folded")
	}
	s.driver().Click(headPoint(t, w, head), 1)
	if w.rv.code.fold[it.Content] {
		t.Fatal("a press on the folded head does not open it")
	}
	for range 3 {
		s.frame()
	}
	snap = w.ReviewComposite()
	if len(foldedItems(snap)) != 0 || snap.Doc.Items[0].State != reviewdoc.Reviewed {
		t.Fatalf("after the press: %d rows folded, %v", len(foldedItems(snap)), snap.Doc.Items[0].State)
	}

	// a press on the open head's words: nothing folds, nothing is
	// unmarked (changed, job B: the press moves to the words; the head's
	// fold control folds it)
	rc, _ := w.ReviewList().ItemRect(head)
	s.driver().Click(reviewPoint(w, port.Point{X: rc.Min.X + 60, Y: (rc.Min.Y + rc.Max.Y) / 2}), 1)
	s.frame()
	if snap := w.ReviewComposite(); len(foldedItems(snap)) != 0 || snap.Doc.Items[0].State != reviewdoc.Reviewed {
		t.Fatalf("a press on an open head: %d rows folded, %v", len(foldedItems(snap)), snap.Doc.Items[0].State)
	}
	fp, ok := w.ReviewList().ActionPoint(head, reviewcomp.ActFold) // its fold control
	if !ok {
		t.Fatal("no fold control painted")
	}
	s.driver().Click(reviewPoint(w, fp), 1)
	s.frame()
	if snap := w.ReviewComposite(); len(foldedItems(snap)) == 0 || snap.Doc.Items[0].State != reviewdoc.Reviewed {
		t.Fatalf("a press on the fold cell: %d rows folded, %v", len(foldedItems(snap)), snap.Doc.Items[0].State)
	}
}

// R69, note 14 step 4: with no pointer, a folded head is reached by the
// item keys: a step stops at it, the caret in no item (a head holds none),
// the key line offers the item key to open it, and the item key opens that
// item, not the reviewed one the caret was in. The next step goes on from
// the head.
func TestItemKeysStopAtAFoldedHeadAndTheItemKeyOpensIt(t *testing.T) {
	l, s := twoLaneSurface(t)
	defer l.Close()
	w := l.W
	snap := w.ReviewComposite()
	a, b := snap.Doc.Items[0].Content, snap.Doc.Items[1].Content
	ha, _ := snap.Head(a)
	hb, _ := snap.Head(b)
	w.codeAction(s.h, ha, reviewcomp.ActMark)
	s.frame()
	w.codeAction(s.h, hb, reviewcomp.ActMark)
	s.frame()
	if w.Summary().Reviewed != 2 {
		t.Fatalf("premise: %+v", w.Summary())
	}
	w.setFocus(s.h, paneRight)
	unfoldByKey(t, w, s) // Changed (R69a): the mark folded it; opened by key, as this test folds it itself
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(a)[0])
	w.Run(s.h, CmdFoldItem)
	s.frame()
	if !w.rv.code.fold[a] {
		t.Fatal("premise: the first item is not folded")
	}
	// the caret went on to the second item, reviewed and open
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(b)[0])
	if it := w.caretItem(); it == nil || it.Content != b {
		t.Fatal("premise: the caret is not in the second item")
	}

	w.Run(s.h, CmdItemPrevious)
	s.frame()
	if it := w.caretItem(); it != nil {
		t.Fatalf("the step to the folded head leaves the caret in an item (%v)", it.Content)
	}
	if hs := strings.Join(w.Hints(), " | "); !strings.Contains(hs, w.keyName(CmdFoldOpen)+" open") {
		t.Fatalf("at the folded head the key line has no open key: %s", hs)
	}
	// the next step goes on from the head, to the second item's text
	w.Run(s.h, CmdItemNext)
	s.frame()
	if it := w.caretItem(); it == nil || it.Content != b {
		t.Fatal("the step after the folded head does not reach the second item")
	}
	w.Run(s.h, CmdItemPrevious)
	s.frame()

	w.Run(s.h, CmdFoldItem)
	s.frame()
	if w.rv.code.fold[a] || w.rv.code.fold[b] {
		t.Fatalf("the item key at the folded head: first folded %v, second folded %v", w.rv.code.fold[a], w.rv.code.fold[b])
	}
	if sm := w.Summary(); sm.Reviewed != 2 {
		t.Fatalf("opening changed the marks: %+v", sm)
	}
}

func rowAt(doc *reviewdoc.Doc, r int) reviewdoc.Row {
	if r < 0 || r >= len(doc.Rows) {
		return nil
	}
	return doc.Rows[r]
}
