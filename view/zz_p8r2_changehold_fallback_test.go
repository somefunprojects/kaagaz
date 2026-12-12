package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// SMALL (changeHold fallback misses surviving HeadItem when both HeadFile and
// TextWindow leave the snapshot, e.g. a deleted-file copy excerpt reverted to
// a header-only ghost):
// holdRow() returns HeadFile (10, gone), then changeHold tries holdRowSkip(true)
// which skips both HeadFile (10) and HeadItem (11) to TextWindow (12, also gone).
// Because hasItem(now, 12) is false, changeHold returns the gone HeadFile (10),
// applyHold holds nothing, and growth above pushes surviving HeadItem (11) away.
func TestZZP8R2ChangeHoldFallbackMissesSurvivingHeadItem(t *testing.T) {
	docA := NewDocument(strings.Repeat("file a line\n", 15), buffer.Options{})
	t.Cleanup(docA.Close)
	docB := NewDocument("deleted copy line\n", buffer.Options{})
	t.Cleanup(docB.Close)

	src := &readerPinSrc{
		snap: &caretPinSnap{
			items: []Item{
				headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
				{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func A"}}}},
				{ID: 3, Card: 2, Kind: TextWindow, EstLines: 15, Text: &TextItem{Doc: docA}},
				headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "b.go"}),
				{ID: 11, Card: 11, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "b.go deleted"}}}},
				{ID: 12, Card: 11, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: docB}},
			},
			heads: []int{0, 0, 0, 3, 3, 3},
			cards: []int{-1, 1, 1, -1, 4, 4},
		},
	}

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

	// Scroll so a.go's tail is partially visible above HeadFile(10), making
	// a.go's TextWindow (3) the anchor while HeadFile(10) is the first whole row.
	l.ScrollToItem(10)
	frame()
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: -15}})
	frame()

	r10, ok10 := l.ItemRect(10)
	r11Before, ok11 := l.ItemRect(11)
	if !ok10 || r10.Min.Y <= 0 || !ok11 {
		t.Fatalf("premise: r10=%v (%v) r11=%v (%v), want r10.Min.Y>0 and r11 visible", r10, ok10, r11Before, ok11)
	}
	if rr, ok := l.ReaderRow(); !ok || rr != 12 {
		t.Fatalf("premise: ReaderRow = %v (%v), want 12", rr, ok)
	}

	// Grow a.go above and replace b.go with a header-only ghost (HeadFile 10 and
	// copy TextWindow 12 are gone; HeadItem 11 survives).
	bs := docA.Buf.Snapshot()
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: strings.Repeat("inserted in a\n", 10)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := docA.Buf.Apply(buffer.Tx{Actor: Agent, Base: bs.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	src.snap = &caretPinSnap{
		items: []Item{
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func A"}}}},
			{ID: 3, Card: 2, Kind: TextWindow, EstLines: 25, Text: &TextItem{Doc: docA}},
			{ID: 11, Card: 11, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "b.go deleted"}, {Role: CellSuspicion, Text: "reverted, removed from review since last viewed"}}}},
		},
		heads: []int{0, 0, 0, -1},
		cards: []int{-1, 1, 1, 3},
	}
	frame()

	r11After, ok := l.ItemRect(11)
	if !ok || r11After.Min.Y != r11Before.Min.Y {
		t.Fatalf("SMALL: surviving ghost HeadItem 11 moved from y=%v to y=%v (ok=%v) when HeadFile 10 and copy TextWindow 12 left",
			r11Before.Min.Y, r11After.Min.Y, ok)
	}
}
