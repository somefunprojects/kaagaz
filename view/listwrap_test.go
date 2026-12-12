package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// An item whose wrapped lines are never painted comes to its laid out
// height within ceil(lines/listWrapLines) frames, and the lane says it is
// settling till then (loop-demo 11-draft: the height was a function of
// which lines some frame had painted).
func TestListWrapsOffScreenLinesConverge(t *testing.T) {
	const lines = 300
	long := strings.Repeat("word ", 40) // 200 chars: several rows at 400 px
	doc := NewDocument(strings.Repeat(long+"\n", lines), buffer.Options{})
	items := []Item{
		{ID: 1, Kind: TextWindow, EstLines: lines, Text: &TextItem{Doc: doc}},
		{ID: 2, Kind: TextWindow, EstLines: 1, Text: &TextItem{Doc: NewDocument("tail\n", buffer.Options{})}},
	}
	l := NewList(&lazyPerfSource{items: items}, port.FontSpec{Size: 13})
	l.Wrap = true
	h := &nopHost{}
	sh := fakeShaper{W: 8}
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	size := port.Point{X: 400, Y: 200}
	frame := func() { l.Frame(h, port.FrameInfo{Now: now, Size: size, Scale: 1}, &recCanvas{}, sh) }
	frame()
	ed := l.EditorOf(1)
	if ed == nil {
		t.Fatal("the first item has no editor after a frame")
	}
	n := 0
	for ; l.LaneSettling(); n++ {
		if n > lines/listWrapLines+8 {
			t.Fatalf("still settling after %d frames (bound %d)", n, lines/listWrapLines+8)
		}
		frame()
	}
	got := l.heights.prefix(1)
	// every line laid out by hand: the height a frame that painted them all would see
	for i := range ed.text.LineCount() {
		ed.ln(i)
	}
	frame()
	if want := l.heights.prefix(1); got != want {
		t.Fatalf("settled at %v, laid out the height is %v", got.Px(), want.Px())
	}
	if est := ToUnits(float64(lines) * float64(l.lineH)); got <= est {
		t.Fatalf("height %v is not past one row a line (%v): the lines were not laid out", got.Px(), est.Px())
	}
	t.Logf("settled in %d frames at %.0f px", n, got.Px())
}
