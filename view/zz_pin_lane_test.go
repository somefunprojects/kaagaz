package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

type lanePinSnap struct {
	items []Item
	heads []int
	cards []int
}

func (s *lanePinSnap) Snapshot() SourceSnapshot { return s }
func (s *lanePinSnap) Len() int                 { return len(s.items) }
func (s *lanePinSnap) Item(i int) Item          { return s.items[i] }
func (s *lanePinSnap) PinHead(i int) (int, bool) {
	if i >= 0 && i < len(s.heads) && s.heads[i] >= 0 {
		return s.heads[i], true
	}
	return 0, false
}
func (s *lanePinSnap) PinCard(i int) (int, bool) {
	if i >= 0 && i < len(s.cards) && s.cards[i] >= 0 {
		return s.cards[i], true
	}
	return 0, false
}

// When the whole list fits (no scrollbar thumb is painted), a header keeps its
// full width (InLane returns false), including a pinned header painted over a
// text item.
func TestZZPinRightEdgeNotStolenByHiddenLane(t *testing.T) {
	doc := NewDocument("1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n", buffer.Options{})
	snap := &lanePinSnap{
		items: []Item{
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func A"}}}},
			{ID: 3, Card: 2, Kind: TextWindow, EstLines: 11, Text: &TextItem{Doc: doc}},
		},
		heads: []int{0, 0, 0},
		cards: []int{-1, 1, 1},
	}
	l := NewList(snap, port.FontSpec{Family: "mono", Size: 12})
	defer l.Close()
	h := &nopHost{}
	frame := func() {
		for range 4 {
			h.invalidations = 0
			l.Frame(h, port.FrameInfo{Size: port.Point{X: 600, Y: 500}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
			if h.invalidations == 0 {
				break
			}
		}
	}
	l.Event(h, port.FocusEvent{Focused: true})
	frame()

	// Scroll down past the file header and item header in a tall viewport (H=500)
	// where the whole list fits (no scrollbar thumb), so item 3 sits under the pins.
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: 80}})
	frame()
	frame()
	_, pr, ok := l.PinnedHead()
	if !ok {
		t.Fatal("premise: file header should be pinned")
	}
	if l.lane.grip.shown {
		t.Fatal("premise: scrollbar thumb should not be shown when list fits")
	}
	rightEdge := port.Point{X: pr.Max.X - 4, Y: pr.Max.Y / 2}
	if u := l.UnderAt(rightEdge); u.Kind != UnderHead || u.Item != 1 {
		t.Errorf("UnderAt(%v) on right edge of pinned header with no scrollbar = %+v, want UnderHead(1)", rightEdge, u)
	}
}
