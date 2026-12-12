package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/decor"
)

type gutterPinSnap struct {
	items []Item
	heads []int
	cards []int
}

func (s *gutterPinSnap) Snapshot() SourceSnapshot { return s }
func (s *gutterPinSnap) Len() int                 { return len(s.items) }
func (s *gutterPinSnap) Item(i int) Item          { return s.items[i] }
func (s *gutterPinSnap) PinHead(i int) (int, bool) {
	if i >= 0 && i < len(s.heads) && s.heads[i] >= 0 {
		return s.heads[i], true
	}
	return 0, false
}
func (s *gutterPinSnap) PinCard(i int) (int, bool) {
	if i >= 0 && i < len(s.cards) && s.cards[i] >= 0 {
		return s.cards[i], true
	}
	return 0, false
}

// A selection's comment "+" button and a gutter mark on a line partially
// covered by the pinned header must never report a hit point under the pin,
// where a click hits the pin instead of the comment control.
func TestZZPinCommentButtonAndMarkNotUnderPin(t *testing.T) {
	doc := NewDocument(strings.Repeat("alpha beta gamma delta epsilon zeta eta theta\n", 12), buffer.Options{})
	it := Item{
		ID: 3, Card: 2, Kind: TextWindow, EstLines: 12,
		Text: &TextItem{Doc: doc},
	}
	snap := &gutterPinSnap{
		items: []Item{
			headItem(1, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}),
			{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Cells: []HeadCell{{Role: CellPlace, Text: "func A"}}}},
			it,
		},
		heads: []int{0, 0, 0},
		cards: []int{-1, 1, 1},
	}
	l := NewList(snap, port.FontSpec{Family: "mono", Size: 12})
	defer l.Close()
	l.Wrap = true
	commented := false
	l.OnComment = func(ItemID, *TextItem) CommentHandler {
		return func(_ port.Host, _ TextView, _, _ int) { commented = true }
	}
	markClicked := false
	l.OnGutter = func(_ port.Host, _ ItemID, _ *Editor, _ int, mark string) bool {
		if mark == "c1" {
			markClicked = true
			return true
		}
		return false
	}
	l.Marks = func(ItemID, *TextItem) func(*buffer.Snapshot, int, int) []decor.Mark {
		return func(s *buffer.Snapshot, _, _ int) []decor.Mark {
			return []decor.Mark{{From: 0, To: 5, ID: "c1", Shape: decor.MarkRing, Color: port.Color(0xff0000ff)}}
		}
	}

	h := &nopHost{}
	l.Event(h, port.FocusEvent{Focused: true})
	frame := func() {
		for range 4 {
			h.invalidations = 0
			l.Frame(h, port.FrameInfo{Size: port.Point{X: 220, Y: 400}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
			if h.invalidations == 0 {
				break
			}
		}
	}
	frame()

	// Scroll into item 3 so its wrapped line 0 has row 0 under the pins and
	// row 1 visible below the pins, with a selection on line 0.
	ed := l.EditorOf(3)
	ed.setSel(0, selection.Range{Anchor: 0, Head: 10})
	l.ScrollToItem(3)
	frame()
	// Scroll down past line 0's row 0 so row 0 is under the pins and row 1 is visible.
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: ed.lineH}})
	frame()
	frame()
	pinBot := l.pinBottom()
	if pinBot <= 0 {
		t.Fatal("premise: pins should be painted")
	}

	// 1. CommentButton must not report a point under the pin.
	if _, _, at, _, ok := l.CommentButton(); ok && at.Y < pinBot {
		l.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1, Button: port.ButtonPrimary})
		l.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: at, Button: port.ButtonPrimary})
		t.Errorf("List.CommentButton() reported at=%v under pinBottom=%v (click commented=%v)", at, pinBot, commented)
	}

	// 2. Scroll so line 0 is more than half covered by the pin (top + rowH/2 < pinBot, bottom > pinBot).
	l.ScrollToItem(3)
	frame()
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: ed.lineH * 0.75}})
	frame()
	frame()
	pinBot = l.pinBottom()
	if at, ok := l.MarkPoint("c1"); ok && at.Y < pinBot {
		l.Event(h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1, Button: port.ButtonPrimary})
		l.Event(h, port.PointerEvent{Kind: port.PointerRelease, Pos: at, Button: port.ButtonPrimary})
		t.Errorf("List.MarkPoint(\"c1\") reported at=%v under pinBottom=%v (click markClicked=%v)", at, pinBot, markClicked)
	}
}
