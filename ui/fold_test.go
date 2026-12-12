package ui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// RISK row 9 ("seen"), note 14 step 4, R69: a reviewed item folds by the
// person's key (here; by itself: R69a), and a fold reads nothing. A mark kept from an earlier run
// is reviewed while this run has painted none of its rows: folded, frames
// paint its head and never its rows, and the record says so. Were a fold
// counted as painting, the item would come out seen here without a row on
// screen.
func TestFoldedItemIsNotRead(t *testing.T) {
	l, o, s := foldSurface(t, 0)
	w := l.W
	it, head, _ := onlyItem(t, w)
	if !w.reviewPainted() {
		t.Fatal("premise: the pane was not painted")
	}
	w.codeAction(s.h, head, reviewcomp.ActMark)
	s.frame()
	if n := w.Summary().Reviewed; n != 1 {
		t.Fatalf("premise: the item painted whole is not reviewed (%d)", n)
	}
	l.Close()

	// a new run: the mark is kept, the record of what was painted is not
	l2, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	w = l2.W
	s = newSurface(t, w)
	full := s.size
	s.size.Y = 40 // loaded with no room for the review pane: none of its rows painted
	s.settle()
	if w.reviewRect().Dy() >= minPane || len(w.ReviewList().PaintedItems()) != 0 {
		t.Fatalf("premise: the review pane was painted while loading: %v", w.reviewRect())
	}
	w.setFocus(s.h, paneRight)
	unfoldByKey(t, w, s)              // Changed (R69a): the load folded it; opened by key before a frame, as this test folds it itself
	if !w.Run(s.h, CmdFoldReviewed) { // before a frame paints its rows
		t.Fatal("the key to fold the reviewed items does nothing")
	}
	s.size = full
	for range 4 {
		s.frame()
	}
	snap := w.ReviewComposite()
	if len(snap.Doc.Items) != 1 || snap.Doc.Items[0].State != reviewdoc.Reviewed || snap.Doc.Items[0].Content != it.Content {
		t.Fatalf("premise: after the restart the item is not the reviewed one")
	}
	head, _ = snap.Head(it.Content)
	folded := foldedItems(snap)
	for _, id := range snap.Texts(it.Content) {
		if !folded[id] {
			t.Fatalf("the reviewed item's text %d is not folded", id)
		}
	}
	if folded[head] {
		t.Fatal("the item's head is folded")
	}
	headSeen := false
	for _, p := range w.ReviewList().PaintedItems() {
		if folded[p.ID] {
			t.Fatalf("a folded row %d is reported painted", p.ID)
		}
		headSeen = headSeen || p.ID == head
	}
	if !headSeen {
		t.Fatal("premise: the folded item's head was not painted")
	}
	// (R115: the paint record is gone; nothing is counted as seen)

	// opened by the same key
	w.Run(s.h, CmdFoldReviewed)
	for range 3 {
		s.frame()
	}
	if len(foldedItems(w.ReviewComposite())) != 0 {
		t.Fatal("the key a second time leaves lines folded")
	}
}

