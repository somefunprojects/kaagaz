package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// SMALL (pinHeaderSkipped bottom clip): pinHeaderSkipped only checks
// hd.y < l.size.Y rather than whether the candidate row below the header has a
// whole row in view. It can skip a wholly visible HeadFile to a HeadItem whose
// visible slice is only blank ItemGap (0px of the header row visible), or skip a
// wholly visible HeadItem to a TextWindow sliver clipped at the bottom edge.
func TestZZP8RRBottomClippedBodySkipsHeader(t *testing.T) {
	wrapDoc := NewDocument("added line\n", buffer.Options{})
	t.Cleanup(wrapDoc.Close)
	bodyDoc := NewDocument("one short body line\n", buffer.Options{})
	t.Cleanup(bodyDoc.Close)

	makeBottomSnap := func() *caretPinSnap {
		return &caretPinSnap{
			items: []Item{
				headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
				{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func A"}}}},
				{ID: 3, Card: 2, Kind: TextWindow, EstLines: 1, Text: &TextItem{
					Doc:    wrapDoc,
					Window: func(*buffer.Snapshot) (Window, bool) { return Window{First: 0, Last: 0}, true },
				}},
				headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "b.go"}),
				{ID: 11, Card: 11, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func B"}}}},
				{ID: 12, Card: 11, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: bodyDoc}},
			},
			heads: []int{0, 0, 0, 3, 3, 3},
			cards: []int{-1, 1, 1, -1, 4, 4},
		}
	}

	t.Run("gap-only-headitem-at-bottom", func(t *testing.T) {
		l := NewList(makeBottomSnap(), port.FontSpec{Family: "mono", Size: 12})
		l.Boxes = func(id ItemID, _ *TextItem) func(*buffer.Snapshot, float32) []Box {
			if id != 3 {
				return nil
			}
			return func(*buffer.Snapshot, float32) []Box {
				return []Box{{Key: "b", At: 0, Height: 60}}
			}
		}
		defer l.Close()
		h := &nopHost{}
		frame := func(H float32) {
			for range 4 {
				h.invalidations = 0
				l.Frame(h, port.FrameInfo{Size: port.Point{X: 220, Y: H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
				if h.invalidations == 0 {
					break
				}
			}
		}
		frame(140)
		l.ScrollToItem(3)
		frame(140)
		r3, ok := l.ItemRect(3)
		if !ok {
			t.Fatal("premise: item 3 not visible")
		}
		l.Event(h, port.ScrollEvent{Delta: port.Point{Y: r3.Max.Y - 105}})
		frame(140)

		r10, ok10 := l.ItemRect(10)
		r11, ok11 := l.ItemRect(11)
		if !ok10 || r10.Min.Y < l.pinBottom() || r10.Max.Y > 140 || !ok11 || r11.Min.Y+float32(l.Style.ItemGap) < 140 {
			t.Fatalf("premise: geometry did not align: pinBot=%v r10=%v (%v) r11=%v (%v)", l.pinBottom(), r10, ok10, r11, ok11)
		}
		if rr, rok := l.ReaderRow(); !rok || rr != 10 {
			t.Errorf("ReaderRow = %v (%v), want wholly visible HeadFile 10 when HeadItem 11 has 0px of its row in view (r11=%v, gap=%v, H=140)",
				rr, rok, r11, l.Style.ItemGap)
		}
	})

	t.Run("sliver-text-at-bottom", func(t *testing.T) {
		l := NewList(makeBottomSnap(), port.FontSpec{Family: "mono", Size: 12})
		l.Boxes = func(id ItemID, _ *TextItem) func(*buffer.Snapshot, float32) []Box {
			if id != 3 {
				return nil
			}
			return func(*buffer.Snapshot, float32) []Box {
				return []Box{{Key: "b", At: 0, Height: 144}}
			}
		}
		defer l.Close()
		h := &nopHost{}
		frame := func(H float32) {
			for range 4 {
				h.invalidations = 0
				l.Frame(h, port.FrameInfo{Size: port.Point{X: 160, Y: H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
				if h.invalidations == 0 {
					break
				}
			}
		}
		H := float32(270)
		frame(H)
		l.ScrollToItem(3)
		frame(H)
		r3, ok := l.ItemRect(3)
		if !ok {
			t.Fatal("premise: item 3 not visible")
		}
		l.Event(h, port.ScrollEvent{Delta: port.Point{Y: r3.Max.Y - (H - 63)}})
		frame(H)
		r11, ok11 := l.ItemRect(11)
		r12, ok12 := l.ItemRect(12)
		if !ok11 || r11.Min.Y < l.pinBottom() || r11.Max.Y > H || !ok12 || r12.Min.Y >= H || r12.Max.Y <= H {
			t.Fatalf("premise: geometry did not align: pinBot=%v r11=%v (%v) r12=%v (%v)", l.pinBottom(), r11, ok11, r12, ok12)
		}
		if rr, rok := l.ReaderRow(); !rok || rr != 11 {
			t.Errorf("ReaderRow = %v (%v), want wholly visible HeadItem 11 when TextWindow 12 is cut at bottom (r12=%v, H=%v)",
				rr, rok, r12, H)
		}
	})
}
