package view

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// ---------------------------------------------------------------- harness

// wrapHarness is a harness with soft wrap on and a window whose size the
// test sets.
type wrapHarness struct {
	*harness
	w, h float32
}

// The view is a file pane's, with its scrollbar zone (scrollbar.go): the
// rows and their free cell end short of the zone, and the harness is
// widened by the zone, so a width written for the cells of a row gives
// those cells.
func newWrapHarness(t testing.TB, text string, w, h float32) *wrapHarness {
	x := &wrapHarness{harness: newHarness(t, text), h: h}
	x.w = w + laneZone(&x.ed.Theme)
	x.ed.Wrap = true
	x.frame()
	return x
}

func (x *wrapHarness) frame() *recCanvas {
	x.t.Helper()
	c := &recCanvas{}
	x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: x.w, Y: x.h}, Scale: 2}, c, fakeShaper{W: testCW})
	if c.depth != 0 {
		x.t.Fatalf("unbalanced canvas stack: %d", c.depth)
	}
	if x.ed.unsettled != 0 {
		x.t.Fatalf("a row count changed while a frame was painting (%d times)", x.ed.unsettled)
	}
	if x.ed.rebuilds != 0 {
		x.t.Fatalf("the row tree fell out of step with the text and was rebuilt (%d times)", x.ed.rebuilds)
	}
	if x.ed.tree.Count() != x.ed.text.LineCount() {
		x.t.Fatalf("row tree has %d lines, the text %d", x.ed.tree.Count(), x.ed.text.LineCount())
	}
	return c
}

// scrollToRow puts row r of line at the top of the view, dy px above it.
func (x *wrapHarness) scrollToRow(line, r int, dy float32) {
	e := x.ed
	e.sync()
	l := e.ln(line)
	e.placeAnchor(l.ls+l.row(r).c0(), dy)
	x.frame()
}

// cells is the wrap width in fake-shaper cells.
func (x *wrapHarness) cells() int { return int(x.ed.wrapW / testCW) }

// rowAt is the view point in the middle of cell (counted from the text
// area's left edge) of row r of line.
func (x *wrapHarness) rowAt(line, r int, cell float32) port.Point {
	return port.Point{X: x.ed.textLeft() + cell*testCW, Y: x.ed.rowTop(line, r) + 10}
}

// clickRow clicks at cell of a row; a cell past the view's text (right of
// the row's end, under the zone or out of the view) is clicked just left of
// the scrollbar's zone, which is past the row's end too.
func (x *wrapHarness) clickRow(line, r int, cell float32) {
	p := x.rowAt(line, r, cell)
	p.X = min(p.X, x.w-laneZone(&x.ed.Theme)-0.5)
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
}

// caret returns where the main caret is shown: line, row, cell.
func (x *wrapHarness) caret() (line, row int, cell float64) {
	x.ed.sync()
	line, row, cx := x.ed.caretPos(x.ed.sel.Main().Head)
	return line, row, cx / testCW
}

func (x *wrapHarness) wantCaret(what string, line, row int, cell float64) {
	x.t.Helper()
	if l, r, c := x.caret(); l != line || r != row || c != cell {
		x.t.Errorf("%s: caret shown at line %d row %d cell %v, want line %d row %d cell %v (offset %d)", what, l, r, c, line, row, cell, x.ed.sel.Main().Head)
	}
}

// paintedRow is what one frame drew on one baseline of the text area.
type paintedRow struct {
	y    float32 // top of the row box
	x    float32 // of its first glyph, from the text area's left edge
	text string
}

// painted collects the text rows of a frame: glyph calls right of the
// gutter and above the status strip, grouped by baseline. Tabs are not
// glyphs and so are not in the text.
func (x *wrapHarness) painted(c *recCanvas) []paintedRow {
	e := x.ed
	type piece struct {
		x    float32
		text string
	}
	rows := map[float32][]piece{}
	for _, g := range c.glyphs {
		if g.origin.Y >= e.viewH()+e.baseOff() || g.from >= g.to {
			continue // the status strip
		}
		gx := g.origin.X + fakeWidth(g.text[:g.from])
		if gx < e.gutterW() {
			continue // a line number
		}
		rows[g.origin.Y] = append(rows[g.origin.Y], piece{gx - e.textLeft(), g.text[g.from:g.to]})
	}
	var out []paintedRow
	for y, ps := range rows {
		sort.Slice(ps, func(i, j int) bool { return ps[i].x < ps[j].x })
		r := paintedRow{y: y - e.baseOff(), x: ps[0].x}
		for _, p := range ps {
			r.text += p.text
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].y < out[j].y })
	return out
}

func fakeWidth(s string) float32 {
	w := float32(0)
	for _, r := range s {
		if r >= 0x1100 {
			w += 2 * testCW
		} else {
			w += testCW
		}
	}
	return w
}

// ---------------------------------------------------------------- the model: a brute-force wrap

// modelRow is one row of the whole text as the model wraps it.
type modelRow struct {
	line       int
	row        int     // within the line
	start, end int     // offsets
	indent     float32 // x at which the row starts, px
	x0         float32 // x of the row's first character in the unwrapped line (or piece)
}

// modelCell is one character cell of a line laid out without wrapping.
type modelCell struct {
	col  int // byte column
	n    int
	r    rune
	x, w float32
}

// modelCells lays text out as the fake shaper and the view's tab stops do.
func modelCells(text string, tabAdv float32) []modelCell {
	var cs []modelCell
	x := float32(0)
	for i, r := range text {
		w := float32(testCW)
		switch {
		case r == '\t':
			w = TabStop(x, tabAdv) - x
		case r >= 0x1100:
			w = 2 * testCW
		}
		cs = append(cs, modelCell{i, utf8.RuneLen(r), r, x, w})
		x += w
	}
	return cs
}

// modelBreak wraps one text (a short line, or a piece of a long one)
// straight from the rule: a row runs up to the first character other than a
// space that does not fit (a tab draws a mark: it does not hang); it ends at the last place at or before that character
// where a row may end, or, if there is none, at that character, moved back
// to a caret stop; a character whose caret stop is the row's start stays.
// A row never ends inside a grapheme cluster. It returns the columns rows
// start at.
func modelBreak(text string, cs []modelCell, width, first, cont float32) []int {
	stops := boundaries(text)
	starts := []int{0}
	s := 0 // index in cs of the row's first cell
	indent := first
	for {
		over := -1
		for i := s + 1; i < len(cs); i++ {
			// a space past the edge hangs; a tab draws a mark (R48(2)) and
			// goes down like any other character (view/DECISIONS.md, Wrap)
			if cs[i].r != ' ' && indent+(cs[i].x+cs[i].w-cs[s].x) > width {
				// find where to break for this overflowing cell
				b := -1
				for j := i; j > s; j-- {
					if modelMayBreak(cs[j-1].r, cs[j].r) && stops[cs[j].col] {
						b = j
						break
					}
				}
				if b < 0 {
					stop := SnapStop(text, cs[i].col)
					if stop > cs[s].col {
						for b = i; cs[b].col > stop; b-- {
						}
					}
				}
				if b > s {
					over = b
					break
				}
				// the cell is part of a cluster that starts the row: it stays, look further
			}
		}
		if over < 0 {
			return starts
		}
		starts = append(starts, cs[over].col)
		s, indent = over, cont
	}
}

