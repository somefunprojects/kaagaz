package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// TestZZRevMdTabR2BoxDisappearsWhileScrollAnchorInside tests that when the
// List's scroll anchor rests inside a review item's Markdown table box
// (ed.anchor.dy > RowHeight(last)) and that table box disappears on the next
// frame (e.g. a row of the table gets a change bar), List.Frame normalizes
// the anchor before reading inner(first): otherwise y = -inner(first) keeps
// the stale dy from the vanished box while hh uses the shrunk height, making
// vh too short so ed.Frame clips the item's tail lines and pulls the next
// item up over them, with invalidations == 0 so the broken frame sticks.
func TestZZRevMdTabR2BoxDisappearsWhileScrollAnchorInside(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Title\n\n| name | size |\n|---|---|\n| one | 1 |\n| two | 2 |\n| three | 3 |\n| four | 4 |\n\n")
	for k := range 10 {
		fmt.Fprintf(&b, "tail line %02d\n", k)
	}
	text := b.String() // table on lines 2..7, blank line 8, tail on lines 9..18 (19 lines)

	st0 := &mdRevItem{win: Window{First: 0, Last: 18}}
	d0 := NewDocument(text, buffer.Options{})
	d0.Path = "a.md"
	d1 := NewDocument("second item line 0\nsecond item line 1\n", buffer.Options{})
	d1.Path = "b.txt"

	item10 := Item{ID: 10, Kind: TextWindow, EstLines: 19, Text: &TextItem{Doc: d0, Path: "a.md",
		Window:  func(*buffer.Snapshot) (Window, bool) { return st0.win, true },
		Decor:   func(_ *buffer.Snapshot, _, _ int) []decor.Span { return st0.decs },
		Loading: func(*buffer.Snapshot, int, int) bool { return st0.loading },
	}}
	item20 := Item{ID: 20, Kind: TextWindow, EstLines: 2, Text: &TextItem{Doc: d1, Path: "b.txt"}}

	src := &listSrc{snap: &listSnap{items: []Item{item10, item20}}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Tables, l.Wrap = true, true
	t.Cleanup(l.Close)
	h := &nopHost{}
	H := float32(700)
	frame := func() {
		h.invalidations = 0
		l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 600, Y: H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	}
	settle := func() {
		for range 10 {
			frame()
			if h.invalidations == 0 {
				break
			}
		}
	}
	settle()
	ed0 := l.EditorOf(10)
	if len(ed0.boxes) != 1 || ed0.boxes[0].Key != "mdgrid:2" {
		t.Fatalf("premise: want mdgrid:2, got %+v", ed0.boxes)
	}
	bh := ed0.boxes[0].Height
	if bh < 60 {
		t.Fatalf("premise: expected table box >= 60px tall, got %v", bh)
	}

	// Scroll so the viewport top rests 60px inside mdgrid:2 (below line 7).
	l.scrollTo(0, ed0.heights().RowTop(7, 0)+ToUnits(float64(ed0.lineH)+60))
	settle()
	if ed0.anchor.dy <= ed0.lineH {
		t.Fatalf("premise: expected scroll anchor inside mdgrid:2 (dy=%v > lineH=%v)", ed0.anchor.dy, ed0.lineH)
	}

	// A row of the table changes -> mdgrid:2 disappears on this frame.
	st0.decs = []decor.Span{lineSpan(d0, 5, 5, decor.Span{LineBg: 0x10203040, Bar: 0x102030ff, Tick: decor.TickChange})}
	frame()

	visOf := func(id ItemID) (visItem, bool) {
		for _, v := range l.vis {
			if v.id == id {
				return v, true
			}
		}
		return visItem{}, false
	}
	v10, ok1 := visOf(10)
	v20, ok2 := visOf(20)
	if !ok1 || !ok2 {
		t.Fatalf("want both items visible, got ok1=%v ok2=%v", ok1, ok2)
	}
	wantVH := float32((ed0.embedHeight() - ed0.innerY()).Px())
	if v10.vh < wantVH-1 || v20.top < wantVH-1 {
		t.Fatalf("table box (h=%v) disappeared while scroll anchor rested inside it: item 10 vh=%v (want %v, clipped by %v px), item 20 top=%v, invalidations=%d",
			bh, v10.vh, wantVH, wantVH-v10.vh, v20.top, h.invalidations)
	}
	// The last tail line (line 18) must be painted whole, not clipped off.
	_, pl := ed0.PaintedRows()
	sawLast := false
	for _, p := range pl {
		if p.Line == 18 && p.R0 <= p.R1 {
			sawLast = true
		}
	}
	if !sawLast {
		t.Fatalf("tail line 18 clipped off after table box disappeared (vh=%v, want=%v, invalidations=%d)", v10.vh, wantVH, h.invalidations)
	}
}

// TestZZRevMdTabR2CommentAndTableBoxSameFrameInside tests comment boxes and
// table boxes changing on the same frame while the scroll anchor rests inside
// the table box: the table box disappears and a shorter comment box opens on
// the same line. List.Frame must not clip item 10's tail or pull item 20 up
// over item 10 with invalidations == 0.
func TestZZRevMdTabR2CommentAndTableBoxSameFrameInside(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Title\n\n| name | size |\n|---|---|\n| one | 1 |\n| two | 2 |\n| three | 3 |\n| four | 4 |\n\n")
	for k := range 10 {
		fmt.Fprintf(&b, "tail line %02d\n", k)
	}
	text := b.String() // table on lines 2..7, tail on lines 9..18

	st0 := &mdRevItem{win: Window{First: 0, Last: 18}}
	d0 := NewDocument(text, buffer.Options{})
	d0.Path = "a.md"
	d1 := NewDocument("second item line 0\nsecond item line 1\n", buffer.Options{})
	d1.Path = "b.txt"

	item10 := Item{ID: 10, Kind: TextWindow, EstLines: 19, Text: &TextItem{Doc: d0, Path: "a.md",
		Window: func(*buffer.Snapshot) (Window, bool) { return st0.win, true },
		Decor:  func(_ *buffer.Snapshot, _, _ int) []decor.Span { return st0.decs },
	}}
	item20 := Item{ID: 20, Kind: TextWindow, EstLines: 2, Text: &TextItem{Doc: d1, Path: "b.txt"}}

	src := &listSrc{snap: &listSnap{items: []Item{item10, item20}}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Tables, l.Wrap = true, true
	l.Boxes = func(id ItemID, _ *TextItem) func(*buffer.Snapshot, float32) []Box {
		if id != 10 {
			return nil
		}
		return func(*buffer.Snapshot, float32) []Box { return st0.boxes }
	}
	t.Cleanup(l.Close)
	h := &nopHost{}
	H := float32(700)
	frame := func() {
		h.invalidations = 0
		l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 600, Y: H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	}
	settle := func() {
		for range 10 {
			frame()
			if h.invalidations == 0 {
				break
			}
		}
	}
	settle()
	ed0 := l.EditorOf(10)
	// Scroll 65px inside mdgrid:2 under line 7.
	l.scrollTo(0, ed0.heights().RowTop(7, 0)+ToUnits(float64(ed0.lineH)+65))
	settle()

	// Same frame: mdgrid:2 disappears AND a shorter 25px comment box opens on line 7.
	st0.decs = []decor.Span{lineSpan(d0, 5, 5, decor.Span{LineBg: 0x10203040, Bar: 0x102030ff, Tick: decor.TickChange})}
	st0.boxes = []Box{{Key: "c:1", At: d0.Buf.Snapshot().Text().LineStart(7), Height: 25}}
	frame()

	var v10, v20 visItem
	for _, v := range l.vis {
		if v.id == 10 {
			v10 = v
		}
		if v.id == 20 {
			v20 = v
		}
	}
	wantVH := float32((ed0.embedHeight() - ed0.innerY()).Px())
	if v10.vh < wantVH-1 || v20.top < wantVH-1 {
		t.Fatalf("same-frame table gone + comment box opened: item 10 vh=%v (want %v, clipped %v px), item 20 top=%v, invalidations=%d",
			v10.vh, wantVH, wantVH-v10.vh, v20.top, h.invalidations)
	}
}

// TestZZRevMdTabR2RevealOffsetUnmaterializedTableAbove tests that RevealOffset
// targeting a line below an untouched Markdown table in an unmaterialized
// review item lands that line in view (not pushed off the bottom of the
// viewport when List.boxed adds the table box after jumpSpan).
func TestZZRevMdTabR2RevealOffsetUnmaterializedTableAbove(t *testing.T) {
	var top strings.Builder
	for k := range 40 {
		fmt.Fprintf(&top, "top filler %02d\n", k)
	}
	dTop := NewDocument(top.String(), buffer.Options{})
	dTop.Path = "top.txt"

	var md strings.Builder
	md.WriteString("# Title\n\n| col A | col B |\n|---|---|\n")
	for k := range 12 {
		fmt.Fprintf(&md, "| row %02d | val %02d |\n", k, k)
	}
	md.WriteString("\nmatch line here\nafter match\n")
	dMD := NewDocument(md.String(), buffer.Options{})
	dMD.Path = "a.md"
	tx := dMD.Buf.Snapshot().Text()
	matchLine := 17 // "match line here" (lines 2..15 are the 14-line table, line 16 blank)
	if !strings.HasPrefix(tx.Slice(tx.LineStart(matchLine), tx.LineEnd(matchLine)).String(), "match line here") {
		t.Fatalf("premise: line %d is %q", matchLine, tx.Slice(tx.LineStart(matchLine), tx.LineEnd(matchLine)).String())
	}

	itemTop := Item{ID: 10, Kind: TextWindow, EstLines: 40, Text: &TextItem{Doc: dTop, Path: "top.txt"}}
	itemMD := Item{ID: 20, Kind: TextWindow, EstLines: 20, Text: &TextItem{Doc: dMD, Path: "a.md",
		Window: func(*buffer.Snapshot) (Window, bool) { return Window{First: 0, Last: 18}, true },
	}}
	src := &listSrc{snap: &listSnap{items: []Item{itemTop, itemMD}}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Tables, l.Wrap = true, true
	t.Cleanup(l.Close)
	h := &nopHost{}
	H := float32(240)
	frame := func() {
		h.invalidations = 0
		l.Frame(h, port.FrameInfo{Now: time.Unix(1000, 0), Size: port.Point{X: 600, Y: H}, Scale: 1}, &recCanvas{}, fakeShaper{W: 8})
	}
	frame()
	if l.eds[20] != nil {
		t.Fatal("premise: item 20 must start unmaterialized (off-screen)")
	}

	// Jump to matchLine below the untouched table in unmaterialized item 20.
	l.RevealOffset(20, tx.LineStart(matchLine))
	frame()

	ed := l.EditorOf(20)
	if ed == nil {
		t.Fatal("item 20 not materialized after RevealOffset")
	}
	_, pl := ed.PaintedRows()
	saw := false
	for _, p := range pl {
		if p.Line == matchLine && p.R0 <= p.R1 {
			saw = true
		}
	}
	if !saw {
		t.Fatalf("RevealOffset(%d) pushed off-screen by table box added after jumpSpan: painted lines=%+v", matchLine, pl)
	}
}
