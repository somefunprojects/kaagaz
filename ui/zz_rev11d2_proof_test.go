package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// BIG. The lane head is "of this moment" (Snapshot.laneNow): an item that
// changed under its mark lowers its lane's "N of M reviewed". compcheck
// wants the document's own count ("1 of 1") in that head. The two agree
// only until the composite is built again while the item is changed: the
// fold key on the other reviewed item rebuilds it (setFolds), compcheck
// then reads "0 of 1" where the row says "1 of 1", and the pane puts
// "NOT PROVED: this view may not show the whole review document" over a
// view that shows all of it.
func TestZZRev11d2FoldWhileAnItemIsChangedSaysNotProved(t *testing.T) {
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
	for range 3 {
		s.frame()
	}
	if w.Summary().Reviewed != 2 {
		t.Fatalf("premise: %+v", w.Summary())
	}
	unfoldByKey(t, w, s) // Changed (R69a): the mark folded it; opened by key, as this test folds it itself
	// a letter typed into the first item, in the file pane
	w.setFocus(s.h, paneLeft)
	if err := s.driver().GoTo("// Zero is"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("X")
	for range 3 {
		s.frame()
	}
	if !w.ReviewComposite().Drifted(a) {
		t.Fatal("premise: the typed letter did not change the first item")
	}
	// fold the second item, reviewed and unchanged, by its key
	w.setFocus(s.h, paneRight)
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(b)[0])
	w.Run(s.h, CmdFoldItem)
	for range 3 {
		s.frame()
	}
	if !w.rv.code.fold[b] {
		t.Fatal("premise: the second item did not fold")
	}
	snap = w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		if it := snap.Item(i); it.Head != nil && len(it.Head.Cells) > 0 && strings.HasPrefix(it.Head.Cells[0].Text, "NOT PROVED") {
			t.Fatalf("the pane says %q", it.Head.Cells[0].Text)
		}
	}
	if st := snap.Doc.Items[1].State; st != reviewdoc.Reviewed {
		t.Fatalf("premise: second item %v", st)
	}
}

// BIG, the same hole with no key pressed: a reviewed item folded, then
// edited in the file pane. The edit opens the fold (dropDriftedFolds,
// setFolds), which builds the composite again with the item changed under
// its mark, and the pane says NOT PROVED.
func TestZZRev11d2EditingAFoldedItemSaysNotProved(t *testing.T) {
	l, s := twoLaneSurface(t)
	defer l.Close()
	w := l.W
	snap := w.ReviewComposite()
	a := snap.Doc.Items[0].Content
	ha, _ := snap.Head(a)
	w.codeAction(s.h, ha, reviewcomp.ActMark)
	for range 3 {
		s.frame()
	}
	if w.Summary().Reviewed != 1 {
		t.Fatalf("premise: %+v", w.Summary())
	}
	unfoldByKey(t, w, s) // Changed (R69a): the mark folded it; opened by key, as this test folds it itself
	w.setFocus(s.h, paneRight)
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(a)[0])
	w.Run(s.h, CmdFoldItem)
	for range 3 {
		s.frame()
	}
	if !w.rv.code.fold[a] {
		t.Fatal("premise: the item did not fold")
	}
	w.setFocus(s.h, paneLeft)
	if err := s.driver().GoTo("// Zero is"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("X")
	for range 3 {
		s.frame()
	}
	snap = w.ReviewComposite()
	if !snap.Drifted(a) {
		t.Fatal("premise: the typed letter did not change the item")
	}
}