// R69a: nothing folds but by the person's mark, a load that folds, or a
// key. A reviewed item folds when marked and is folded in the next run;
// opened by key it stays open, its head in the done grey; the item key
// folds it, its head then says how many lines (R70a), and opens it again.
func TestFoldsByMarkAndLoadOnly(t *testing.T) {
	l, o, s := foldSurface(t, 0)
	w := l.W
	it, head, _ := onlyItem(t, w)
	w.codeAction(s.h, head, reviewcomp.ActMark)
	for range 3 {
		s.frame()
	}
	snap := w.ReviewComposite()
	if snap.Doc.Items[0].State != reviewdoc.Reviewed {
		t.Fatal("premise: not reviewed")
	}
	if len(foldedItems(snap)) == 0 {
		t.Fatal("marked reviewed, it did not fold")
	}
	if h := snap.Item(headIndex(snap, head)).Head; !h.Folded || !strings.HasSuffix(headWords(h), " lines") {
		t.Fatalf("folded by the mark, the head reads %q", headWords(h))
	}
	unfoldByKey(t, w, s)
	snap = w.ReviewComposite()
	hi := headIndex(snap, head)
	if h := snap.Item(hi).Head; !h.Reviewed || h.Folded || strings.HasSuffix(headWords(h), " lines") {
		t.Fatalf("the reviewed head: reviewed %v, folded %v, %q", h.Reviewed, h.Folded, headWords(h))
	}
	l.Close()
	l2, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	w = l2.W
	s = newSurface(t, w)
	s.settle()
	w.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}
	if len(foldedItems(w.ReviewComposite())) == 0 {
		t.Fatal("after a restart the reviewed item is not folded")
	}
	unfoldByKey(t, w, s)

	// the item's key, with the caret in it
	snap = w.ReviewComposite()
	head, _ = snap.Head(it.Content)
	w.ReviewList().FocusItem(s.h, snap.Texts(it.Content)[0])
	if hs := strings.Join(w.Hints(), " | "); !strings.Contains(hs, w.keyName(CmdFoldClose)+" fold") {
		t.Fatalf("the key line has no fold key: %s", hs)
	}
	rows := 0
	for i := 0; i < snap.Len(); i++ {
		if x := snap.Item(i); x.Card == head && x.ID != head {
			rows += max(1, x.EstLines)
		}
	}
	w.Run(s.h, CmdFoldItem)
	s.frame()
	snap = w.ReviewComposite()
	h := snap.Item(headIndex(snap, head)).Head
	if !h.Folded || len(foldedItems(snap)) == 0 {
		t.Fatal("the item key does not fold the reviewed item")
	}
	if want := " lines"; !strings.HasSuffix(headWords(h), want) {
		t.Fatalf("the folded head reads %q", headWords(h))
	}
	if n, _ := strconv.Atoi(strings.Fields(h.Cells[len(h.Cells)-1].Text)[0]); n <= 0 || n < rows-2*w.codeOptions().Context {
		t.Fatalf("the head says %d lines; the item's rows are some %d", n, rows)
	}
	w.Run(s.h, CmdFoldItem)
	s.frame()
	if len(foldedItems(w.ReviewComposite())) != 0 {
		t.Fatal("the item key a second time leaves it folded")
	}

	// a fold lasts while the item is reviewed: folded and unmarked it is
	// open; marked again it folds, by that mark
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(it.Content)[0])
	w.Run(s.h, CmdFoldItem)
	s.frame()
	if len(foldedItems(w.ReviewComposite())) == 0 {
		t.Fatal("premise: not folded")
	}
	w.codeAction(s.h, head, reviewcomp.ActMark) // unmarks
	for range 3 {
		s.frame()
	}
	if len(foldedItems(w.ReviewComposite())) != 0 {
		t.Fatal("unmarked, it stays folded")
	}
	w.codeAction(s.h, head, reviewcomp.ActMark)
	for range 3 {
		s.frame()
	}
	if snap := w.ReviewComposite(); snap.Doc.Items[0].State != reviewdoc.Reviewed || len(foldedItems(snap)) == 0 {
		t.Fatalf("unmarked and marked again: %v, %d lines folded", snap.Doc.Items[0].State, len(foldedItems(snap)))
	}
}

