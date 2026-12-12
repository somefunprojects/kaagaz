package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

func hydfisTickList(t *testing.T, lines int, lineText string) (*List, *nopHost, *Document, func()) {
	t.Helper()
	doc := NewDocument(strings.Repeat(lineText+"\n", lines), buffer.Options{})
	t.Cleanup(doc.Close)
	tailDoc := NewDocument("tail\n", buffer.Options{})
	t.Cleanup(tailDoc.Close)
	items := []Item{
		{ID: 1, Kind: TextWindow, EstLines: lines, Text: &TextItem{Doc: doc}},
		{ID: 2, Kind: TextWindow, EstLines: 1, Text: &TextItem{
			Doc: tailDoc,
			Decor: func(snap *buffer.Snapshot, from, to int) []decor.Span {
				return []decor.Span{{From: 0, To: snap.Text().Len(), Tick: TickChange}}
			},
		}},
	}
	l := NewList(&lazyPerfSource{items: items}, port.FontSpec{Size: 13})
	l.Wrap = true
	h := &nopHost{}
	sh := fakeShaper{W: 8}
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	size := port.Point{X: 400, Y: 200}
	frame := func() {
		h.invalidations = 0
		l.Frame(h, port.FrameInfo{Now: now, Size: size, Scale: 1}, &recCanvas{}, sh)
	}
	return l, h, doc, frame
}

func TestZZHydFisListWrapLastBatchLeavesTicksAndHeightsStale(t *testing.T) {
	const lines = 40 // <= listWrapLines (64): finishes in Frame 1
	long := strings.Repeat("word ", 40)
	l, _, _, frame := hydfisTickList(t, lines, long)
	frame()
	if l.LaneSettling() {
		t.Fatal("expected LaneSettling() false on frame 1 when <= 64 lines finish")
	}
	got := l.heights.prefix(1)
	frame() // syncs heights and places ticks
	want := l.heights.prefix(1)
	if got != want {
		t.Fatalf("LaneSettling() was false, yet item 1 height moved from %v to %v px on next frame (ticks=%d)", got.Px(), want.Px(), len(l.lane.ticks))
	}
}
