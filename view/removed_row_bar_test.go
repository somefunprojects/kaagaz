package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// A removed row is marked by shape as well as colour (note 14 §3): its
// gutter paints a bar in the removed colour where an added line's bar is
// (changeBarX, Space.Bar wide, the row's height), and the minus sign,
// right-aligned in the number column it leaves empty, left of the bar.
func TestRemovedRowPaintsBarAndMinus(t *testing.T) {
	x := newHarness(t, "line0\nline1\nline2\n")
	e := x.ed
	e.Blocks = e.Theme.ListStyle().Blocks
	e.RowBlocks = func(*buffer.Snapshot) []RowBlock {
		return []RowBlock{{Key: 7, Line: 1, Lines: []string{"gone"}}}
	}
	x.frame()
	c := x.frame()
	bp, ok := e.BlockRowPoint(func(_ uint64, _ int, text string) bool { return text == "gone" })
	if !ok {
		t.Fatal("premise: the removed row is not painted")
	}
	gw := e.gutterW()
	bx, bar := e.changeBarX(gw), e.Theme.Space.Bar
	var barOK bool
	for _, f := range c.fills {
		if f.c == e.Blocks.Sign && f.r.Min.X == bx && f.r.Dx() == bar && f.r.Min.Y <= bp.Y && f.r.Max.Y > bp.Y && f.r.Dy() >= e.lineH {
			barOK = true
		}
	}
	if !barOK {
		t.Errorf("no removed-colour bar %v wide at x=%v over the removed row (y=%v)", bar, bx, bp.Y)
	}
	var minusOK bool
	for _, g := range c.glyphs {
		if g.text == "−" && g.origin.X >= e.commentW() && g.origin.X < bx && g.origin.Y > bp.Y-e.lineH && g.origin.Y <= bp.Y+e.lineH {
			minusOK = true
		}
	}
	if !minusOK {
		t.Errorf("no minus in the number column (from %v to the bar at %v) on the removed row", e.commentW(), bx)
	}
}

// In the prose gutter (a Markdown file shown as prose: no number column) a
// removed row is as it was before the bar: the minus in the marker column,
// clear of the comment cell, and no bar (there is no room for both).
func TestRemovedRowInProseGutterIsUnchanged(t *testing.T) {
	x := newHarness(t, "line0\nline1\nline2\n")
	e := x.ed
	e.ProseGutter = true
	e.Blocks = e.Theme.ListStyle().Blocks
	e.RowBlocks = func(*buffer.Snapshot) []RowBlock {
		return []RowBlock{{Key: 7, Line: 1, Lines: []string{"gone"}}}
	}
	x.frame()
	c := x.frame()
	if !e.proseGutterOn() {
		t.Fatal("premise: the prose gutter is not on")
	}
	bp, ok := e.BlockRowPoint(func(_ uint64, _ int, text string) bool { return text == "gone" })
	if !ok {
		t.Fatal("premise: the removed row is not painted")
	}
	gw := e.gutterW()
	for _, f := range c.fills {
		if f.c == e.Blocks.Sign && f.r.Dx() == e.Theme.Space.Bar && f.r.Max.X <= gw && f.r.Min.Y <= bp.Y && f.r.Max.Y > bp.Y {
			t.Errorf("a removed-colour bar %v in the prose gutter", f.r)
		}
	}
	// centred in the marker column, as before the bar (the rig's sign is wider than its marker column)
	signW := fakeShaper{W: testCW}.ShapeLine("−", []port.FontRun{{Font: e.Font}}).Width
	want := e.snapPx(e.numRight() + (e.markerRight(gw)-e.numRight()-signW)/2)
	var got []float32
	for _, g := range c.glyphs {
		if g.text == "−" && g.origin.Y > bp.Y-e.lineH && g.origin.Y <= bp.Y+e.lineH {
			got = append(got, g.origin.X)
		}
	}
	if len(got) != 1 || got[0] != want {
		t.Errorf("the minus is at x=%v, want one at %v, centred in the marker column", got, want)
	}
}