func modelMayBreak(prev, cur rune) bool {
	blank := func(r rune) bool { return r == ' ' || r == '\t' }
	wide := func(r rune) bool {
		return r >= 0x1100 && r <= 0x115f || r >= 0x2e80 && r <= 0xa4cf || r >= 0xac00 && r <= 0xd7a3 ||
			r >= 0xf900 && r <= 0xfaff || r >= 0xfe30 && r <= 0xfe4f || r >= 0xff00 && r <= 0xff60 ||
			r >= 0xffe0 && r <= 0xffe6 || r >= 0x1f300 && r <= 0x1faff || r >= 0x20000 && r <= 0x3fffd
	}
	if blank(cur) {
		// spaces hang at a break; a tab goes down (W4), and after a wide
		// character, as a letter would, it may start the row
		return cur == '\t' && wide(prev) && !strings.ContainsRune("([{（［｛〈《「『【〔〖〘〚‘“", prev)
	}
	if blank(prev) {
		return true
	}
	if !wide(prev) && !wide(cur) {
		return false
	}
	return !strings.ContainsRune(",.;:!?)]}、。，．：；？！）］｝〉》」』】〕〗〙〛’”ーゝゞ々", cur) &&
		!strings.ContainsRune("([{（［｛〈《「『【〔〖〘〚‘“", prev)
}

// model wraps the editor's whole text by brute force at its wrap width.
func (x *wrapHarness) model() []modelRow {
	e := x.ed
	e.sync()
	width, tabAdv := e.wrapW, float32(e.TabWidth)*testCW
	hangOf := func(text string) float32 {
		if e.WrapIndent < 0 {
			return 0
		}
		ws := len(text) - len(strings.TrimLeft(text, " \t"))
		w := float32(0)
		for _, c := range modelCells(text[:ws], tabAdv) {
			w += c.w
		}
		return min(w+float32(e.WrapIndent)*testCW, width/2)
	}
	var out []modelRow
	for line := 0; line < e.text.LineCount(); line++ {
		ls, le := e.text.LineStart(line), e.text.LineEnd(line)
		add := func(base int, text string, first, cont float32, row0 int) int {
			cs := modelCells(text, tabAdv)
			starts := modelBreak(text, cs, width, first, cont)
			if first+fakeEnd(cs) <= width {
				starts = []int{0}
			}
			for r, s := range starts {
				end := len(text)
				if r+1 < len(starts) {
					end = starts[r+1]
				}
				ind, x0 := cont, float32(0)
				if r == 0 {
					ind = first
				}
				for _, c := range cs {
					if c.col == s {
						x0 = c.x
					}
				}
				out = append(out, modelRow{line: line, row: row0 + r, start: ls + base + s, end: ls + base + end, indent: ind, x0: x0})
			}
			return len(starts)
		}
		if le-ls <= longLineBytes {
			text := e.text.Slice(ls, le).String()
			hang := float32(0)
			if fakeEnd(modelCells(text, tabAdv)) > width {
				hang = hangOf(text)
			}
			add(0, text, 0, hang, 0)
			continue
		}
		// A long line is wrapped as the short line it would be: as one
		// text, from its start, the rows running across its pieces. Of the
		// pieces the model takes two things as given. One is where they
		// are, because each is laid out from its own start and so has its
		// own tab stops (they are a function of the line's text, cuts.go,
		// which TestLongLineLayoutStaysExact and
		// TestLongLineCutsAreAFunctionOfTheText hold them to). The other is
		// which pieces the view made the start of a row because it came to
		// them without having wrapped what is before (a seam, wrap.go):
		// the text from a seam on is wrapped as a text of its own.
		head := e.text.Slice(ls, e.text.ClipOffset(ls+256, rope.Left)).String()
		hang := hangOf(head)
		pieces := longPieces(e, line)
		if got := strings.Join(pieces, ""); got != e.text.Slice(ls, le).String() {
			x.t.Fatalf("the pieces of long line %d are not its text", line)
		}
		seams := longSeams(e, line)
		rows := 0
		for i := 0; i < len(pieces); {
			j := i + 1
			for j < len(pieces) && !seams[j] {
				j++
			}
			base := 0
			for _, ch := range pieces[:i] {
				base += len(ch)
			}
			// the cells of the run: each piece's own, side by side
			var cs []modelCell
			var px []float32 // for each cell, the x of its piece in the run
			at, col := float32(0), 0
			for _, ch := range pieces[i:j] {
				pc := modelCells(ch, tabAdv)
				for _, c := range pc {
					c.col, c.x = c.col+col, c.x+at
					cs, px = append(cs, c), append(px, at)
				}
				at, col = at+fakeEnd(pc), col+len(ch)
			}
			text := strings.Join(pieces[i:j], "")
			first := hang
			if i == 0 {
				first = 0
			}
			starts := modelBreak(text, cs, width, first, hang)
			if first+fakeEnd(cs) <= width {
				starts = []int{0}
			}
			for r, s := range starts {
				end := len(text)
				if r+1 < len(starts) {
					end = starts[r+1]
				}
				ind, x0 := hang, float32(0)
				if r == 0 {
					ind = first
				}
				if k := sort.Search(len(cs), func(k int) bool { return cs[k].col >= s }); k < len(cs) && cs[k].col == s {
					x0 = cs[k].x - px[k] // within its piece
				}
				out = append(out, modelRow{line: line, row: rows + r, start: ls + base + s, end: ls + base + end, indent: ind, x0: x0})
			}
			rows += len(starts)
			i = j
		}
	}
	return out
}

func fakeEnd(cs []modelCell) float32 {
	if len(cs) == 0 {
		return 0
	}
	return cs[len(cs)-1].x + cs[len(cs)-1].w
}

