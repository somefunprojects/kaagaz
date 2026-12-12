package view

import (
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// Tab marks (R123, amending R48(2)): a tab stays the file's byte, and a view
// whose TabMarks points at true draws every one of them in its lines, row
// blocks and sticky band. Off: no mark on an ordinary tab; a tab in a visibly
// drawn blank span (Span.Blanks, RowBlock.Blanks) keeps its arrow. A tab in a
// line's indentation (before its first character that is neither a space
// nor a tab) is a thin indent guide at the tab's column, in the theme's
// IndentGuide; any other tab is a tab glyph at its column, in TabMark. A
// space in the indentation draws nothing, so an indentation that mixes
// spaces and tabs shows a guide only where a tab is and looks unlike one
// made of tabs alone. Marks are drawn over every background and under the
// text; they change no column, width or hit position: the bytes, the
// carets and what a frame counts as painted (PaintedRows) are the same
// with them as without.

// tabOpts is what a pane sets to have its tabs drawn.
type tabOpts struct {
	// TabMarks, when set, draws a mark for every tab while it points at
	// true: one setting that many views share and read at paint (ui's
	// "tab marks", R123).
	TabMarks *bool
	// TabSign reads the first byte of a line as a diff sign when it is '+'
	// or '-' (the review document as text, "-\tx := 1"): the line's
	// indentation is measured after it.
	TabSign bool
}

// tabsDrawn reports whether the view draws its tabs (tabOpts).
func (e *Editor) tabsDrawn() bool { return e.TabMarks != nil && *e.TabMarks }

// tabGlyph is the glyph of a tab after the indentation.
const tabGlyph = "→"

// maxLeadScan bounds the bytes of a long line read to find where its
// indentation ends; a line indented further is all indentation to it.
const maxLeadScan = 64 << 10

// leadOf returns the column where the indentation of text ends: the first
// byte that is neither a space nor a tab (len(text) when there is none).
// With sign, a first '+' or '-' is skipped.
func leadOf(text string, sign bool) int {
	i := 0
	if sign && len(text) > 0 && (text[0] == '+' || text[0] == '-') {
		i = 1
	}
	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	return i
}

// lineLead is leadOf for line i of the editor's text, which starts at ls
// and is n bytes long. A short line is read whole (it is laid out from the
// same cached string); of a long line at most maxLeadScan bytes are read.
func (e *Editor) lineLead(l lineRef) int {
	if l.long == nil {
		return leadOf(e.line(l.i), e.TabSign)
	}
	end := l.ls + min(l.n, maxLeadScan)
	at := 0
	first := true
	for chunk := range e.text.Chunks(l.ls, end) {
		k := leadOf(chunk, e.TabSign && first)
		first = false
		if at += k; k < len(chunk) {
			return at
		}
	}
	return l.n
}

// paintTabs draws the marks of the tabs among the columns [from, to) of ll
// (its own columns), laid out at ox on the row whose top is top. lead is
// where the line's indentation ends, in ll's columns. A tab in one of the
// column ranges vis (blanks drawn visibly, decor.Span.Blanks) is a glyph,
// never a guide: the change is of that blank.
func (e *Editor) paintTabs(c port.Canvas, s port.Shaper, ll *LineLayout, ox, top, base, rowH float32, from, to, lead int, vis [][2]int) {
	for _, t := range ll.Tabs {
		col := int(t)
		if col < from || col >= to {
			continue
		}
		x := e.snapPx(ox + ll.CaretX(col))
		if col < lead && !inVis(vis, col) {
			c.Fill(port.R(x, top, x+1, top+rowH), e.Theme.IndentGuide)
			continue
		}
		g := e.cache.Get(s, tabGlyph, e.Font)
		c.Glyphs(g, 0, len(tabGlyph), port.Point{X: x, Y: base}, e.Theme.TabMark)
	}
}

// blankHang is the first column among [from, to) of ll, laid out at content
// x px, of a blank that draws a mark and ends past content x limit, or -1.
// Tabs draw one, and so do the columns vis (spaces drawn visibly:
// blanksIn); other spaces draw nothing, and a row holds no other cluster
// past its edge but its only one (breakRows).
func blankHang(ll *LineLayout, px float64, from, to int, vis [][2]int, limit float64) int {
	if px+float64(ll.CaretX(to)) <= limit {
		return -1
	}
	past := func(col int) bool { return col >= from && col < to && px+float64(ll.CaretX(col+1)) > limit }
	first := -1
	for _, t := range ll.Tabs {
		if col := int(t); past(col) && (first < 0 || col < first) {
			first = col
		}
	}
	for _, v := range vis {
		for col := max(v[0], from); col < min(v[1], to); col++ {
			if past(col) && (first < 0 || col < first) {
				first = col
				break
			}
		}
	}
	return first
}

// rowHang is blankHang for a row of a line of the text, its marked spaces
// those of the decorations decs (lb: the text offset of ll's column 0):
// the one rule for what of a wrapped row was drawn inside the edge
// (SeenFrom..SeenTo, the comment gestures', R93).
func (e *Editor) rowHang(decs []decor.Span, ll *LineLayout, px float64, lb, from, to int, limit float64) int {
	if px+float64(ll.CaretX(to)) <= limit {
		return -1 // nothing of it is past the edge
	}
	e.vis = blanksIn(decs, lb+from, lb+to, lb, e.vis[:0])
	return blankHang(ll, px, from, to, e.vis, limit)
}

// blankGlyph is the mark of a space drawn visibly (decor.Span.Blanks).
const blankGlyph = "·"

// blanksIn appends to out the parts of the Blanks spans among decs that
// meet the bytes [ps, pe), in the columns of the layout whose column 0 is
// at byte lb.
func blanksIn(decs []decor.Span, ps, pe, lb int, out [][2]int) [][2]int {
	for _, d := range decs {
		if d.Blanks && d.From < d.To && d.From < pe && d.To > ps {
			out = append(out, [2]int{max(d.From, ps) - lb, min(d.To, pe) - lb})
		}
	}
	return out
}

// inVis reports whether column col is in one of the ranges vis.
func inVis(vis [][2]int, col int) bool {
	for _, v := range vis {
		if col >= v[0] && col < v[1] {
			return true
		}
	}
	return false
}

// paintBlanks draws visibly the blanks of the bytes text, which are the
// columns [b0, b0+len(text)) of ll laid out at ox, that fall in one of
// the column ranges vis: a space as blankGlyph, centred in its cell, and,
// when the view does not draw its tabs itself (tabsDrawn), a tab as
// tabGlyph. Like a tab mark it changes no column, width or hit position.
func (e *Editor) paintBlanks(c port.Canvas, s port.Shaper, ll *LineLayout, ox, base float32, text string, b0 int, vis [][2]int) {
	for i := 0; i < len(text); i++ {
		col := b0 + i
		if text[i] != ' ' && text[i] != '\t' || !inVis(vis, col) {
			continue
		}
		switch {
		case text[i] == ' ':
			g := e.cache.Get(s, blankGlyph, e.Font)
			x0, x1 := ll.CaretX(col), ll.CaretX(col+1)
			c.Glyphs(g, 0, len(blankGlyph), port.Point{X: e.snapPx(ox + x0 + (x1-x0-g.Width)/2), Y: base}, e.Theme.TabMark)
		case !e.tabsDrawn():
			g := e.cache.Get(s, tabGlyph, e.Font)
			c.Glyphs(g, 0, len(tabGlyph), port.Point{X: e.snapPx(ox + ll.CaretX(col)), Y: base}, e.Theme.TabMark)
		}
	}
}
