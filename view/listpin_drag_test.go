package view

// The builder's own form of zz_pin_drag_test.go's case, read by where the
// item is in the list (the list scrolls; the item's editor, its top in
// view, does not).

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

type pinDragSnap struct {
	items []Item
	heads []int
	cards []int
}

func (s *pinDragSnap) Snapshot() SourceSnapshot { return s }
func (s *pinDragSnap) Len() int                 { return len(s.items) }
func (s *pinDragSnap) Item(i int) Item          { return s.items[i] }
func (s *pinDragSnap) PinHead(i int) (int, bool) {
	if i >= 0 && i < len(s.heads) && s.heads[i] >= 0 {
		return s.heads[i], true
	}
	return 0, false
}
func (s *pinDragSnap) PinCard(i int) (int, bool) {
	if i >= 0 && i < len(s.cards) && s.cards[i] >= 0 {
		return s.cards[i], true
	}
	return 0, false
}

// Dragging a selection up onto the pinned headers (0 < y <= pinBottom) must
// autoscroll upward to uncover lines under the pins, matching Editor.edgeDir
// on the sticky band in a file tab.
func TestPinDragOntoPinsScrollsUp(t *testing.T) {
	doc := NewDocument(strings.Repeat("line of code in review\n", 20), buffer.Options{})
	snap := &pinDragSnap{
		items: []Item{
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func A"}}}},
			{ID: 3, Card: 2, Kind: TextWindow, EstLines: 20, Text: &TextItem{Doc: doc}},
		},
		heads: []int{0, 0, 0},
		cards: []int{-1, 1, 1},
	}
	l := NewList(snap, port.FontSpec{Family: "mono", Size: 12})
	defer l.Close()
	h := &nopHost{}
	now := time.Unix(1000, 0)
	frame := func() {
		for range 4 {
			h.invalidations = 0
			l.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 600, Y: 300}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
			if h.invalidations == 0 {
				break
			}
		}
	}
	l.Event(h, port.FocusEvent{Focused: true})
	frame()

	l.ScrollToItem(3)
	frame()
	ed := l.EditorOf(3)
	// Scroll down 4 lines so lines 0..3 are covered under the pins.
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: 4 * ed.lineH}})
	frame()
	frame()
	pinBot := l.pinBottom()
	if pinBot <= 0 {
		t.Fatal("premise: pins should be painted")
	}
	before, _ := l.ItemRect(3)

	// Press below the pin, then drag onto the pin (y = pinBot/2 > 0).
	start := port.Point{X: ed.textLeft() + 20, Y: pinBot + 30}
	onPin := port.Point{X: ed.textLeft() + 20, Y: pinBot / 2}
	l.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: start, Clicks: 1, Button: port.ButtonPrimary})
	l.Event(h, port.PointerEvent{Kind: port.PointerDrag, Pos: onPin})
	for range 5 {
		now = now.Add(50 * time.Millisecond)
		frame()
	}
	l.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: onPin, Button: port.ButtonPrimary})

	after, _ := l.ItemRect(3) // the item's top is in view: its editor is not scrolled, the list is
	if after.Min.Y <= before.Min.Y+0.5 {
		t.Errorf("holding a drag on the pins (y=%v, their foot %v) did not scroll the list up: the item's top %v -> %v", onPin.Y, pinBot, before.Min.Y, after.Min.Y)
	}
}