// R69, rev-14-4b: the item key acts on the item the caret is in. In an
// item not reviewed it refuses, even with another item folded (it opened
// that one before); with the caret in no item it opens the item it folded
// last. A folded head holds no caret (heads have no editor), so the key
// for every reviewed item opens it too. An item changed under its mark is
// not reviewed for the keys.
func TestFoldItemKeyActsOnTheCaretItem(t *testing.T) {
	l, s := twoLaneSurface(t)
	defer l.Close()
	w := l.W
	snap := w.ReviewComposite()
	a, b := snap.Doc.Items[0].Content, snap.Doc.Items[1].Content
	ha, _ := snap.Head(a)
	w.codeAction(s.h, ha, reviewcomp.ActMark)
	s.frame()
	if st := w.ReviewComposite().Doc.Items[0].State; st != reviewdoc.Reviewed {
		t.Fatalf("premise: the first item is %v", st)
	}
	unfoldByKey(t, w, s) // Changed (R69a): the mark folded it; opened by key, as this test folds it itself
	w.setFocus(s.h, paneRight)
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(a)[0])
	w.Run(s.h, CmdFoldItem)
	s.frame()
	if !w.rv.code.fold[a] {
		t.Fatal("premise: the item key does not fold the reviewed item")
	}
	// the caret in the second item, not reviewed
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(b)[0])
	if it := w.caretItem(); it == nil || it.Content != b {
		t.Fatal("premise: the caret is not in the second item")
	}
	// Changed (job B): an item not reviewed folds too
	if hs := strings.Join(w.Hints(), " | "); !strings.Contains(hs, w.foldKeyHint(false, false)+" fold") {
		t.Fatalf("the item key not offered in an item not reviewed: %s", hs)
	}
	w.Run(s.h, CmdFoldItem)
	s.frame()
	if !w.rv.code.fold[b] || !w.rv.code.fold[a] {
		t.Fatalf("the item key in an item not reviewed: %q, folded %v %v", w.Message(), w.rv.code.fold[a], w.rv.code.fold[b])
	}
	// the all key opens them (every one is folded)
	w.Run(s.h, CmdFoldReviewed)
	s.frame()
	if len(foldedItems(w.ReviewComposite())) != 0 {
		t.Fatal("the key for every reviewed item leaves it folded")
	}

	// changed under its mark: the keys do not count it reviewed
	w.setFocus(s.h, paneLeft)
	if err := s.driver().GoTo("// Zero is"); err != nil { // the first item's line
		t.Fatal(err)
	}
	s.driver().Type("X")
	s.frame()
	if !w.ReviewComposite().Drifted(a) {
		t.Fatal("premise: the typed letter did not change the item")
	}
	w.setFocus(s.h, paneRight)
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(a)[0])
	// Changed (job B fix round: an edited item folds like any other, its
	// head saying "unsaved"): the item key folds it; the all key, the
	// other item open, folds that too
	if hs := strings.Join(w.Hints(), " | "); !strings.Contains(hs, w.keyName(CmdFoldClose)+" fold") {
		t.Fatalf("the item key not offered for an item changed under its mark: %s", hs)
	}
	w.Run(s.h, CmdFoldItem)
	s.frame()
	if !w.rv.code.fold[a] {
		t.Fatalf("the item key on a changed item: %q", w.Message())
	}
	w.Run(s.h, CmdFoldReviewed)
	s.frame()
	if !w.rv.code.fold[a] || !w.rv.code.fold[b] {
		t.Fatalf("the all key with one item open: folded %v %v (%q)", w.rv.code.fold[a], w.rv.code.fold[b], w.Message())
	}
}

// unfoldByKey opens, by the all key, what a mark or a load folded (R69a),
// for a test of what the person folds themselves. It fails if none was
// folded: the test would not be where it thinks it is. (Changed, job B:
// with any item open the key folds them all first; a second press opens
// them all.)
func unfoldByKey(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	if len(foldedItems(w.ReviewComposite())) == 0 {
		t.Fatal("premise (R69a): no reviewed item folded by itself")
	}
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdFoldReviewed)
	for range 3 {
		s.frame()
	}
	if len(foldedItems(w.ReviewComposite())) != 0 {
		w.Run(s.h, CmdFoldReviewed)
		for range 3 {
			s.frame()
		}
	}
	if n := len(foldedItems(w.ReviewComposite())); n != 0 {
		t.Fatalf("premise: the key left %d rows folded: %q", n, w.Message())
	}
}

func foldedItems(snap *reviewcomp.Snapshot) map[view.ItemID]bool {
	out := map[view.ItemID]bool{}
	for i := 0; i < snap.Len(); i++ {
		if x := snap.Item(i); x.Folded {
			out[x.ID] = true
		}
	}
	return out
}

func headIndex(snap *reviewcomp.Snapshot, id view.ItemID) int {
	for i := 0; i < snap.Len(); i++ {
		if snap.Item(i).ID == id {
			return i
		}
	}
	return -1
}

func headWords(h *view.HeadRow) string {
	var ws []string
	for _, c := range h.Cells {
		if c.Text != "" {
			ws = append(ws, c.Text)
		}
	}
	return strings.Join(ws, " ")
}

// foldSurface is codeSurface keeping the loop's options (for a restart),
// with the review pane paneH high from before the item is made (0: the
// window as it is).
func foldSurface(t *testing.T, paneH float32) (*Loop, LoopOptions, *surface) {
	t.Helper()
	l, o := newLoop(t)
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	if th := l.W.Theme(); paneH > 0 {
		s.size.Y = th.Space.PaneHeader + th.Space.KeyStrip + th.Space.LaneStrip + paneH
		s.frame()
	}
	if err := d.GoTo("// Point is"); err != nil {
		t.Fatal(err)
	}
	d.Type("// Edited by hand.\n")
	d.Chord('S', 0)
	s.until("the review of the saved edit", func() bool { return !l.W.Document().Modified() && !l.W.Busy() && len(l.W.ReviewItems()) == 1 })
	s.frame()
	s.frame()
	return l, o, s
}