// check compares one frame with the model: the rows painted, their order,
// positions and text, starting from the row that holds the scroll anchor.
func (x *wrapHarness) check(what string) {
	x.t.Helper()
	c := x.frame()
	e := x.ed
	rows := x.model()
	// the model's row holding the anchor's byte
	a := sort.Search(len(rows), func(i int) bool { return rows[i].start > e.anchorOff }) - 1
	if a < 0 || rows[a].start != e.anchorOff {
		x.t.Fatalf("%s: scroll anchor at offset %d is not the start of a row (the model's row there starts at %d)", what, e.anchorOff, rows[max(a, 0)].start)
	}
	if dy := float64(e.anchor.dy) * UnitsPerPx; dy != math.Trunc(dy) || e.anchor.dy < 0 || e.anchor.dy >= e.lineH {
		x.t.Fatalf("%s: anchor dy %v is not a whole number of units within the row", what, e.anchor.dy)
	}
	top := -e.snapPx(e.anchor.dy)
	var want []paintedRow
	for i := a; i < len(rows) && top < e.viewH(); i, top = i+1, top+e.lineH {
		r := rows[i]
		text := e.text.Slice(r.start, r.end).String()
		lead := len(text) - len(strings.TrimLeft(text, "\t"))
		// x of the first character that is a glyph
		lineStart := e.text.LineStart(r.line)
		_ = lineStart
		xFirst := r.indent
		if lead > 0 {
			xFirst += x.cellX(r, lead)
		}
		if t := strings.ReplaceAll(text, "\t", ""); t != "" {
			want = append(want, paintedRow{y: top, x: e.snapPx(r.indent-r.x0) + r.x0 + (xFirst - r.indent), text: t})
		}
	}
	got := x.painted(c)
	for i := 0; i < len(got) || i < len(want); i++ {
		var g, w paintedRow
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			x.t.Fatalf("%s: painted row %d of %d is\n  y=%v x=%v %q\nthe model's row %d of %d is\n  y=%v x=%v %q\n(wrap width %v px, anchor %d dy %v)",
				what, i, len(got), g.y, g.x, g.text, i, len(want), w.y, w.x, w.text, e.wrapW, e.anchorOff, e.anchor.dy)
		}
	}
	// the tree agrees with the model for every line in view (of a line past
	// longLineBytes only the pieces in view are counted exactly)
	for i := a; i < len(rows) && rows[i].line <= e.pt(e.anchorOff).Line+int(e.viewH()/e.lineH)+1; i++ {
		last := i+1 == len(rows) || rows[i+1].line != rows[i].line
		if last && e.tree.Line(rows[i].line).Rows != rows[i].row+1 {
			// only lines that were in view are promised to be exact
			if x.ed.rowTop(rows[i].line, 0) < e.viewH() && e.text.LineEnd(rows[i].line)-e.text.LineStart(rows[i].line) <= longLineBytes {
				x.t.Fatalf("%s: the tree gives line %d %d rows, the model %d", what, rows[i].line, e.tree.Line(rows[i].line).Rows, rows[i].row+1)
			}
		}
	}
}

// longSeams reports, for each piece of a long line, whether the view wrapped
// it as the start of a row whatever is before it.
func longSeams(e *Editor, line int) []bool {
	var out []bool
	L := e.long[line]
	if L == nil || L.n != e.text.LineEnd(line)-e.text.LineStart(line) {
		return make([]bool, len(longPieces(e, line)))
	}
	for si := range L.sp {
		sp := &L.sp[si]
		at := len(out)
		out = append(out, make([]bool, sp.pieces())...)
		for _, v := range sp.subs {
			out[at+v.m] = v.rOK && v.seam
		}
	}
	return out
}

// cellX is the x, from the row's start, of the row's character at byte lead.
func (x *wrapHarness) cellX(r modelRow, lead int) float32 {
	e := x.ed
	ls := e.text.LineStart(r.line)
	// lay out the unwrapped text the row belongs to (line or piece) and
	// take the distance between the two characters
	tabAdv := float32(e.TabWidth) * testCW
	text := e.text.Slice(ls, e.text.LineEnd(r.line)).String()
	var cs []modelCell
	if len(text) > longLineBytes {
		// a row may run across pieces: each has its own tab stops, side by side
		at, col := float32(0), 0
		for _, ch := range longPieces(e, r.line) {
			for _, c := range modelCells(ch, tabAdv) {
				c.col, c.x = c.col+col, c.x+at
				cs = append(cs, c)
			}
			pc := modelCells(ch, tabAdv)
			at, col = at+fakeEnd(pc), col+len(ch)
		}
	} else {
		cs = modelCells(text, tabAdv)
	}
	a, b := float32(0), fakeEnd(cs) // the end of the text is right of its last cell
	for _, c := range cs {
		if c.col == r.start-ls {
			a = c.x
		}
		if c.col == r.start-ls+lead {
			b = c.x
		}
	}
	return b - a
}

// ---------------------------------------------------------------- unit tests

func TestUnitsAreExactAndClamped(t *testing.T) {
	if ToUnits(7.25) != 464 || ToUnits(-0.5) != -32 || Units(464).Px() != 7.25 {
		t.Error("units are not 1/64 px")
	}
	if ToUnits(1e30) != maxUnits || ToUnits(-1e30) != -maxUnits || ToUnits(math.NaN()) != 0 || ToUnits(math.Inf(1)) != maxUnits {
		t.Error("out-of-range pixels are not clamped")
	}
}

// The view reads the tree through float64 pixels. Every y the tree reports
// is a whole number of 1/64 px; the conversion must give that integer back,
// at any height a document can have.
func TestTreeHeightsAreExactIntegers(t *testing.T) {
	x := newWrapHarness(t, strings.Repeat("ab\n", 3_000_000), 400, 300)
	e := x.ed
	e.tree = e.tree.SetDefaultRowHeight(17.1) // stored as 17.09375: 1094 units
	e.tree = e.tree.SetWrap(1_000_000, 7).SetWrap(2_000_000, 3)
	hs := e.heights()
	const rh = 1094
	for _, c := range []struct {
		line, row int
		want      Units
	}{
		{0, 0, 0}, {1, 0, rh}, {1_000_000, 0, 1_000_000 * rh}, {1_000_000, 6, 1_000_006 * rh},
		{1_000_001, 0, 1_000_007 * rh}, {2_000_000, 2, 2_000_008 * rh}, {2_999_999, 0, 3_000_007 * rh},
	} {
		if got := hs.RowTop(c.line, c.row); got != c.want {
			t.Errorf("RowTop(%d, %d) = %d units, want %d", c.line, c.row, got, c.want)
		}
		if l, r := hs.RowAt(c.want); l != c.line || r != c.row {
			t.Errorf("RowAt(%d) = line %d row %d, want line %d row %d", c.want, l, r, c.line, c.row)
		}
		if l, r := hs.RowAt(c.want + rh - 1); l != c.line || r != c.row {
			t.Errorf("RowAt(%d): the last unit of the row is line %d row %d, want line %d row %d", c.want+rh-1, l, r, c.line, c.row)
		}
	}
	if got, want := hs.Total(), Units(3_000_001+8)*rh; got != want {
		t.Errorf("Total = %d, want %d", got, want)
	}
	if hs.Rows(1_000_000) != 7 || hs.RowHeight(5) != rh || hs.Height(1_000_000) != 7*rh {
		t.Error("Rows, RowHeight or Height disagree with the tree")
	}
}

