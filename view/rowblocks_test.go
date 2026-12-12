package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// TestNonWindowedRowBlocksAndTriangles verifies that a non-windowed file
// editor hosts RowBlocks, paints clickable triangles/bars, reveals blocks
// attached above line 0, and ignores clicks on removed rows.
func TestNonWindowedRowBlocksAndTriangles(t *testing.T) {
	x := newHarness(t, "line0\nline1\nline2\n")
	e := x.ed
	e.Blocks = e.Theme.ListStyle().Blocks

	var open bool
	const key uint64 = 42
	e.Decor = func(snap *buffer.Snapshot, _, _ int) []decor.Span {
		return []decor.Span{{
			From:    0,
			To:      0,
			Dot:     e.Theme.Removed,
			BarKey:  key,
			DotOpen: open,
			Tick:    decor.TickChange,
		}}
	}
	e.RowBlocks = func(*buffer.Snapshot) []RowBlock {
		if !open {
			return nil
		}
		return []RowBlock{{
			Key:      key,
			Line:     0,
			Lines:    []string{"old0", "old1"},
			BaseLine: 0,
			Toggle:   true,
		}}
	}
	x.frame()

	// Closed: triangle hit exists at line 0, UnderAt says UnderAction, no block rows painted.
	pt, ok := e.ChangeHitPoint(key)
	if !ok {
		t.Fatal("closed triangle hit point not found")
	}
	if u := e.UnderAt(pt); u.Kind != UnderAction {
		t.Fatalf("UnderAt(triangle) = %+v, want UnderAction", u)
	}
	if _, ok := e.BlockRowPoint(func(_ uint64, _ int, _ string) bool { return true }); ok {
		t.Fatal("block row painted while closed")
	}

	// Open at line 0 with RevealBlock: block becomes visible at top of view.
	open = true
	e.RevealBlock(key)
	x.frame()
	x.frame()
	bp, ok := e.BlockRowPoint(func(_ uint64, _ int, text string) bool { return strings.Contains(text, "old0") })
	if !ok {
		t.Fatal("opened block above line 0 not painted")
	}

	// Clicking a removed row does not move the caret.
	e.SelectRange(x.host, e.text.LineStart(2), e.text.LineStart(2))
	wantHead := e.Selections().Main().Head
	e.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: e.textLeft() + 10, Y: bp.Y}, Clicks: 1})
	e.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: e.textLeft() + 10, Y: bp.Y}})
	if got := e.Selections().Main().Head; got != wantHead {
		t.Fatalf("click on removed row moved caret from %d to %d", wantHead, got)
	}

	// Open triangle hit at the top seam reports UnderAction.
	ptOpen, ok := e.ChangeHitPoint(key)
	if !ok {
		t.Fatal("open triangle hit point not found")
	}
	if u := e.UnderAt(ptOpen); u.Kind != UnderAction {
		t.Fatalf("UnderAt(open triangle) = %+v, want UnderAction", u)
	}

	// Close: blocks removed from row tree and scroll snaps cleanly back.
	open = false
	x.frame()
	if _, ok := e.BlockRowPoint(func(_ uint64, _ int, _ string) bool { return true }); ok {
		t.Fatal("block row still painted after close")
	}
}

func TestLongRemovedLineScrollCloseClamps(t *testing.T) {
	long := strings.Repeat("removed ", 200) + "TAIL"
	x := newHarness(t, "a\nb\nc\n")
	e := x.ed
	e.Blocks = e.Theme.ListStyle().Blocks
	open := true
	e.RowBlocks = func(*buffer.Snapshot) []RowBlock {
		if !open {
			return nil
		}
		return []RowBlock{{Key: 7, Line: 1, Lines: []string{long}, BaseLine: 1, Toggle: true}}
	}
	x.frame()
	x.frame()
	e.Event(x.host, port.ScrollEvent{Pos: port.Point{X: e.textLeft() + 20, Y: 20}, Delta: port.Point{X: 50000}, Precise: true})
	x.frame()
	if e.scrollX <= 0 {
		t.Fatalf("scrollX = %v, want > 0 while long removed line is open", e.scrollX)
	}
	open = false
	x.frame()
	if e.scrollX != 0 {
		t.Fatalf("after closing long removed block, scrollX = %v, want 0", e.scrollX)
	}
}
