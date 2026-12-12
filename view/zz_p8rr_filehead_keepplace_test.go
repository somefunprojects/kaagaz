package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// SMALL (keep-place jumps when scrolled to a file head on purpose):
// holdRow unconditionally skips HeadFile when its body is visible below, even
// when the reader scrolled directly to HeadFile (ScrollToItem(fileHead)).
// Shrinking the theme font drops HeadFile below y=0 (pulling the previous file
// into view), reloading with a new item at the top of that file pushes
// HeadFile off-screen above y=0, and folding the file via FoldFiles-style item
// removal while rows grow above loses the held body item and jumps HeadFile.
func TestZZP8RRScrollToFileHeadKeepPlace(t *testing.T) {
	docA := NewDocument(strings.Repeat("file a line\n", 15), buffer.Options{})
	t.Cleanup(docA.Close)
	docB1 := NewDocument("file b item 1\n", buffer.Options{})
	t.Cleanup(docB1.Close)
	docB0 := NewDocument(strings.Repeat("file b inserted item 0\n", 5), buffer.Options{})
	t.Cleanup(docB0.Close)

	makeSnap := func(withB0 bool, foldB bool) *caretPinSnap {
		items := []Item{
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func A"}}}},
			{ID: 3, Card: 2, Kind: TextWindow, EstLines: 15, Text: &TextItem{Doc: docA}},
		}
		heads := []int{0, 0, 0}
		cards := []int{-1, 1, 1}
		bStart := len(items)
		if foldB {
			items = append(items, Item{ID: 10, Kind: Header, Head: &HeadRow{Kind: HeadFile, Folded: true, Cells: []HeadCell{{Role: CellPath, Text: "b.go"}}}})
			heads = append(heads, -1)
			cards = append(cards, -1)
			return &caretPinSnap{items: items, heads: heads, cards: cards}
		}
		items = append(items, headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "b.go"}))
		heads = append(heads, bStart)
		cards = append(cards, -1)
		if withB0 {
			cIdx := len(items)
			items = append(items,
				Item{ID: 20, Card: 20, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func B0"}}}},
				Item{ID: 21, Card: 20, Kind: TextWindow, EstLines: 5, Text: &TextItem{Doc: docB0}},
			)
			heads = append(heads, bStart, bStart)
			cards = append(cards, cIdx, cIdx)
		}
		cIdx := len(items)
		items = append(items,
			Item{ID: 11, Card: 11, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func B1"}}}},
			Item{ID: 12, Card: 11, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: docB1}},
		)
		heads = append(heads, bStart, bStart)
		cards = append(cards, cIdx, cIdx)
		return &caretPinSnap{items: items, heads: heads, cards: cards}
	}

	t.Run("theme-shrink-after-ScrollToItem-fileHead", func(t *testing.T) {
		src := &readerPinSrc{snap: makeSnap(false, false)}
		l := NewList(src, port.FontSpec{Family: "mono", Size: 14})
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
		l.ScrollToItem(10)
		frame()
		before, ok := l.ItemRect(10)
		if !ok || before.Min.Y != 0 {
			t.Fatalf("premise: file head 10 at %v (ok=%v), want Min.Y=0", before, ok)
		}
		th := DefaultTheme(true)
		th.Code = port.FontSpec{Family: "mono", Size: 9}
		th.Interface = port.FontSpec{Family: "ui", Size: 9}
		l.SetTheme(th)
		frame()
		after, ok := l.ItemRect(10)
		if !ok || after.Min.Y != 0 {
			t.Errorf("SetTheme shrink moved intentionally top-aligned file head 10 from y=%v to y=%v (ok=%v); file above jumped into view", before.Min.Y, after.Min.Y, ok)
		}
	})

	t.Run("reload-inserts-at-top-of-file-after-ScrollToItem-fileHead", func(t *testing.T) {
		src := &readerPinSrc{snap: makeSnap(false, false)}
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
		l.ScrollToItem(10)
		frame()
		before, ok := l.ItemRect(10)
		if !ok || before.Min.Y != 0 {
			t.Fatalf("premise: file head 10 at %v (ok=%v), want Min.Y=0", before, ok)
		}
		src.snap = makeSnap(true, false)
		frame()
		after, ok := l.ItemRect(10)
		if !ok || after.Min.Y != 0 {
			t.Errorf("reload inserting item B0 pushed intentionally top-aligned file head 10 from y=0 to %v (ok=%v)", after, ok)
		}
	})

	t.Run("fold-file-with-growth-above", func(t *testing.T) {
		src := &readerPinSrc{snap: makeSnap(false, false)}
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
		l.ScrollToItem(10)
		frame()
		l.Event(h, port.ScrollEvent{Delta: port.Point{Y: -15}})
		frame()
		before, ok := l.ItemRect(10)
		if !ok || before.Min.Y <= 0 {
			t.Fatalf("premise: file head 10 at %v (ok=%v), want Min.Y>0", before, ok)
		}
		bs := docA.Buf.Snapshot()
		cs, err := change.New(bs.Text().Len(), change.Replace{Start: 0, End: 0, Text: strings.Repeat("inserted in A\n", 5)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := docA.Buf.Apply(buffer.Tx{Actor: Agent, Base: bs.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		src.snap = makeSnap(false, true)
		frame()
		after, ok := l.ItemRect(10)
		if !ok || after.Min.Y != before.Min.Y {
			t.Errorf("folding file B with growth in file A moved file head 10 from y=%v to y=%v (ok=%v)", before.Min.Y, after.Min.Y, ok)
		}
	})
}