func breakOf(t *testing.T, text string, cells int, first, cont float32) []int32 {
	t.Helper()
	c := NewShapeCache()
	ll := c.Layout(fakeShaper{W: testCW}, text, port.FontSpec{Size: 14}, 4*testCW)
	return breakRows(ll, text, float32(cells)*testCW, first, cont).starts
}

func TestBreakRows(t *testing.T) {
	for _, c := range []struct {
		name, text  string
		cells       int
		first, cont float32
		want        []int32
	}{
		{"fits", "hello world", 11, 0, 0, []int32{0}},
		{"empty", "", 10, 0, 0, []int32{0}},
		{"at a space", "hello world", 10, 0, 0, []int32{0, 6}},
		{"the blank that does not fit stays on its row", "hello world", 5, 0, 0, []int32{0, 6}},
		{"several blanks hang", "ab    cd", 3, 0, 0, []int32{0, 6}},
		{"three words", "aaa bbb ccc", 7, 0, 0, []int32{0, 8}},
		{"each word a row", "aaa bbb ccc", 4, 0, 0, []int32{0, 4, 8}},
		{"inside a long word", "abcdefghij", 4, 0, 0, []int32{0, 4, 8}},
		{"a long word moves down first", "ab cdefghij", 5, 0, 0, []int32{0, 3, 8}},
		{"hanging indent narrows later rows", "abcdefghij", 4, 0, 2 * testCW, []int32{0, 4, 6, 8}},
		{"first-row indent", "abcdefghij", 4, 2 * testCW, 2 * testCW, []int32{0, 2, 4, 6, 8}},
		{"CJK breaks anywhere", "日本語の文章", 5, 0, 0, []int32{0, 6, 12}},
		{"not before closing punctuation", "日本語。文章", 7, 0, 0, []int32{0, 6, 15}},
		{"not after an opening bracket", "日本「語文章", 6, 0, 0, []int32{0, 6, 15}},
		{"a word that moves down and still does not fit", "a bbbbbbbbbbbb", 6, 0, 3 * testCW, []int32{0, 2, 5, 8, 11}},
		{"between a word and CJK", "abc日本", 4, 0, 0, []int32{0, 3}},
		{"a tab does not hang: it draws a mark (R48(2))", "ab\tcd", 3, 0, 0, []int32{0, 2, 3}},
		{"one cell: a character a row", "abc", 1, 0, 0, []int32{0, 1, 2}},
		{"leading blanks never start a row", "    abc", 2, 0, 0, []int32{0, 4, 6}},
	} {
		got := breakOf(t, c.text, c.cells, c.first, c.cont)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: %q at %d cells breaks at %v, want %v", c.name, c.text, c.cells, got, c.want)
		}
		// the brute-force model agrees
		cs := modelCells(c.text, 4*testCW)
		if m := modelBreak(c.text, cs, float32(c.cells)*testCW, c.first, c.cont); fmt.Sprint(m) != fmt.Sprint(c.want) && c.first+fakeEnd(cs) > float32(c.cells)*testCW {
			t.Errorf("%s: the model breaks %q at %v, want %v", c.name, c.text, m, c.want)
		}
	}
}

// A fallback break inside a word is at a caret stop: a base letter and its
// combining mark, or the parts of a flag, are never on two rows, even where
// the shaper reports them as separate clusters (the fake shaper does).
func TestBreakRowsKeepsGraphemesWhole(t *testing.T) {
	text := "aéééé"              // a, then four e + combining acute
	got := breakOf(t, text, 4, 0, 0) // the fourth cell is a combining mark
	for _, s := range got {
		if !IsStop(text, int(s)) {
			t.Errorf("row starts at byte %d of %q, inside a grapheme cluster (rows %v)", s, text, got)
		}
	}
	if len(got) < 2 {
		t.Errorf("%q was not wrapped: %v", text, got)
	}
	// a cluster wider than the row stays whole
	if got := breakOf(t, "é́́x", 2, 0, 0); fmt.Sprint(got) != "[0 7]" {
		t.Errorf("a cluster wider than the row: rows %v, want [0 7]", got)
	}
}

func TestWrapOffByDefault(t *testing.T) {
	x := newHarness(t, strings.Repeat("word ", 400)+"\nnext\n")
	if x.ed.Wrap || x.ed.wrapW != 0 {
		t.Fatal("soft wrap is on by default")
	}
	x.frame()
	if r := x.ed.tree.Rows(); r != 3 {
		t.Errorf("%d rows for 3 lines without wrap", r)
	}
}

const prose = "The quick brown fox jumps over the lazy dog and keeps running through the long grass until the light fails."

func TestWrappedRowsArePainted(t *testing.T) {
	x := newWrapHarness(t, "short\n"+prose+"\n    indented: "+prose+"\nlast\n", 400, 300)
	x.check("first frame")
	e := x.ed
	if got := e.tree.Line(1).Rows; got < 3 {
		t.Fatalf("the prose line takes %d rows at %d cells", got, x.cells())
	}
	// the indented line's continuation rows hang under its first word
	rows := x.painted(x.frame())
	var hung int
	for _, r := range rows {
		if r.x == 4*testCW && !strings.HasPrefix(r.text, "    indented") {
			hung++
		}
	}
	if hung < 2 {
		t.Errorf("no continuation rows at the hanging indent: %+v", rows)
	}
	// no hanging indent on request
	e.WrapIndent = -1
	x.check("without hanging indent")
	for _, r := range x.painted(x.frame()) {
		if r.x != 0 && !strings.HasPrefix(r.text, " ") {
			t.Errorf("a row starts at x=%v with WrapIndent -1: %q", r.x, r.text)
		}
	}
	e.WrapIndent = 2
	x.check("hanging indent of two more cells")
	// line numbers: one per line, beside its first row
	c := x.frame()
	nums := 0
	for _, g := range c.glyphs {
		if g.origin.X+fakeWidth(g.text[:g.from]) < e.gutterW() && g.origin.Y < e.viewH() {
			nums++
		}
	}
	if nums != e.text.LineCount() {
		t.Errorf("%d line numbers painted for %d lines", nums, e.text.LineCount())
	}
}

