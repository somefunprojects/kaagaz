package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/view/decor"
)

// The front's ruling (2026-12-12): the Markdown table check does not move
// for a replaced range's triangle. A file tab's replaced range carries Dot
// on its non-empty span (ui/changemarks.go); a table whose every line it
// covers keeps its box as under bars alone, and a Dot on an empty span
// (lines only removed there) still keeps the table its source.
func TestReplacedTriangleTableCheck(t *testing.T) {
	st := &mdRevItem{win: Window{First: 0, Last: 9}}
	x, docs := mdRevList(t, "a.md", mdRevText, true, st)
	rep := decor.Span{LineBg: 0x10203040, Bar: 0x102030ff, Dot: 0x802020ff, BarKey: 7, Tick: decor.TickChange}
	st.decs = []decor.Span{lineSpan(docs[0], 2, 5, rep)}
	wantGrid(t, x, 10, true, "a wholly replaced table with its triangle")
	st.decs = []decor.Span{lineSpan(docs[0], 4, 4, rep)}
	wantGrid(t, x, 10, false, "one replaced row: bars on part, as before")
	tx := docs[0].Buf.Snapshot().Text()
	st.decs = []decor.Span{lineSpan(docs[0], 2, 5, decor.Span{LineBg: 0x10203040, Bar: 0x102030ff, Tick: decor.TickChange}),
		{From: tx.LineStart(6), To: tx.LineStart(6), Dot: 0x802020ff, BarKey: 9, Tick: decor.TickChange}}
	wantGrid(t, x, 10, false, "a row only removed under the table")
}
