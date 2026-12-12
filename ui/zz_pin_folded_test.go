package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// A folded item has no body rows below its heading, so its heading must
// not pin as a card pin; and where a pinned card shows a folded item with
// a pointer cursor, clicking it must open the item rather than leaving it
// folded.
func TestZZPinFoldedItemCardAndClick(t *testing.T) {
	l, s := fcSurface(t, 30)
	defer l.Close()
	// premise: fcSurface's writes reach the tabs before the folds below; mid-merge an
	// unsure stamp counts gen/g.go changed and its fold is dropped (dropDriftedFolds)
	fcTabsCaughtUp(t, l, s, 30)
	w := l.W
	list := w.ReviewList()
	items := ffItemsOf(w, "gen/g.go")
	snap := w.ReviewComposite()
	firstItem := snap.ItemOf(items[2])
	if firstItem == nil {
		t.Fatal("premise: missing item")
	}

	// Fold item 2 (so it has no body rows) and scroll so item 2's heading
	// sits partway under the pinned file header.
	w.setFolds(true, firstItem.Content)
	s.frame()
	s.frame()
	list.ScrollToItem(items[2])
	s.frame()
	s.frame()
	list.Event(paneHost{s.h}, port.ScrollEvent{Delta: port.Point{Y: 6}})
	s.frame()
	s.frame()

	if cid, cr, ok := list.PinnedCard(); ok && cid == items[2] {
		// If it pinned as cardPin, check that UnderAt reports UnderHead and
		// clicking it actually opens the folded item (or fail because it pinned at all).
		mid := port.Point{X: cr.Dx() / 2, Y: (cr.Min.Y + cr.Max.Y) / 2}
		u := list.UnderAt(mid)
		if u.Kind != view.UnderHead || u.Item != items[2] {
			t.Fatalf("UnderAt on folded cardPin = %+v, want UnderHead(%v)", u, items[2])
		}
		if sh := w.shapeAt(screenOf(w, mid)); sh != port.CursorPointer {
			t.Fatalf("shapeAt on folded cardPin = %v, want CursorPointer", sh)
		}
		s.click(screenOf(w, mid), 1)
		s.frame()
		s.frame()
		if w.rv.code.fold[firstItem.Content] {
			t.Fatalf("clicking folded cardPin (which showed CursorPointer) left item folded")
		}
		t.Errorf("folded item %v should not have pinned as PinnedCard (%v)", items[2], cr)
	}
}
