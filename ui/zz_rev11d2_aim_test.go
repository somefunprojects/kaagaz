package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// rev11d2Aimed: two reviewed items; the first folded by its key (the caret
// leaves it, the aim stays on its head), then opened by a press on its
// head (the aim is not moved). It returns the two items' content ids.
func rev11d2Aimed(t *testing.T, s *surface, w *Workspace) (a, b view.ItemID) {
	t.Helper()
	snap := w.ReviewComposite()
	ca, cb := snap.Doc.Items[0].Content, snap.Doc.Items[1].Content
	ha, _ := snap.Head(ca)
	hb, _ := snap.Head(cb)
	w.codeAction(s.h, ha, reviewcomp.ActMark)
	s.frame()
	w.codeAction(s.h, hb, reviewcomp.ActMark)
	for range 3 {
		s.frame()
	}
	if w.Summary().Reviewed != 2 {
		t.Fatalf("premise: %+v", w.Summary())
	}
	w.setFocus(s.h, paneRight)
	unfoldByKey(t, w, s) // Changed (R69a): the mark folded it; opened by key, as this test folds it itself
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(ca)[0])
	w.Run(s.h, CmdFoldItem)
	for range 3 {
		s.frame()
	}
	if !w.rv.code.fold[ca] {
		t.Fatal("premise: the first item did not fold")
	}
	ha, _ = w.ReviewComposite().Head(ca)
	s.driver().Click(headPoint(t, w, ha), 1)
	for range 3 {
		s.frame()
	}
	if w.rv.code.fold[ca] {
		t.Fatal("premise: the press did not open the first item")
	}
	ha, _ = w.ReviewComposite().Head(ca)
	hb, _ = w.ReviewComposite().Head(cb)
	return ha, hb
}

// SMALL. After the first item was folded by its key and opened by a press,
// the person scrolls down until the second item's head is at the top and
// the first is out of sight. The caret is in no item; the key line offers
// "fold" and the item key folds the first item, off screen, not the one
// in view (aimed: lastFold, never dropped, whatever the pane shows).
func TestZZRev11d2ItemKeyFoldsAnItemOffScreen(t *testing.T) {
	l, s := twoLaneSurface(t)
	defer l.Close()
	w := l.W
	ha, hb := rev11d2Aimed(t, s, w)
	snap := w.ReviewComposite()
	ca, cb := snap.ItemOf(ha).Content, snap.ItemOf(hb).Content

	// a short pane, the second head at its top
	s.size.Y = 260
	s.settle()
	w.ReviewList().ScrollToItem(hb)
	for range 3 {
		s.frame()
	}
	vis := w.ReviewList().Visible()
	for _, id := range vis {
		if id == ha {
			t.Fatal("premise: the first head is still on screen")
		}
		if snap.ItemOf(id) != nil && snap.ItemOf(id).Content == ca {
			t.Fatal("premise: the first item is still on screen")
		}
	}
	if w.caretItem() != nil {
		t.Fatal("premise: the caret is in an item")
	}
	hs := strings.Join(w.Hints(), " | ")
	w.Run(s.h, CmdFoldItem)
	s.frame()
	if w.rv.code.fold[ca] && !w.rv.code.fold[cb] {
		t.Fatalf("the item key, the second head in view and the first out of sight, folds the first (key line: %s; message: %q)", hs, w.Message())
	}
}

// Typing with the caret in no item (after the item key folded the item it
// was in) must change no buffer.
func TestZZRev11d2TypingAfterAFoldChangesNothing(t *testing.T) {
	l, s := twoLaneSurface(t)
	defer l.Close()
	w := l.W
	snap := w.ReviewComposite()
	ca := snap.Doc.Items[0].Content
	ha, _ := snap.Head(ca)
	w.codeAction(s.h, ha, reviewcomp.ActMark)
	for range 3 {
		s.frame()
	}
	rev := w.Document().Buf.Snapshot().Rev()
	w.setFocus(s.h, paneRight)
	unfoldByKey(t, w, s) // Changed (R69a): the mark folded it; opened by key, as this test folds it itself
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(ca)[0])
	w.Run(s.h, CmdFoldItem)
	for range 3 {
		s.frame()
	}
	if !w.rv.code.fold[ca] || w.caretItem() != nil {
		t.Fatal("premise: not folded with the caret out")
	}
	s.driver().Type("zz\n\b\b")
	for range 3 {
		s.frame()
	}
	if got := w.Document().Buf.Snapshot().Rev(); got != rev || w.Document().Modified() {
		t.Fatalf("typing with the caret in no item changed the file (modified %v)", w.Document().Modified())
	}
}

// SMALL. The item keys stop at a folded head with the caret in no item
// (new in this change). There the key line still offers "cmd-E mark", and
// cmd-E answers "the caret is not in an item": a key offered on the line
// that does nothing at the place the keys put the person. (It should act
// on the aimed item, as the fold key does, or not be offered.)
func TestZZRev11d2MarkKeyOfferedAtAFoldedHeadDoesNothing(t *testing.T) {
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
	w.setFocus(s.h, paneRight)
	unfoldByKey(t, w, s) // Changed (R69a): the mark folded it; opened by key, as this test folds it itself
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(a)[0])
	w.Run(s.h, CmdFoldItem)
	s.frame()
	w.ReviewList().FocusItem(s.h, w.ReviewComposite().Texts(b)[0])
	w.Run(s.h, CmdItemPrevious)
	for range 3 {
		s.frame()
	}
	if !w.rv.code.fold[a] || w.caretItem() != nil {
		t.Fatal("premise: not stopped at the folded head")
	}
	hs := strings.Join(w.Hints(), " | ")
	if !strings.Contains(hs, w.keyName(CmdMarkReviewed)+" mark") {
		t.Skipf("the key line does not offer the mark key here: %s", hs)
	}
	w.Run(s.h, CmdMarkReviewed)
	s.frame()
	if m := w.Message(); strings.Contains(m, "not in an item") {
		t.Fatalf("at the folded head the key line offers %q, and the key says %q", w.keyName(CmdMarkReviewed)+" mark", m)
	}
}
