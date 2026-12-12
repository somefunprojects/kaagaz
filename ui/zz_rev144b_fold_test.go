package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// R69: nothing folds on its own. A folded item whose lines change under
// its mark opens at once (Snapshot.Item), as a lapsed one does, and
// DECISIONS says a fold lasts only while its item is reviewed. But the
// fold stays in codeView.fold (keepFolds runs on a reload only), so when
// the change is taken back (one backspace, an undo) the item folds again
// with no key pressed: rows the person was just reading vanish.
func TestZZRev144bDriftTakenBackFoldsWithoutAKey(t *testing.T) {
	l, _, s := foldSurface(t, 0)
	defer l.Close()
	w := l.W
	d := s.driver()
	_, head, _ := onlyItem(t, w)
	w.codeAction(s.h, head, reviewcomp.ActMark)
	for range 3 {
		s.frame()
	}
	if w.Summary().Reviewed != 1 {
		t.Fatal("premise: not reviewed")
	}
	unfoldByKey(t, w, s) // Changed (R69a): the mark folded it; opened by key, as this test folds it itself
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdFoldReviewed)
	s.frame()
	if len(foldedItems(w.ReviewComposite())) == 0 {
		t.Fatal("premise: the key did not fold it")
	}
	// change the item's lines in the file pane: it opens
	w.setFocus(s.h, paneLeft)
	if err := d.GoTo("// Edited by hand."); err != nil {
		t.Fatal(err)
	}
	d.Keys(port.KeyRight, 0, len("// Edited"))
	d.Type("X")
	for range 2 {
		s.frame()
	}
	if n := len(foldedItems(w.ReviewComposite())); n != 0 {
		t.Fatalf("premise: changed under its mark, %d rows still folded", n)
	}
	// take the change back: no key pressed
	d.Key(port.KeyBackspace, 0)
	for range 2 {
		s.frame()
	}
	if !strings.Contains(w.Text(), "// Edited by hand.") {
		t.Fatal("premise: the change was not taken back")
	}
	if n := len(foldedItems(w.ReviewComposite())); n != 0 {
		t.Fatalf("the change taken back, %d rows folded again with no key pressed (R69)", n)
	}
}
