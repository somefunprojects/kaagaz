package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

type readerPinSrc struct {
	snap *caretPinSnap
}

func (s *readerPinSrc) Snapshot() SourceSnapshot { return s.snap }

// ScrollToItem to a one-line item under pinning headers must report that
// item's row as ReaderRow (never its file head or card head), and a reload
// (new snapshot with rows inserted above) must keep that item in place.
func TestPinReaderRowSkipsPinningHeaders(t *testing.T) {
	docOne := NewDocument("one-line item", buffer.Options{})
	t.Cleanup(docOne.Close)
	docTall := NewDocument(strings.Repeat("tall item line\n", 15), buffer.Options{})
	t.Cleanup(docTall.Close)
	docOne2 := NewDocument("second one-line item", buffer.Options{})
	t.Cleanup(docOne2.Close)
	docFolded := NewDocument("folded body\n", buffer.Options{})
	t.Cleanup(docFolded.Close)
	docTail := NewDocument(strings.Repeat("tail item line\n", 20), buffer.Options{})
	t.Cleanup(docTail.Close)

	makeSnap := func(prepend []Item) *caretPinSnap {
		off := len(prepend)
		base := []Item{
			// File A (open): 1-line first item, tall second item, 1-line third item.
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func One"}}}},
			{ID: 3, Card: 2, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: docOne}},
			{ID: 4, Card: 4, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func Tall"}}}},
			{ID: 5, Card: 4, Kind: TextWindow, EstLines: 15, Text: &TextItem{Doc: docTall}},
			{ID: 6, Card: 6, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func Two"}}}},
			{ID: 7, Card: 6, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: docOne2}},
			// File B (folded file): PinHead is false, Head.Folded is true.
			{ID: 8, Kind: Header, Head: &HeadRow{Kind: HeadFile, Folded: true, Cells: []HeadCell{{Role: CellPath, Text: "b.go"}}}},
			// File C (open): first item is folded, second item is tall.
			headItem(9, HeadFile, HeadCell{Role: CellPath, Text: "c.go"}),
			{ID: 10, Card: 10, Kind: Header, Head: &HeadRow{Kind: HeadItem, Folded: true, Cells: []HeadCell{{Role: CellPlace, Text: "func Folded"}}}},
			{ID: 11, Card: 10, Folded: true, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: docFolded}},
			{ID: 12, Card: 12, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func Tail"}}}},
			{ID: 13, Card: 12, Kind: TextWindow, EstLines: 20, Text: &TextItem{Doc: docTail}},
		}
		items := make([]Item, 0, off+len(base))
		heads := make([]int, 0, off+len(base))
		cards := make([]int, 0, off+len(base))
		for range prepend {
			heads = append(heads, -1)
			cards = append(cards, -1)
		}
		items = append(items, prepend...)
		items = append(items, base...)
		baseHeads := []int{0, 0, 0, 0, 0, 0, 0, -1, 8, 8, 8, 8, 8}
		baseCards := []int{-1, 1, 1, 3, 3, 5, 5, -1, -1, 9, 9, 11, 11}
		for k := range base {
			if baseHeads[k] >= 0 {
				heads = append(heads, off+baseHeads[k])
			} else {
				heads = append(heads, -1)
			}
			if baseCards[k] >= 0 {
				cards = append(cards, off+baseCards[k])
			} else {
				cards = append(cards, -1)
			}
		}
		return &caretPinSnap{items: items, heads: heads, cards: cards}
	}

	src := &readerPinSrc{snap: makeSnap(nil)}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	defer l.Close()
	h := &nopHost{}
	frame := func() {
		for range 4 {
			h.invalidations = 0
			l.Frame(h, port.FrameInfo{Size: port.Point{X: 600, Y: 400}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
			if h.invalidations == 0 {
				break
			}
		}
	}
	frame()

	// 1. ScrollToItem to a 1-line first item of File A: real HeadFile sits at
	// y=0, HeadItem below it, 1-line TextWindow (ID 3) below that.
	l.ScrollToItem(3)
	frame()
	if rr, ok := l.ReaderRow(); !ok || rr != 3 {
		t.Fatalf("after ScrollToItem(3) (first 1-line item): ReaderRow = %v (%v), want 3", rr, ok)
	}
	r3Before, ok := l.ItemRect(3)
	if !ok {
		t.Fatal("premise: item 3 not painted")
	}

	// Reload with new rows inserted above File A: item 3 stays at its y.
	extraDoc := NewDocument(strings.Repeat("inserted above\n", 10), buffer.Options{})
	t.Cleanup(extraDoc.Close)
	src.snap = makeSnap([]Item{
		headItem(100, HeadFile, HeadCell{Role: CellPath, Text: "0.go"}),
		{ID: 101, Kind: TextWindow, EstLines: 10, Text: &TextItem{Doc: extraDoc}},
	})
	frame()
	r3After, ok := l.ItemRect(3)
	if !ok || r3After.Min.Y != r3Before.Min.Y {
		t.Errorf("after reload with rows added above: item 3 moved %v -> %v (ok=%v)", r3Before, r3After, ok)
	}
	if rr, ok := l.ReaderRow(); !ok || rr != 3 {
		t.Errorf("after reload: ReaderRow = %v (%v), want 3", rr, ok)
	}

	// 2. ScrollToItem to a 1-line later item of File A (ID 7): HeadFile (1) is
	// pinned, HeadItem (6) sits at the file pin's foot, TextWindow (7) below it.
	l.ScrollToItem(7)
	frame()
	if pid, _, pinned := l.PinnedHead(); !pinned || pid != 1 {
		t.Fatalf("premise: expected file head 1 pinned, got %v (%v)", pid, pinned)
	}
	if rr, ok := l.ReaderRow(); !ok || rr != 7 {
		t.Fatalf("after ScrollToItem(7) (later 1-line item under pin): ReaderRow = %v (%v), want 7", rr, ok)
	}

	// Pointer resting on the pinned file header must not pick a row hidden
	// under the pin or the file head itself.
	_, pr, _ := l.PinnedHead()
	l.Event(h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: 100, Y: pr.Min.Y + pr.Dy()/2}})
	frame()
	if rr, ok := l.ReaderRow(); !ok || rr != 7 {
		t.Errorf("with pointer on pinned head: ReaderRow = %v (%v), want 7", rr, ok)
	}
	l.PointerGone(h)

	// 3. Folded file's head (ID 8) never pins and is never skipped.
	l.ScrollToItem(8)
	frame()
	if rr, ok := l.ReaderRow(); !ok || rr != 8 {
		t.Errorf("folded file head at top: ReaderRow = %v (%v), want 8", rr, ok)
	}

	// 4. Folded item's heading (ID 10) inside open File C: skips File C's
	// HeadFile (9), stops at folded HeadItem (10).
	l.ScrollToItem(10)
	frame()
	if rr, ok := l.ReaderRow(); !ok || rr != 10 {
		t.Errorf("folded item head under file head: ReaderRow = %v (%v), want 10", rr, ok)
	}

	// 5. Loading TextWindow (v.text == false) below open HeadFile + HeadItem
	// is still selected over its headers.
	loadingDoc := NewDocument("loading line", buffer.Options{})
	t.Cleanup(loadingDoc.Close)
	src.snap = &caretPinSnap{
		items: []Item{
			headItem(20, HeadFile, HeadCell{Role: CellPath, Text: "load.go"}),
			{ID: 21, Card: 21, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func Load"}}}},
			{ID: 22, Card: 21, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: loadingDoc, Loading: func(*buffer.Snapshot, int, int) bool { return true }}},
		},
		heads: []int{0, 0, 0},
		cards: []int{-1, 1, 1},
	}
	l.ScrollToItem(22)
	frame()
	if rr, ok := l.ReaderRow(); !ok || rr != 22 {
		t.Errorf("loading 1-line item under headers: ReaderRow = %v (%v), want 22", rr, ok)
	}

	// 6. When a reload drops the file head (item reverted to a ghost) while
	// inserting rows above, changeHold falls back to the pin-aware reader row
	// and keeps the ghost excerpt at its painted y.
	l.ScrollToItem(3)
	src.snap = makeSnap([]Item{
		headItem(100, HeadFile, HeadCell{Role: CellPath, Text: "0.go"}),
		{ID: 101, Kind: TextWindow, EstLines: 10, Text: &TextItem{Doc: extraDoc}},
	})
	frame()
	rGhostBefore, ok := l.ItemRect(3)
	if !ok {
		t.Fatal("premise: item 3 not painted before ghost reload")
	}
	src.snap = &caretPinSnap{
		items: []Item{
			headItem(100, HeadFile, HeadCell{Role: CellPath, Text: "0.go"}),
			{ID: 101, Kind: TextWindow, EstLines: 10, Text: &TextItem{Doc: extraDoc}},
			headItem(102, HeadFile, HeadCell{Role: CellPath, Text: "0b.go"}),
			{ID: 103, Kind: TextWindow, EstLines: 10, Text: &TextItem{Doc: extraDoc}},
			// File A's HeadFile (1) is gone; only ghost HeadItem (2) + TextWindow (3) remain.
			{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func One"}}}},
			{ID: 3, Card: 2, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: docOne}},
			{ID: 12, Card: 12, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func Tail"}}}},
			{ID: 13, Card: 12, Kind: TextWindow, EstLines: 20, Text: &TextItem{Doc: docTail}},
		},
		heads: []int{-1, -1, -1, -1, -1, -1, -1, -1},
		cards: []int{-1, -1, -1, -1, 4, 4, 6, 6},
	}
	frame()
	if rGhostAfter, ok := l.ItemRect(3); !ok || rGhostAfter.Min.Y != rGhostBefore.Min.Y {
		t.Errorf("ghost reload with HeadFile dropped moved item 3 from %v to %v (ok=%v)", rGhostBefore, rGhostAfter, ok)
	}

	// 7. Pointer resting on a gone HeadFile (below pinBottom) must still fall
	// back along the skipped-header chain in changeHold rather than holding the
	// gone pointer header.
	src.snap = makeSnap([]Item{
		headItem(100, HeadFile, HeadCell{Role: CellPath, Text: "0.go"}),
		{ID: 101, Kind: TextWindow, EstLines: 10, Text: &TextItem{Doc: extraDoc}},
	})
	l.ScrollToItem(3)
	frame()
	r1Before, ok := l.ItemRect(1)
	if !ok {
		t.Fatal("premise: file head 1 not painted")
	}
	r3PtrBefore, ok := l.ItemRect(3)
	if !ok {
		t.Fatal("premise: item 3 not painted before pointer-on-gone-head reload")
	}
	l.Event(h, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: 50, Y: r1Before.Min.Y + r1Before.Dy()/2}})
	frame()
	src.snap = &caretPinSnap{
		items: []Item{
			headItem(100, HeadFile, HeadCell{Role: CellPath, Text: "0.go"}),
			{ID: 101, Kind: TextWindow, EstLines: 10, Text: &TextItem{Doc: extraDoc}},
			headItem(102, HeadFile, HeadCell{Role: CellPath, Text: "0b.go"}),
			{ID: 103, Kind: TextWindow, EstLines: 10, Text: &TextItem{Doc: extraDoc}},
			{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func One"}}}},
			{ID: 3, Card: 2, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: docOne}},
			{ID: 12, Card: 12, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func Tail"}}}},
			{ID: 13, Card: 12, Kind: TextWindow, EstLines: 20, Text: &TextItem{Doc: docTail}},
		},
		heads: []int{-1, -1, -1, -1, -1, -1, -1, -1},
		cards: []int{-1, -1, -1, -1, 4, 4, 6, 6},
	}
	frame()
	l.PointerGone(h)
	if r3PtrAfter, ok := l.ItemRect(3); !ok || r3PtrAfter.Min.Y != r3PtrBefore.Min.Y {
		t.Errorf("pointer on gone HeadFile moved surviving item 3 from %v to %v (ok=%v)", r3PtrBefore, r3PtrAfter, ok)
	}

	// 8. Calling ReaderRow after take() replaced snap (before the next Frame
	// rebuilds l.vis) must never panic even when old rows are gone.
	src.snap = &caretPinSnap{
		items: []Item{headItem(30, HeadFile, HeadCell{Role: CellPath, Text: "gone.go"})},
		heads: []int{0},
		cards: []int{-1},
	}
	l.take()
	_, _ = l.ReaderRow()
}