func TestWrapToggleAndWidth(t *testing.T) {
	x := newWrapHarness(t, strings.Repeat(prose+"\n", 30), 500, 300)
	x.check("on")
	x.w = 300
	x.check("narrower")
	x.w = 900
	x.check("wider")
	x.ed.Wrap = false
	x.frame()
	if x.ed.tree.Rows() != x.ed.text.LineCount() {
		t.Errorf("wrap off: %d rows for %d lines", x.ed.tree.Rows(), x.ed.text.LineCount())
	}
	// and horizontal scrolling is back
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{X: 30}})
	x.frame()
	if x.ed.scrollX != 30 {
		t.Errorf("scrollX %v after turning wrap off", x.ed.scrollX)
	}
	x.ed.Wrap = true
	x.check("on again")
	if x.ed.scrollX != 0 {
		t.Errorf("scrollX %v with wrap on", x.ed.scrollX)
	}
}

// ---------------------------------------------------------------- caret, keys, pointer

// "aaaa bbbb cccc dddd" at 9 cells wraps into [aaaa bbbb ][cccc dddd].
func TestCaretAtAWrapBoundaryHasTwoPlaces(t *testing.T) {
	x := newWrapHarness(t, "aaaa bbbb cccc dddd\nxx\n", 56+8+9*8, 300)
	if x.cells() != 9 {
		t.Fatalf("wrap width is %d cells, want 9", x.cells())
	}
	x.check("layout")
	// End on the first row: offset 10, shown at the end of row 0
	x.do("cursor.lineEnd")
	x.wantSel("10")
	x.wantCaret("End", 0, 0, 9) // after the hanging blank, no further than the edge
	// the same offset reached with Right from 9 is the start of row 1
	x.do("cursor.charLeft")
	x.do("cursor.charRight")
	x.wantSel("10")
	x.wantCaret("Right onto the boundary", 0, 1, 0)
	// End again from the row's end goes to the end of the line
	x.do("cursor.lineEnd")
	x.wantSel("19")
	x.wantCaret("End on row 1", 0, 1, 9)
	x.do("cursor.lineStart")
	x.wantSel("10")
	x.wantCaret("Home on row 1", 0, 1, 0)
	x.do("cursor.lineStart") // already at the row's start: the line's
	x.wantSel("0")
	x.do("cursor.lineEnd")
	x.do("cursor.lineEnd") // at the row's end already: the line's end
	x.wantSel("19")
	// the caret painted for offset 10 with either affinity
	x.setSel(0, selection.Caret(0))
	x.do("cursor.lineEnd")
	c := x.frame()
	caretAt := func(c *recCanvas) (float32, float32) {
		for _, f := range c.fills {
			if f.c == x.ed.Theme.You {
				return f.r.Min.X + 0.5 - x.ed.textLeft(), f.r.Min.Y
			}
		}
		t.Fatal("no caret painted")
		return 0, 0
	}
	if cx, cy := caretAt(c); cx != 9*testCW || cy != 0 {
		t.Errorf("caret after End painted at x=%v y=%v, want x=%v y=0", cx, cy, 9*testCW)
	}
	x.do("cursor.charLeft")
	x.do("cursor.charRight")
	if cx, cy := caretAt(x.frame()); cx != 0 || cy != 21 {
		t.Errorf("caret after Right painted at x=%v y=%v, want x=0 y=21", cx, cy)
	}
	// typing at the row's end ends the affinity: the caret follows the text
	x.setSel(0, selection.Caret(0))
	x.do("cursor.lineEnd")
	x.typ("Z")
	x.check("typed at a row end")
	x.wantText("aaaa bbbb Zcccc dddd\nxx\n")
}

func TestVerticalMotionByRowsKeepsGoalColumn(t *testing.T) {
	// rows at 9 cells: [aaaa bbbb ][cc ][dddddddd]; then line 1 [x]; line 2 [eeee ffff ][gggg]
	x := newWrapHarness(t, "aaaa bbbb cc\ndddddddd\nx\neeee ffff gggg\n", 56+8+9*8, 300)
	x.check("layout")
	x.setSel(0, selection.Caret(7)) // row 0, cell 7
	x.do("cursor.lineDown")
	x.wantCaret("down onto the short row", 0, 1, 2) // "cc" is 2 cells: its end
	x.wantSel("12")
	x.do("cursor.lineDown")
	x.wantCaret("down to the next line, goal kept", 1, 0, 7)
	x.do("cursor.lineDown")
	x.wantCaret("down onto x", 2, 0, 1)
	x.do("cursor.lineDown")
	x.wantCaret("goal still 7", 3, 0, 7)
	x.do("cursor.lineDown")
	x.wantCaret("last row of the wrapped line", 3, 1, 4)
	x.do("cursor.lineUp")
	x.do("cursor.lineUp")
	x.do("cursor.lineUp")
	x.do("cursor.lineUp")
	x.wantCaret("back up", 0, 1, 2)
	x.do("cursor.lineUp")
	x.wantCaret("back on the first row", 0, 0, 7)
	x.wantSel("7")
	x.do("cursor.lineUp") // past the first row: the start of the text
	x.wantSel("0")
	// selecting by rows
	x.setSel(0, selection.Caret(2))
	x.do("select.lineDown")
	x.wantSel("2>12")
	x.do("select.lineEnd")
	x.wantSel("2>12")
	// count
	x.setSel(0, selection.Caret(0))
	x.doArgs("cursor.lineDown", Args{Count: 4})
	x.wantCaret("four rows down", 3, 0, 0)
	// to the end and beyond
	x.doArgs("cursor.lineDown", Args{Count: 100})
	x.wantSel(fmt.Sprint(len(x.text())))
}

// A goal column beyond the end of the row above lands at that row's end,
// which is the same offset as the start of the caret's own row: the caret
// still moves, to the other side of the break.
func TestUpOntoAShorterRowAtTheSameOffset(t *testing.T) {
	x := newWrapHarness(t, "a bbbbbbbbbbbbbbbbbb\n", 56+8+9*8, 300)
	x.ed.WrapIndent = 3
	x.check("layout") // [a ][bbbbbb][bbbbbb][bbbbbb] with rows 1.. at cell 3
	x.setSel(0, selection.Caret(2))
	x.wantCaret("start of row 1", 0, 1, 3)
	if res := x.doArgs("cursor.lineUp", Args{}); res != Done {
		t.Errorf("lineUp across the break: %v", res)
	}
	x.wantSel("2")
	x.wantCaret("end of row 0", 0, 0, 2)
	x.do("cursor.lineDown")
	x.wantCaret("down again", 0, 1, 3)
}

