package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// undoList is twoFileList with the view's undo on and the keys of the Mac
// keymap; unfold, when set, is the List's Unfold: it opens the item's fold
// in the next snapshot (as a review's mark fold opens).
func undoList(t *testing.T, unfold bool) (*listHarness, *Document, *[]ItemID) {
	x, a, _ := twoFileList(t)
	x.l.ViewUndo = true
	x.l.Keys = func() InputLayer {
		k, err := NewKeymapLayer(DemoKeymap, MacKeymap)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	var opened []ItemID
	if unfold {
		x.l.Unfold = func(_ port.Host, id ItemID) bool {
			opened = append(opened, id)
			items := append([]Item(nil), x.src.snap.items...)
			for i := range items {
				if items[i].ID == id {
					items[i].Folded = false
				}
			}
			x.src.snap = &listSnap{items: items}
			return true
		}
	}
	var said []string
	x.l.Say = func(s string) { said = append(said, s) }
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("said: %q", said)
		}
	})
	return x, a, &opened
}

// A mark that folds the item holding the caret leaves no item with the
// keys; cmd-Z then still undoes the view's latest edit, opening the fold of
// the item it is in, and cmd-shift-Z redoes it (R51, R60a; piece 10). Any
// fold that takes the caret's item does it, not one kind of mark: here
// every text item folds, the caret's first.
func TestListUndoWithNoFocusOpensTheFoldedItem(t *testing.T) {
	x, a, opened := undoList(t, true)
	x.l.FocusItem(x.h, 11)
	x.frame()
	x.typ("EDIT")
	if !strings.Contains(a.Buf.Snapshot().Text().String(), "EDIT") {
		t.Fatal("premise: the edit was not typed")
	}
	x.fold(true, 11, 21)
	if id, ed := x.l.Focused(); id != 0 || ed != nil {
		t.Fatalf("premise: with every text folded the caret is in item %d", id)
	}
	x.l.Event(x.h, cmdZ(false))
	x.frame()
	if strings.Contains(a.Buf.Snapshot().Text().String(), "EDIT") {
		t.Fatalf("cmd-Z with no item focused did not undo the edit in the folded item (opened %v)", *opened)
	}
	if len(*opened) != 1 || (*opened)[0] != 11 {
		t.Fatalf("the undo opened %v, want the item of the edit (11) alone", *opened)
	}
	if id, _ := x.l.Focused(); id != 11 {
		t.Fatalf("after the undo the keys are in item %d, want 11 (the change's)", id)
	}

	x.fold(true, 11)
	if id, _ := x.l.Focused(); id == 11 {
		t.Fatal("premise: the caret stayed in folded item 11")
	}
	x.l.Unfocus(x.h)
	x.frame()
	x.l.Event(x.h, cmdZ(true))
	x.frame()
	if !strings.Contains(a.Buf.Snapshot().Text().String(), "EDIT") {
		t.Fatal("cmd-shift-Z with no item focused did not redo the edit in the folded item")
	}
}

// With nothing folded and no item focused (a mark took the keys away),
// cmd-Z undoes the view's latest edit where it is shown.
func TestListUndoWithNoFocusNothingFolded(t *testing.T) {
	x, a, opened := undoList(t, true)
	x.l.FocusItem(x.h, 11)
	x.frame()
	x.typ("EDIT")
	x.l.Unfocus(x.h)
	x.frame()
	x.l.Event(x.h, cmdZ(false))
	x.frame()
	if strings.Contains(a.Buf.Snapshot().Text().String(), "EDIT") {
		t.Fatal("cmd-Z with no item focused did not undo the edit")
	}
	if len(*opened) != 0 {
		t.Fatalf("the undo opened %v with nothing folded", *opened)
	}
}

// With no Unfold, an undo whose change is in a folded item alone says so
// and changes nothing (the fold is not opened behind the List's back).
func TestListUndoWithNoFocusNoUnfoldRefuses(t *testing.T) {
	x, a, _ := undoList(t, false)
	x.l.FocusItem(x.h, 11)
	x.frame()
	x.typ("EDIT")
	x.fold(true, 11, 21)
	var said []string
	x.l.Say = func(s string) { said = append(said, s) }
	x.l.Event(x.h, cmdZ(false))
	x.frame()
	if !strings.Contains(a.Buf.Snapshot().Text().String(), "EDIT") {
		t.Fatal("an undo into a folded item with no Unfold changed the text")
	}
	if len(said) == 0 || !strings.Contains(said[len(said)-1], "not shown") {
		t.Fatalf("the refused undo said %q", said)
	}
}
