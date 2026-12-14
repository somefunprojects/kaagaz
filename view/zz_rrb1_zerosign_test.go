package view

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

type rrbSignGlyph struct {
	text   string
	origin port.Point
	col    port.Color
}

type rrbSignCanvas struct {
	redbarCanvas
	colGlyphs []rrbSignGlyph
}

func (c *rrbSignCanvas) Glyphs(l *port.ShapedLine, from, to int, origin port.Point, col port.Color) {
	c.redbarCanvas.Glyphs(l, from, to, origin, col)
	c.colGlyphs = append(c.colGlyphs, rrbSignGlyph{text: l.Text[from:to], origin: origin, col: col})
}

// SMALL (view/window.go:742,745; also fails on a61fb1011~1 by reading: before
// a61fb1011 there was no bar at all and line 736 already passed st.Sign == 0
// to c.Glyphs): when BlockStyle.Sign is zero (e.g. a direct view.Editor caller
// or custom BlockStyle that leaves Sign unset while Theme.Removed is resolved),
// paintBlocks falls back to e.Theme.Removed for the open toggle triangle
// (view/window.go:718-721), but paintBlockGutter passes st.Sign == 0 straight
// to c.Fill (painting a zero-colour, fully transparent bar at changeBarX) and
// c.Glyphs (painting an invisible minus). A person looking at such an editor
// sees the open removed-lines block's red triangle and row tint, but neither a
// red bar nor a minus sign in the gutter.
func TestZZRrb1ZeroSignFallsBackToThemeRemoved(t *testing.T) {
	x := newHarness(t, "line0\nline1\nline2\n")
	e := x.ed
	if e.Theme.Removed == 0 {
		t.Fatal("premise: default resolved theme has Theme.Removed == 0")
	}
	e.Blocks = BlockStyle{Band: e.Theme.Tints.RemovedTint, Gutter: e.Theme.Tints.RemovedTint} // Sign left zero
	e.RowBlocks = func(*buffer.Snapshot) []RowBlock {
		return []RowBlock{{Key: 7, Line: 1, Lines: []string{"gone"}, Toggle: true}}
	}
	x.frame()
	c := &rrbSignCanvas{}
	e.Frame(x.host, port.FrameInfo{Size: port.Point{X: testW, Y: testH}, Scale: 2}, c, fakeShaper{W: testCW})

	bp, ok := e.BlockRowPoint(func(_ uint64, _ int, text string) bool { return text == "gone" })
	if !ok {
		t.Fatal("premise: removed row not painted")
	}
	// Premise: the toggle triangle falls back to e.Theme.Removed.
	triOK := false
	for _, p := range c.paths {
		if len(p.pts) == 3 && p.col == e.Theme.Removed {
			triOK = true
		}
	}
	if !triOK {
		t.Fatal("premise: toggle triangle did not fall back to Theme.Removed")
	}

	gw := e.gutterW()
	bx, barW := e.changeBarX(gw), e.Theme.Space.Bar
	var barCols []port.Color
	for _, f := range c.fills {
		if f.r.Min.X == bx && f.r.Max.X == bx+barW && f.r.Min.Y <= bp.Y && f.r.Max.Y > bp.Y {
			barCols = append(barCols, f.c)
		}
	}
	if len(barCols) != 1 || barCols[0] != e.Theme.Removed {
		t.Errorf("removed row bar fills at x=%v had colours %#x, want one fill in Theme.Removed (%#x)", bx, barCols, e.Theme.Removed)
	}
	var minusCols []port.Color
	for _, g := range c.colGlyphs {
		if g.text == "−" && g.origin.Y > bp.Y-e.lineH && g.origin.Y <= bp.Y+e.lineH {
			minusCols = append(minusCols, g.col)
		}
	}
	if len(minusCols) != 1 || minusCols[0] != e.Theme.Removed {
		t.Errorf("removed row minus had colours %#x, want one in Theme.Removed (%#x)", minusCols, e.Theme.Removed)
	}
}