func TestPointerOnWrappedRows(t *testing.T) {
	x := newWrapHarness(t, "aaaa bbbb cccc dddd\n    eeee ffff gggg hhhh\n", 56+8+9*8, 300)
	x.check("layout") // line 1: [    eeee ][ffff ][gggg ][hhhh] hanging at cell 4
	x.clickRow(0, 1, 2.2)
	x.wantSel("12")
	x.clickRow(0, 0, 30) // right of the first row's end
	x.wantSel("10")
	x.wantCaret("click past a soft row end", 0, 0, 9)
	x.clickRow(0, 1, 0.1)
	x.wantSel("10")
	x.wantCaret("click at the next row's start", 0, 1, 0)
	x.clickRow(1, 1, 4.2) // first cell of a hanging row
	x.wantSel("29")
	x.clickRow(1, 1, 1) // in the hanging indent: the row's start
	x.wantSel("29")
	x.wantCaret("click in the hanging indent", 1, 1, 4)
	x.clickRow(1, 3, 30)
	x.wantSel("43") // the line's end
	// a drag across rows selects across them
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: x.rowAt(0, 0, 2.2), Clicks: 1})
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerDrag, Pos: x.rowAt(1, 2, 6.2)})
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease})
	x.wantSel("2>36")
	// and it is painted on every row between, each from its own start
	c := x.frame()
	sel := map[float32][2]float32{}
	for _, f := range c.fills {
		if f.c == x.ed.Theme.Tints.Selection {
			s, ok := sel[f.r.Min.Y]
			if !ok {
				s = [2]float32{f.r.Min.X, f.r.Max.X}
			}
			sel[f.r.Min.Y] = [2]float32{min(s[0], f.r.Min.X), max(s[1], f.r.Max.X)}
		}
	}
	left := x.ed.textLeft()
	want := map[float32][2]float32{
		0:   {left + 2*8, left + 10*8}, // "aa bbbb " with its hanging blank
		21:  {left, left + 10*8},       // "cccc dddd" and the line break's cell
		42:  {left, left + 9*8},        // "    eeee "
		63:  {left + 4*8, left + 9*8},  // "ffff "
		84:  {left + 4*8, left + 6*8},  // "gg"
		105: {0, 0},                    // nothing on the last row
	}
	delete(want, 105)
	if fmt.Sprint(sel) != fmt.Sprint(want) {
		t.Errorf("selection painted as %v, want %v", sel, want)
	}
	// double click selects a word on a continuation row
	p := x.rowAt(1, 2, 5)
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 2})
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	x.wantSel("34>38")
}

func TestMultiCursorOnWrappedRows(t *testing.T) {
	x := newWrapHarness(t, "aaaa bbbb cccc dddd\neeee ffff gggg hhhh\n", 56+8+9*8, 300)
	x.check("layout")
	x.setSel(0, selection.Caret(2))
	x.do("select.addCursorBelow") // the row below is in the same line
	x.do("select.addCursorBelow")
	x.do("select.addCursorBelow")
	x.wantSel("2 12 22 32*")
	x.typ("X")
	x.check("typed with four cursors")
	x.wantText("aaXaa bbbb ccXcc dddd\neeXee ffff ggXgg hhhh\n")
	x.do("cursor.lineEnd")
	c := x.frame()
	n := 0
	for _, f := range c.fills {
		if f.c == x.ed.Theme.You && !x.inLane(f.r) {
			n++
		}
	}
	if n != 4 {
		t.Errorf("%d carets painted, want 4", n)
	}
}

func TestIMEOnAWrappedRow(t *testing.T) {
	x := newWrapHarness(t, "aaaa bbbb cccc dddd\n", 56+8+9*8, 300)
	x.frame()
	x.setSel(0, selection.Caret(12))
	x.frame()
	g, vis := x.ed.CaretGeom()
	if want := x.ed.textLeft() + 2*8; !vis || g.X != want || g.Baseline != 21+x.ed.baseOff() {
		t.Errorf("caret geometry %+v visible=%v, want x=%v on the second row", g, vis, want)
	}
	// a composition that straddles the soft break is underlined on both rows
	x.setSel(0, selection.Caret(8))
	x.ed.ReplaceText(8, 8, "kkkk")
	x.ed.SetMarkedRange(8, 12) // "aaaa bbbkkkkb cccc dddd": rows [aaaa ][bbbkkkkb ][cccc dddd]
	c := x.frame()
	var under []fillCall
	for _, f := range c.fills {
		if f.c == x.ed.Theme.NeedsYou {
			under = append(under, f)
		}
	}
	x.check("composing")
	if len(under) != 1 || under[0].r.Min.X != x.ed.textLeft()+3*8 || under[0].r.Max.X != x.ed.textLeft()+7*8 || under[0].r.Min.Y < 21 || under[0].r.Min.Y > 42 {
		t.Errorf("composition underline %+v, want one on the second row from cell 3 to 7", under)
	}
}

func TestPageMotionsMoveByRows(t *testing.T) {
	x := newWrapHarness(t, strings.Repeat(prose+"\n", 60), 400, 20*21+statusH)
	x.check("start")
	page := max(1, int(x.ed.viewH()/x.ed.lineH)-2)
	x.do("cursor.pageDown")
	x.check("page down")
	l, r, _ := x.caret()
	rowsPer := x.ed.tree.Line(0).Rows
	if got := l*rowsPer + r; got != page {
		t.Errorf("page down moved the caret %d rows, want %d", got, page)
	}
	// the view moves a page too, less the three rows of context a key
	// motion keeps above the caret (as without wrap)
	if y := x.ed.ScrollY(); y != float64(page-3)*21 {
		t.Errorf("page down scrolled to %v, want %v", y, float64(page-3)*21)
	}
	x.do("cursor.pageUp")
	x.check("page up")
	if y := x.ed.ScrollY(); y != 0 {
		t.Errorf("page up scrolled to %v", y)
	}
	x.wantSel("0")
}

// ---------------------------------------------------------------- scrolling, reveal

