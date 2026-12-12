package view

// Reviewer test (frame-is round), not run: no Go toolchain on the
// reviewer's machine.

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// An agent that writes to a file in the list once a frame (a live agent
// streaming into the last line, off the screen). measureWraps keys its walk
// on the editor's revision, so every write starts the walk over at the
// window's first line, and the 64 lines a frame are spent again on lines
// 0-63, already laid out. Lines past 64 are never laid out while the agent
// writes: the item keeps its estimated height, and the ticks below it stay
// where the estimates put them, for as long as the agent runs. The promise
// is that the heights come to the laid-out counts whatever was painted; an
// edit to one line changes only that line's rows.
func TestZZFisWrapWalkDoesNotRestartOnEveryEdit(t *testing.T) {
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
	frame := func() {
		l.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 400, Y: 200}, Scale: 1}, &recCanvas{}, sh)
	}
	frame()
	ed := l.EditorOf(1)
	if ed == nil {
		t.Fatal("the first item has no editor after a frame")
	}
	write := func() { // one character at the end of the last line, as another writer
		snap := doc.Buf.Snapshot()
		at := snap.Text().LineEnd(lines - 1)
		cs, err := change.New(snap.Text().Len(), change.Replace{Start: at, End: at, Text: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}
	// four times the frames the walk needs without edits
	for range 4 * (lines/listWrapLines + 8) {
		write()
		frame()
	}
	for _, i := range []int{100, 200, 290} {
		if rows := ed.tree.Line(i).Rows; rows < 2 {
			t.Errorf("line %d (200 chars at a 400 px row) still has %d row after %d frames with one edit each to line %d: the walk starts over at line 0 on every revision",
				i, rows, 4*(lines/listWrapLines+8), lines-1)
		}
	}
}
