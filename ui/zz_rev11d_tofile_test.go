package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// SMALL. cmd-alt-G is "Go to the place at the caret in the file". An item
// whose line ends in a tab is shown as a read-only copy of the review's
// text (reviewcomp: a hidden character is not exact), a text item with no Path.
// With the caret in that code, the key line offers "cmd-alt-G in the file"
// (itemHints: the caret is in an item), and the key answers "the caret is
// not in an excerpt" (itemToFile reads Path only): false on its face, and
// the person cannot get from that item to its file by key.
func TestZZRev11dToFileFromACopyIsRefusedFalsely(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	if err := d.GoTo("// Point is"); err != nil {
		t.Fatal(err)
	}
	d.Type("// Edited by hand.\u200b\n") // a hidden character: a copy (a trailing tab is live since tf-review-ws)
	d.Chord('S', 0)
	s.until("the review of the saved edit", func() bool {
		return !l.W.Document().Modified() && !l.W.Busy() && len(l.W.ReviewItems()) == 1
	})
	for range 3 {
		s.frame()
	}
	w := l.W
	snap := w.ReviewComposite()
	it := snap.Doc.Items[0]
	var copyID view.ItemID
	for i := 0; i < snap.Len(); i++ {
		x := snap.Item(i)
		if x.Kind == view.TextWindow && x.Text != nil && x.Text.Path == "" && snap.ItemOf(x.ID) == it {
			copyID = x.ID
		}
	}
	if copyID == 0 {
		t.Fatal("premise: the hidden character did not make a read-only copy")
	}
	w.setFocus(s.h, paneRight)
	w.ReviewList().FocusItem(s.h, copyID)
	if c := w.caretItem(); c == nil || c.Content != it.Content {
		t.Fatal("premise: the caret is not in the copy")
	}
	hints := strings.Join(w.Hints(), " | ")
	w.Run(s.h, CmdItemToFile)
	s.frame()
	if w.keysRole() != paneLeft {
		t.Fatalf("cmd-alt-G with the caret in the item's code (a read-only copy) says %q; the key line offered it: %s", w.Message(), hints)
	}
}

// BIG. cmd-alt-J / cmd-alt-shift-J step "between items" (R66 key line).
// An item shown only as a read-only copy (here: its added line ends in a
// tab) has text items with no Window, and itemStep looks only at text
// items with a Window (3ce020f made that explicit): the key steps over the
// item without a word, and from the item before it says "no more items
// that way" while an item the person has not reviewed is still below.
func TestZZRev11dNextItemSkipsAnItemShownAsACopy(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	if err := d.GoTo("// Point is"); err != nil {
		t.Fatal(err)
	}
	d.Type("// Edited by hand.\n")
	if err := d.GoTo("// Empty reports"); err != nil {
		t.Fatal(err)
	}
	d.Type("// Zero is the origin.\u200b\nfunc Zero() Point { return Point{} }\n\n")
	d.Chord('S', 0)
	s.until("the review of both edits", func() bool {
		return !l.W.Document().Modified() && !l.W.Busy() && len(l.W.ReviewItems()) >= 2
	})
	for range 3 {
		s.frame()
	}
	w := l.W
	snap := w.ReviewComposite()
	heads := w.codeHeads()
	if len(heads) < 2 {
		t.Fatalf("premise: %d items", len(heads))
	}
	// which item is the copy, which is live
	var live, copied view.ItemID
	for _, hd := range heads {
		it := snap.ItemOf(hd)
		hasWin := false
		for _, id := range snap.Texts(it.Content) {
			for i := 0; i < snap.Len(); i++ {
				if x := snap.Item(i); x.ID == id && x.Text != nil && x.Text.Path != "" {
					hasWin = true
				}
			}
		}
		if hasWin {
			live = hd
		} else {
			copied = hd
		}
	}
	if live == 0 || copied == 0 {
		t.Fatalf("premise: no item shown only as a copy (live %d, copy %d)", live, copied)
	}
	w.setFocus(s.h, paneRight)
	w.ReviewList().FocusItem(s.h, snap.Texts(snap.ItemOf(live).Content)[0])
	fwd := true
	for i, hd := range heads {
		if hd == copied && i == 0 {
			fwd = false // the copy is first: step back to it
		}
	}
	if fwd {
		w.Run(s.h, CmdItemNext)
	} else {
		w.Run(s.h, CmdItemPrevious)
	}
	s.frame()
	if c := w.caretItem(); c == nil || c != snap.ItemOf(copied) {
		vis := w.ReviewList().Visible()
		t.Fatalf("the item key from the live item does not reach the item shown as a copy (head at top: %v): %q", len(vis) > 0 && vis[0] == copied, w.Message())
	}
}