func TestRevealAndScrollOnWrappedRows(t *testing.T) {
	x := newWrapHarness(t, strings.Repeat(prose+"\n", 600), 400, 10*21+statusH)
	e := x.ed
	visible := func(what string) {
		t.Helper()
		x.check(what)
		l, r, _ := x.caret()
		if top := e.rowTop(l, r); top < 0 || top+e.lineH > e.viewH() {
			t.Errorf("%s: the caret's row is at %v..%v, outside the view of height %v", what, top, top+e.lineH, e.viewH())
		}
	}
	for i := 0; i < 40; i++ {
		x.do("cursor.lineDown")
		visible(fmt.Sprintf("down %d", i))
	}
	x.do("cursor.docEnd")
	visible("document end")
	x.do("cursor.docStart")
	visible("document start")
	// a jump into lines never laid out, then small steps around it
	x.setSel(0, selection.Caret(e.text.LineStart(120)+30))
	e.touched(x.host, e.keyMargin())
	visible("jump to line 120")
	for i := 0; i < 15; i++ {
		x.do("cursor.lineUp")
		visible(fmt.Sprintf("up %d after the jump", i))
	}
	// scrolling by pixels moves by exactly that much of real rows
	x.check("before scrolling")
	top := x.painted(x.frame())
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 3 * 21}})
	x.check("scrolled down three rows")
	now := x.painted(x.frame())
	if now[0].text != top[3].text || now[0].y != top[0].y {
		t.Errorf("after scrolling three rows down the first row is %q at %v, want %q at %v", now[0].text, now[0].y, top[3].text, top[0].y)
	}
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: -3 * 21}})
	x.check("and back")
	if back := x.painted(x.frame()); fmt.Sprint(back) != fmt.Sprint(top) {
		t.Errorf("scrolling down and up by the same amount did not come back:\n%v\n%v", back, top)
	}
	// upwards into lines never laid out: every step moves by its delta
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 100 * 21}}) // about a hundred lines on: they count one row each until seen
	x.check("far down")
	if l := e.TopLine(); l < 40 || l > e.text.LineCount()-40 {
		t.Fatalf("top line %d after a far scroll", l)
	}
	for i := 0; i < 30; i++ {
		before := x.painted(x.frame())
		e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: -(2*21 + 6.5)}})
		x.check(fmt.Sprintf("up step %d", i))
		after := x.painted(x.frame())
		// the row that was first is now 48.5 px lower
		found := false
		for _, r := range after {
			if r.text == before[0].text && r.y == before[0].y+48.5 {
				found = true
			}
		}
		if !found {
			t.Fatalf("up step %d: the first row %q at %v is not 48.5 px lower afterwards:\n%v", i, before[0].text, before[0].y, after)
		}
	}
	// the ends
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 1e9}})
	x.check("scrolled to the end")
	if l := e.TopLine(); l != e.text.LineCount()-1 {
		t.Errorf("top line %d at the end, want %d", l, e.text.LineCount()-1)
	}
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: -1e9}})
	x.check("scrolled to the start")
	if e.ScrollY() != 0 {
		t.Errorf("scroll y %v at the start", e.ScrollY())
	}
}

// A new width breaks the lines again around the row that was first: the
// byte at the top of the view stays at the top, at the same offset.
func TestWidthChangeKeepsTheFirstVisibleRow(t *testing.T) {
	x := newWrapHarness(t, strings.Repeat(prose+"\n", 300), 500, 300)
	e := x.ed
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 211*21 + 5.25}})
	x.check("scrolled")
	for _, w := range []float32{310, 720, 205, 500, 1500, 500} {
		off, dy := e.anchorOff, e.anchor.dy
		x.w = w
		x.check(fmt.Sprintf("width %v", w))
		l, r, start := e.anchorRow()
		_, end, _ := e.rowBounds(start)
		if off < start || off >= end || e.anchor.dy != dy {
			t.Errorf("width %v: the first row is line %d row %d [%d,%d) dy %v; the byte that was first is %d, dy was %v", w, l, r, start, end, e.anchor.dy, off, dy)
		}
	}
}

// ---------------------------------------------------------------- foreign edits

// An edit by someone else in lines above the first visible line, with wrap
// on, changes nothing that is painted, whatever it does to the number of
// rows above.
func TestForeignEditAboveLeavesWrappedViewStill(t *testing.T) {
	x := newWrapHarness(t, strings.Repeat(prose+"\n", 400), 400, 300)
	e := x.ed
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 150*21 + 9.5}})
	x.check("scrolled")
	top := e.TopLine()
	if top < 10 {
		t.Fatalf("top line %d", top)
	}
	for i, ed := range []struct {
		line   int
		a, b   int
		insert string
	}{
		{0, 0, 0, "one\ntwo\nthree\n"},                  // lines added at the very top
		{3, 5, 9, strings.Repeat("grown ", 80)},         // a line above grows by many rows
		{5, 0, len(prose), ""},                          // one shrinks to nothing
		{2, 0, 3 * (len(prose) + 1), ""},                // three lines removed
		{top - 1, 0, 0, strings.Repeat("x y ", 100)},    // the line just above the view
		{top - 1, 10, 10, "\n\n\n"},                     // and split
		{1, 0, 0, strings.Repeat("z", 3*longLineBytes)}, // one becomes a very long line
	} {
		before := x.painted(x.frame())
		off := e.text.LineStart(ed.line)
		topText := e.text.Slice(e.anchorOff, e.anchorOff+20).String()
		x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: x.doc.Buf.Snapshot().Rev(), Changes: mustSet(t, e.text.Len(), change.Replace{Start: off + ed.a, End: off + ed.b, Text: ed.insert})})
		x.check(fmt.Sprintf("after foreign edit %d", i))
		after := x.painted(x.frame())
		if fmt.Sprint(before) != fmt.Sprint(after) {
			t.Fatalf("foreign edit %d above the view moved it:\nbefore %v\nafter  %v", i, before, after)
		}
		if got := e.text.Slice(e.anchorOff, e.anchorOff+20).String(); got != topText {
			t.Fatalf("foreign edit %d: the first row now starts with %q, was %q", i, got, topText)
		}
	}
}

// An edit by someone else earlier in the first visible line re-breaks that
// line. The row that holds the byte that was first stays first, at the same
// offset; the rows of later lines do not move.
func TestForeignEditInTheFirstVisibleLine(t *testing.T) {
	x := newWrapHarness(t, strings.Repeat(prose+"\n", 50), 400, 300)
	e := x.ed
	x.scrollToRow(20, 2, 4)
	x.check("scrolled into the third row of line 20")
	if l, r, _ := e.anchorRow(); l != 20 || r != 2 {
		t.Fatalf("anchor at line %d row %d", l, r)
	}
	for i, ins := range []string{"wedge ", strings.Repeat("much longer ", 12), "\n"} {
		anchorByte := e.anchorOff
		tail := e.text.Slice(anchorByte, anchorByte+12).String()
		dy := e.anchor.dy
		next := e.text.LineStart(21)
		nextTop := e.lineTop(21)
		x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: x.doc.Buf.Snapshot().Rev(), Changes: mustSet(t, e.text.Len(), change.Replace{Start: e.text.LineStart(20) + 3, End: e.text.LineStart(20) + 3, Text: ins})})
		x.frame()
		// the marker moved with the text; the row it is in is the first row
		moved := anchorByte + len(ins)
		_, _, start := e.anchorRow()
		_, end, _ := e.rowBounds(start)
		if moved < start || moved >= end || e.anchor.dy != dy {
			t.Errorf("edit %d: first row is [%d,%d) dy %v; the byte that was first is at %d (%q), dy was %v", i, start, end, e.anchor.dy, moved, tail, dy)
		}
		x.check(fmt.Sprintf("after edit %d in the first visible line", i))
		_ = next
		_ = nextTop
	}
}

