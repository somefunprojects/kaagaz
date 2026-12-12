package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// rev11dBothReviewed is twoLaneSurface with both items marked reviewed
// (each painted whole first), the review pane focused.
func rev11dBothReviewed(t *testing.T) (*Loop, *surface, reviewdoc.ContentID, reviewdoc.ContentID) {
	t.Helper()
	l, s := twoLaneSurface(t)
	w := l.W
	snap := w.ReviewComposite()
	a, b := snap.Doc.Items[0].Content, snap.Doc.Items[1].Content
	for _, c := range []reviewdoc.ContentID{a, b} {
		h, _ := w.ReviewComposite().Head(c)
		w.codeAction(s.h, h, reviewcomp.ActMark)
		for range 3 {
			s.frame()
		}
	}
	for i, it := range w.ReviewComposite().Doc.Items[:2] {
		if it.State != reviewdoc.Reviewed {
			l.Close()
			t.Fatalf("premise: item %d is %v, not reviewed", i, it.State)
		}
	}
	w.setFocus(s.h, paneRight)
	unfoldByKey(t, w, s) // Changed (R69a): the mark folded it; opened by key, as this test folds it itself
	return l, s, a, b
}

// BIG. The item key is "Fold the reviewed item, or open it" (keymap.go),
// and the key line names it "fold" with the caret in a reviewed item. Fold
// the first of two reviewed items and press the same key again, as anyone
// undoing a press they did not want would: the first item must open again.
// The fold sends the caret into the next item, so the second press folds
// THAT item too: two presses of one toggle hide two items' rows, and the
// item the person folded cannot be opened by its own key.
func TestZZRev11dFoldItemKeyTwiceFoldsTheNextItem(t *testing.T) {
	l, s, a, b := rev11dBothReviewed(t)
	defer l.Close()
	w := l.W
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(a)[0])
	if it := w.caretItem(); it == nil || it.Content != a {
		t.Fatal("premise: the caret is not in the first item")
	}
	w.Run(s.h, CmdFoldItem)
	s.frame()
	if !w.rv.code.fold[a] {
		t.Fatal("premise: the item key did not fold the first item")
	}
	hints := strings.Join(w.Hints(), " | ")
	w.Run(s.h, CmdFoldItem)
	s.frame()
	if w.rv.code.fold[b] {
		t.Fatalf("a second press of the item key folded the OTHER item (the caret had moved into it); key line before the press: %s", hints)
	}
	if w.rv.code.fold[a] {
		t.Fatalf("a second press of the item key does not open the item it folded: %q; key line: %s", w.Message(), hints)
	}
}

// SMALL. cmd-alt-J is "Next review item". With the next item folded (a
// reviewed item the person folded), the step skips it without a word: its
// rows make no editor, so itemStep looks past it. With every later item
// folded the key says "no more items that way" although items follow.
func TestZZRev11dNextItemSkipsAFoldedItem(t *testing.T) {
	l, s, a, b := rev11dBothReviewed(t)
	defer l.Close()
	w := l.W
	w.setFolds(true, b)
	s.frame()
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(a)[0])
	if it := w.caretItem(); it == nil || it.Content != a {
		t.Fatal("premise: the caret is not in the first item")
	}
	w.Run(s.h, CmdItemNext)
	s.frame()
	if it := w.caretItem(); it != nil && it.Content == b {
		return
	}
	vis := w.ReviewList().Visible()
	hb, _ := w.ReviewComposite().Head(b)
	top := len(vis) > 0 && vis[0] == hb
	if !top {
		t.Fatalf("cmd-alt-J from the first item does not reach the folded second item (caret still in the first: %v, head at top %v): %q", w.caretItem() != nil && w.caretItem().Content == a, top, w.Message())
	}
}
