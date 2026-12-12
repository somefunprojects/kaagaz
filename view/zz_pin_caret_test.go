package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

type caretPinSnap struct {
	items []Item
	heads []int
	cards []int
}

func (s *caretPinSnap) Snapshot() SourceSnapshot { return s }
func (s *caretPinSnap) Len() int                 { return len(s.items) }
func (s *caretPinSnap) Item(i int) Item          { return s.items[i] }
func (s *caretPinSnap) PinHead(i int) (int, bool) {
	if i >= 0 && i < len(s.heads) && s.heads[i] >= 0 {
		return s.heads[i], true
	}
	return 0, false
}
func (s *caretPinSnap) PinCard(i int) (int, bool) {
	if i >= 0 && i < len(s.cards) && s.cards[i] >= 0 {
		return s.cards[i], true
	}
	return 0, false
}

// Pressing an arrow key when no item has focus must not land the caret in an
// item or line hidden under the pinned headers without uncovering it.
func TestZZPinArrowKeyFromUnfocusedRespectsPin(t *testing.T) {
	doc1 := NewDocument("one-line item", buffer.Options{})
	doc2 := NewDocument(strings.Repeat("second item line\n", 15), buffer.Options{})
	snap := &caretPinSnap{
		items: []Item{
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func One"}}}},
			{ID: 3, Card: 2, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: doc1}},
			{ID: 4, Card: 4, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func Two"}}}},
			{ID: 5, Card: 4, Kind: TextWindow, EstLines: 15, Text: &TextItem{Doc: doc2}},
		},
		heads: []int{0, 0, 0, 0, 0},
		cards: []int{-1, 1, 1, 3, 3},
	}
	l := NewList(snap, port.FontSpec{Family: "mono", Size: 12})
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
	l.Event(h, port.FocusEvent{Focused: true})
	frame()

	l.ScrollToItem(4)
	frame()
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: -10}})
	frame()
	pinBot := l.pinBottom()
	r3, ok := l.ItemRect(3)
	if !ok || r3.Max.Y > pinBot {
		t.Fatalf("premise: item 3 at %v should be wholly under pinBottom=%v", r3, pinBot)
	}
	l.Unfocus(h)
	l.Event(h, port.Stroke{Key: port.KeyDown})
	frame()
	fid, fed := l.Focused()
	if fid == 3 {
		fr, _ := l.ItemRect(3)
		if fr.Min.Y < l.pinBottom()-0.5 {
			t.Errorf("KeyDown focused item 3 at %v under pinBottom=%v without uncovering it", fr, l.pinBottom())
		}
	} else if fed == nil {
		t.Errorf("KeyDown did not focus any item")
	}
}