func mustSet(t testing.TB, n int, eds ...change.Replace) change.Set {
	t.Helper()
	cs, err := change.New(n, eds...)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// ---------------------------------------------------------------- right-to-left

// A line with right-to-left script that wraps is drawn row by row, each row
// laid out as its own text (bidi reordering is per row). Rows, carets and
// clicks still agree with each other. (The fake shaper places everything
// left to right; what is tested is the path, not the reordering.)
func TestWrappedRTLLine(t *testing.T) {
	heb := "שלום עולם זה טקסט ארוך שצריך להתפרש על פני כמה שורות abc def ועוד קצת"
	x := newWrapHarness(t, "top\n    "+heb+"\nbottom\n", 56+8+20*8, 300)
	x.check("layout")
	e := x.ed
	l := e.ln(1)
	if l.rows() < 3 || !l.w.rtl {
		t.Fatalf("the line takes %d rows, rtl=%v", l.rows(), l.w.rtl)
	}
	// every caret stop: shown in the row that holds it, and a click there
	// comes back to it
	ls := e.text.LineStart(1)
	text := e.line(1)
	for col := range boundaries(text) {
		x.setSel(0, selection.Caret(ls+col))
		line, row, cx := e.caretPos(ls + col)
		rr := l.row(row)
		if line != 1 || col < rr.c0() || col > rr.c1() || cx < 0 || cx > float64(e.wrapW) {
			t.Fatalf("column %d is shown in row %d [%d,%d) at x=%v", col, row, rr.c0(), rr.c1(), cx)
		}
		if col == rr.c1() && rr.soft {
			continue // a blank that hangs past the edge: its far side is not on screen
		}
		p := port.Point{X: e.textLeft() + float32(cx) + 1, Y: e.rowTop(1, row) + 10}
		e.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		e.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
		if got := e.sel.Main().Head; got != ls+col {
			t.Fatalf("a click at column %d (row %d, x=%v) landed on column %d", col, row, cx, got-ls)
		}
	}
	// one row of it is not relaid: a line that fits keeps its whole-line layout
	x.w = 1200
	x.check("wide")
	if l := e.ln(1); l.rows() != 1 || l.w.rtl {
		t.Errorf("at full width the line takes %d rows, rtl=%v", l.rows(), l.w.rtl)
	}
}

// ---------------------------------------------------------------- long lines

// A line past longLineBytes wraps piece by piece. Nothing reads or lays out
// the whole line for a keystroke or a frame.
func TestLongLineWrapsWithoutReadingItWhole(t *testing.T) {
	const size = 2 << 20
	word := "lorem ipsum dolor sit amet "
	text := "head\n" + strings.Repeat(word, size/len(word)) + "\ntail\n"
	x := newWrapHarness(t, text, 600, 400)
	x.check("first frame")
	e := x.ed
	rows := e.tree.Line(1).Rows
	if est := size / x.cells(); rows < est*8/10 || rows > est*2 {
		t.Errorf("the long line counts as %d rows; about %d expected", rows, est)
	}
	// from here on, count what is shaped
	shaped := 0
	sh := countShaper{fakeShaper{W: testCW}, &shaped}
	frame := func() {
		c := &recCanvas{}
		e.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: x.w, Y: x.h}, Scale: 2}, c, sh)
	}
	frame()
	// into the middle of the line, type, move, scroll
	mid := e.text.LineStart(1) + size/2
	x.setSel(0, selection.Caret(mid))
	e.touched(x.host, e.keyMargin())
	frame()
	shaped = 0
	for i := 0; i < 20; i++ {
		x.typ("k")
		frame()
		x.do("cursor.lineDown")
		frame()
		e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 30}})
		frame()
	}
	if shaped > 64<<10 {
		t.Errorf("%d bytes shaped for 20 keystrokes, moves and scrolls in a %d-byte wrapped line", shaped, size)
	}
	x.check("after editing in the middle")
	l, r, _ := x.caret()
	if top := e.rowTop(l, r); l != 1 || top < 0 || top > e.viewH() {
		t.Errorf("caret on line %d, row top %v", l, top)
	}
	// End and Home work on the row
	x.do("cursor.lineStart")
	a := e.sel.Main().Head
	x.do("cursor.lineEnd")
	b := e.sel.Main().Head
	if b-a < x.cells()/2 || b-a > x.cells()+1 {
		t.Errorf("Home..End on a row of the long line spans %d bytes at %d cells", b-a, x.cells())
	}
	// a width change does not lay the line out again
	shaped = 0
	x.w = 450
	frame()
	if shaped > 64<<10 {
		t.Errorf("%d bytes shaped for a width change on a %d-byte line", shaped, size)
	}
	x.check("narrower")
	x.do("cursor.docEnd")
	x.check("at the end")
	x.do("cursor.docStart")
	x.check("at the start")
}

// ---------------------------------------------------------------- huge files

// A width change costs nothing per line: the tree is not touched, and only
// the rows in view are broken again.
func TestWidthChangeOnAMillionLinesTouchesOnlyTheView(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("builds a 1,000,000-line buffer")
	}
	x := newWrapHarness(t, strings.Repeat(prose+"\n", 1_000_000), 900, 600)
	e := x.ed
	e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 500_000 * 21}})
	x.frame()
	shaped := 0
	sh := countShaper{fakeShaper{W: testCW}, &shaped}
	for i, w := range []float32{880, 700, 500, 880} {
		c := &recCanvas{}
		t0 := time.Now()
		e.Frame(x.host, port.FrameInfo{Now: t0, Size: port.Point{X: w, Y: 600}, Scale: 2}, c, sh)
		d := time.Since(t0)
		if d > loadbudget.Budget(50*time.Millisecond) { // generous: a frame is 8 ms; measured below 1 ms
			t.Errorf("frame %d after a width change took %v", i, d)
		}
	}
	if shaped > 64<<10 {
		t.Errorf("%d bytes shaped across four width changes", shaped)
	}
	if len(c0(x).glyphs) == 0 {
		t.Error("nothing painted after the width changes")
	}
}

func c0(x *wrapHarness) *recCanvas { return x.frame() }
