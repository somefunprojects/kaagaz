package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// fold sets Folded on the items with the given ids and hands the List a new
// snapshot.
func (x *listHarness) fold(on bool, ids ...ItemID) {
	items := append([]Item(nil), x.src.snap.items...)
	for i := range items {
		for _, id := range ids {
			if items[i].ID == id {
				items[i].Folded = on
			}
		}
	}
	x.src.snap = &listSnap{items: items}
	x.frame()
}

// A folded item has no rows: no frame paints it, so PaintedItems never
// reports it, whatever the frames paint around it (RISK row 9: a fold is not
// reading). Unfolded, it is painted again.
func TestListFoldedItemIsNeverPainted(t *testing.T) {
	x, _, _ := twoFileList(t)
	x.fold(true, 11)
	for i := 0; i < 5; i++ {
		x.frame()
		for _, p := range x.l.PaintedItems() {
			if p.ID == 11 {
				t.Fatalf("frame %d reports folded item 11 as painted: %+v", i, p)
			}
		}
		if x.l.EditorOf(11) != nil {
			t.Fatal("a folded item has an editor")
		}
	}
	got := strings.Join(x.l.Dump(), "\n")
	if strings.Contains(got, "alpha") || strings.Contains(got, "old ten") {
		t.Fatalf("the folded excerpt is shown:\n%s", got)
	}
	if !strings.Contains(got, "item: (open) func A") || !strings.Contains(got, "beta 5") {
		t.Fatalf("the head or the next item is gone:\n%s", got)
	}
	x.fold(false, 11)
	seen := false
	for _, p := range x.l.PaintedItems() {
		seen = seen || p.ID == 11 // a text item is listed once its editor painted
	}
	if !seen {
		t.Fatal("unfolded, the item is not painted")
	}
}

// The caret leaves an item that folds: to the nearest text below, else
// above; never into a folded one.
func TestListCaretLeavesAFoldedItem(t *testing.T) {
	x, _, _ := twoFileList(t)
	x.l.FocusItem(x.h, 11)
	if id, _ := x.l.Focused(); id != 11 {
		t.Fatalf("focus %d", id)
	}
	x.fold(true, 11)
	if id, ed := x.l.Focused(); id != 21 || ed == nil {
		t.Fatalf("after the fold the caret is in item %d, want 21", id)
	}
	x.fold(true, 21)
	if id, _ := x.l.Focused(); id != 0 {
		t.Fatalf("with every text folded the caret is in item %d", id)
	}
	x.key(port.KeyDown, 0)
	if id, _ := x.l.Focused(); id != 0 {
		t.Fatalf("an arrow put the caret in folded item %d", id)
	}
}

// A view scrolled to the end stays on what is painted when the last items
// fold: never past the end, never blank.
func TestListFoldAtTheEndKeepsRowsInView(t *testing.T) {
	x, _, _ := twoFileList(t)
	x.H = 60
	x.l.ScrollToItem(21)
	x.frame()
	x.fold(true, 21)
	if len(x.l.Dump()) == 0 {
		t.Fatal("folding the last item left the view blank")
	}
	for _, p := range x.l.PaintedItems() {
		if p.ID == 21 {
			t.Fatal("folded item painted")
		}
	}
}
