package view

// Reviewer test (frame-is round), not run: no Go toolchain on the
// reviewer's machine.

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// fisSwapSource is a source whose snapshot a test replaces.
type fisSwapSource struct{ cur SourceSnapshot }

func (s *fisSwapSource) Snapshot() SourceSnapshot { return s.cur }

// A list whose items all go while its off-screen lines are still being laid
// out paints nothing more of its lane: no work is left for the frames
// after, so LaneSettling must be false. List.Frame returns before paintLane
// and measureWraps when the source is empty, so the flag the last frame
// with items set stays true for ever: testrig's frame-is then waits its
// 256 frames and fails ("they never settle") on any scenario that empties
// a list (a review whose last item goes, a results tab cleared) within the
// frames its walk takes.
func TestZZFisEmptiedListIsNotSettling(t *testing.T) {
	const lines = 300
	long := strings.Repeat("word ", 40)
	doc := NewDocument(strings.Repeat(long+"\n", lines), buffer.Options{})
	src := &fisSwapSource{cur: &lazyPerfSource{items: []Item{
		{ID: 1, Kind: TextWindow, EstLines: lines, Text: &TextItem{Doc: doc}},
	}}}
	l := NewList(src, port.FontSpec{Size: 13})
	l.Wrap = true
	h := &nopHost{}
	sh := fakeShaper{W: 8}
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	frame := func() {
		l.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 400, Y: 200}, Scale: 1}, &recCanvas{}, sh)
	}
	frame()
	if !l.LaneSettling() {
		t.Fatal("premise: 300 wrapped lines are not laid out in one frame, the lane should be settling")
	}
	src.cur = &lazyPerfSource{} // every item goes
	for range 3 {
		frame()
	}
	if l.LaneSettling() {
		t.Fatal("an empty list still reports its lane settling: nothing is left to place or measure, and no frame will clear it")
	}
}
