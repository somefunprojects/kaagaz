package view

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/view/mdstyle"
)

// Markdown tables shown as a grid (form 0, smaller promise, front
// 2026-12-01): in Prose Mode a GFM table with no caret in its lines draws
// each source line as one grid row, at that line's own height, in place of
// its text (a cell without its markup: gridText); a cell that does not fit
// is cut with an ellipsis. A caret in its
// lines (a press on the grid, keys, a jump) shows the source, as today. Never
// both. Heights never change on a flip, so nothing moves. A table with a
// line that would wrap, or a long line, or a word wider than its column can
// be, keeps its source and gets a read-only grid in a box under it (box.go),
// cells wrapped in their columns (front's ruling (b), 2026-12-01); a word
// wider than its column is cut with an ellipsis there, never wrapped
// mid-word (mdtable-grid, 2026-12-10). A table no grid is made for (in a
// list or a quote, too large, too many columns for the floor) gets one dim
// line under it saying why: never bare source with nothing said. Only a
// press on the grid reads its geometry (hitGrid); motions and Aim work on
// the source. Nothing is stored but a cache of grids by the table's text and
// the width, scale and faces; which tables show a grid is read from the
// carets.

const (
	gridMaxRows = 256  // a longer table shows its source
	gridCellMax = 2048 // bytes of a cell laid out; the rest is not shown (the cell ends in "…"), the source has it
	gridShapes  = 1024 // cells and lines a frame may lay out for grids (R102); the rest wait a frame, a table of more cells has none
)

// The dim line under a table that gets no grid.
const (
	gridWhyQuote = "table in a quote: source only"
	gridWhyList  = "table in a list: source only"
	gridWhyLarge = "table too large for a grid"
	gridWhyWide  = "table too wide for a grid"
	gridWhyWrap  = "table without wrap: source only"
)

// gridCell is one cell's text laid out and wrapped in its column.
type gridCell struct {
	text string
	ll   *LineLayout
	wr   *wrapInfo // its rows in its column (one, in place)
	x, w float32   // content x of the text's left edge, and the room it has
	cut  []cellCut // nil, or one per row: where a row cut short ends
	more bool      // the cell's text went on past gridCellMax: its last row ends in "…"
}

// cellCut is where a row of a cell is cut: its text is drawn up to column
// end, then an ellipsis at x (from the row's left edge). end < 0: whole.
type cellCut struct {
	end int
	x   float32
}

// gridBox is one table's grid: its rows (the header first), each as tall as
// its tallest cell, and the columns' box edges.
type gridBox struct {
	rows  [][]gridCell
	boxX  []float32
	boxed bool    // drawn in a box under the source, cells wrapped (a line of it wraps or is long)
	rowN  []int   // boxed: text rows of each grid row
	h     float32 // boxed: the box's height
	why   string  // no grid (no rows): the dim line said instead
}

// gridTab is one table of the text at grid.rev: its header and last line,
// and its grid once looked up (nil: no grid, source only).
type gridTab struct {
	first, last int
	b           *gridBox
	key         string // the grid's key in grid.boxes
	done        bool
	why         string // no grid, known from its lines: the dim line said instead
}

// note is the dim line said under t instead of a grid, if any.
func (t *gridTab) note() string {
	if t.why == "" && t.b != nil {
		return t.b.why
	}
	return t.why
}

// gridState is the editor's grid cache.
type gridState struct {
	rev    buffer.Rev
	heads  []int  // the tables' header lines at rev
	env    string // the width, scale and face the tabs' grids were looked up at
	tabs   []gridTab
	boxes  map[string]*gridBox
	used   map[string]bool
	shaped int
	frame  uint64
	more   bool // a grid waits for the next frame: Frame asks for one
	// review: a review item's editor (List.Tables): without Prose its
	// tables show as the box under their source, the ones the review marks
	// in no part (reviewTableOK); never in place, never a dim line. hold is
	// the item's TextItem.Loading: while it holds, no box.
	review bool
	hold   func(snap *buffer.Snapshot, from, to int) bool
}

// tablesOn reports whether this editor shows its Markdown tables as grids.
func (e *Editor) tablesOn() bool { return e.proseOn() || e.grid.review && e.mdActive() }

// gridTabAt is the table holding line i, if it can show a grid.
func (e *Editor) gridTabAt(i int) *gridTab {
	if !e.tablesOn() || e.wrapW < 0 || e.wrapW == 0 && e.Wrap || e.shaper == nil || e.lineH <= 0 || e.snap == nil || e.snap.Rev() != e.rev {
		return nil
	}
	g := &e.grid
	if g.tabs == nil || g.rev != e.rev {
		d := &e.Doc.md
		d.Update(e.snap)
		g.rev, g.tabs, g.heads, g.env = e.rev, []gridTab{}, []int{}, "" // non-nil: a text without tables is not walked again
		for k, n := 0, d.Lines(); k+1 < n; k++ {
			if l := d.Line(k); l.Kind == mdstyle.THead && d.Line(k+1).Kind == mdstyle.TDelim {
				last := k + 1
				for last+1 < n && d.Line(last+1).Kind == mdstyle.TRow {
					last++
				}
				t := gridTab{first: k, last: last}
				switch {
				case l.QuoteDepth() > 0:
					t.why = gridWhyQuote
				case !l.TopLevel():
					t.why = gridWhyList
				case last-k-1 > gridMaxRows || gridCellCount(k, last, e.line(k)) > gridShapes:
					t.why = gridWhyLarge
				}
				g.tabs = append(g.tabs, t)
				g.heads = append(g.heads, k)
				k = last
			}
		}
	}
	bf := e.gridFont()
	if env := fmt.Sprintf("%g %g %s %g %d %s %g %g %g %g %d %t", e.wrapW, e.scale, bf.Family, bf.Size, bf.Weight, e.Font.Family,
		e.Font.Size, e.lineH, e.charW, e.Theme.Space.Unit, e.TabWidth, e.proseOn()); env != g.env { // font bytes: reshape drops the grids
		g.env = env
		for k := range g.tabs {
			g.tabs[k].done = false
		}
	}
	if g.frame != e.cache.frame {
		g.frame, g.shaped = e.cache.frame, 0
		for k := range g.boxes {
			if !g.used[k] {
				delete(g.boxes, k)
			}
		}
		g.used = map[string]bool{}
	}
	if g.boxes == nil {
		g.boxes, g.used = map[string]*gridBox{}, map[string]bool{}
	}
	k := sort.Search(len(g.tabs), func(k int) bool { return g.tabs[k].last >= i })
	if k == len(g.tabs) || g.tabs[k].first > i {
		return nil
	}
	t := &g.tabs[k]
	if t.why != "" || e.wrapW == 0 { // wrap off: no width to fit a grid to (a dim line says so)
		return nil
	}
	if !t.done {
		t.b, t.key = e.lookupGrid(t.first, t.last)
		t.done = !g.more
	}
	g.used[t.key] = true
	if t.b == nil || t.b.why != "" {
		return nil
	}
	return t
}

// gridCellCount is the cells of the table on lines first..last (header
// line head); one of more than gridShapes has no grid.
func gridCellCount(first, last int, head string) int {
	return (last - first) * len(mdstyle.Cells(strings.TrimSuffix(head, "\r")))
}

// lookupGrid is the grid of the table on lines first..last, from the cache
// or laid out now; nil if it has none or must wait for a frame (grid.more).
func (e *Editor) lookupGrid(first, last int) (*gridBox, string) {
	g := &e.grid
	if last-first-1 > gridMaxRows {
		return nil, ""
	}
	lines := make([]string, 0, last-first)
	boxed := !e.proseOn() // outside Prose a line is its text: only the box
	for k := first; k <= last; k++ {
		boxed = boxed || e.text.LineEnd(k)-e.text.LineStart(k) > longLineBytes
		if k != first+1 {
			lines = append(lines, strings.TrimSuffix(e.line(k), "\r"))
		}
	}
	cells := gridCellCount(first, last, lines[0])
	if cells > gridShapes {
		return nil, "" // more cells than a frame lays out: no grid
	}
	key := g.env + "\x00" + e.line(first+1) + "\x00" + strings.Join(lines, "\n") // the delimiter row too: its width decides in place or boxed
	b, ok := g.boxes[key]
	if !ok {
		// What a table is charged (its cells and lines) is what it is checked
		// against; a table that alone costs more than a frame's budget (cells
		// within it, lines on top) is laid out first in a frame of its own.
		// Checked against the shape cache's count: a review's item editors
		// share one budget a frame, however many items show tables.
		if sh := e.cache.gridShaped; sh > 0 && sh+cells+last-first+1 > gridShapes {
			g.more = true
			return nil, ""
		}
		g.shaped += last - first + 1
		e.cache.gridShaped += last - first + 1     // the lines' layouts; buildGrid counts the cells
		for k := first; k <= last && !boxed; k++ { // a line that wraps: a grid row is one row, so a box
			boxed = e.layout(k).Width > e.wrapW
		}
		b = e.buildGrid(first, lines, boxed)
		g.boxes[key] = b
	}
	g.used[key] = true
	return b, key
}

// gridShown is the table whose grid line i shows: no caret is in the table's
// lines and no selection, find hit or comment touches its bytes (the grid
// draws none of them); a change mark (line tint, gutter bar) does not count.
func (e *Editor) gridShown(i int) *gridTab {
	if !e.proseOn() {
		return nil // a review item's table is never drawn in place (gridBoxes)
	}
	t := e.gridTabAt(i)
	if t == nil || t.b.boxed {
		return nil
	}
	a, z := e.text.LineStart(t.first), e.text.LineEnd(t.last)
	for j := sort.Search(len(e.rs), func(j int) bool { return e.rs[j].To() >= a }); j < len(e.rs) && e.rs[j].From() <= z; j++ {
		if r := e.rs[j]; !r.Empty() && r.To() > a || r.Head >= a && r.Head <= z {
			return nil
		}
	}
	if e.Decor != nil {
		for _, d := range e.Decor(e.snap, a, z+1) {
			// what is drawn on the text (a find hit, an underline, shown blanks, a
			// tail) needs the source; a change's line tint, bar and dot do not:
			// they draw beside or behind the grid row as beside any line
			if (d.Bg != 0 || d.Underline != 0 || d.Blanks || d.Tail != "") && meets(d, a, z) {
				return nil
			}
		}
	}
	if e.Marks != nil {
		for _, m := range e.Marks(e.snap, a, z+1) {
			if m.Block == 0 && m.From <= z && max(m.To, m.From+1) > a { // on the table's bytes, not the line after
				return nil
			}
		}
	}
	return t
}

// gridHit is the table whose grid the last frame drew on line i, if any: a
// press, and the drag after it until a frame shows the source, land in its
// cells.
func (e *Editor) gridHit(i int) *gridTab {
	for _, pl := range e.paintedLines {
		if pl.Line == i && pl.Grid {
			return e.gridTabAt(i)
		}
	}
	return nil
}

// gridLineH is the height line i of table t takes: its source row's.
func (e *Editor) gridLineH(t *gridTab, i int) float32 { return e.lineMetrics(i).rowH }

func gridRow(t *gridTab, i int) int {
	if i == t.first {
		return 0
	}
	return i - t.first - 1
}

// gridOff is where a press at content x on line i of a grid puts the
// caret: at the start of the text of the cell under x, in the source.
func (e *Editor) gridOff(t *gridTab, i int, x float64) int {
	ls := e.text.LineStart(i)
	if i == t.first+1 {
		return ls
	}
	s := strings.TrimSuffix(e.line(i), "\r")
	cs := gridCells(s, len(t.b.boxX)-1)
	c := 0
	for c+1 < len(cs) && x >= float64(t.b.boxX[c+1]) {
		c++
	}
	if len(cs) == 0 {
		return ls
	}
	return ls + cs[c][1]
}

// buildGrid lays out the table whose header is line first; lines are its
// rows without the delimiter row. A grid with why set and no rows if even
// the narrowest columns do not fit the pane.
func (e *Editor) buildGrid(first int, lines []string, boxed bool) *gridBox {
	g := &e.grid
	ncols := len(mdstyle.Cells(lines[0]))
	b := &gridBox{boxed: boxed}
	var nat, word []float32
	for k, s := range lines {
		line := first + k
		if k > 0 {
			line++
		}
		var row []gridCell
		inline := mdstyle.CellsInline(e.text.LineEnd(line)-e.text.LineStart(line), s)
		for c, r := range gridCells(s, ncols) {
			z, more := r[2], false
			if z-r[1] > gridCellMax { // bounded before any layout: what a cell costs never grows with its text
				z, _ = clusterAround(s, r[1]+gridCellMax)
				if z <= r[1] { // one cluster longer than the cap: cut it at a rune
					for z = r[1] + gridCellMax; !utf8.RuneStart(s[z]); z-- {
					}
				}
				more = true
			}
			text, spans := e.gridText(line, s, r[1], z, k == 0, inline)
			ll := e.gridLayout(text, spans, k == 0)
			g.shaped++
			e.cache.gridShaped++
			wd := cellWidths(ll, text)
			for len(nat) <= c {
				nat, word = append(nat, 5*e.charW), append(word, e.charW) // a column at least five characters wide, cut to no less than one
			}
			nat[c], word[c] = max(nat[c], wd[0]), max(word[c], wd[1])
			row = append(row, gridCell{text: text, ll: ll, more: more})
		}
		b.rows = append(b.rows, row)
	}
	pad := e.gridPad()
	f := e.gridFont()
	dots := e.cache.Get(e.shaper, "…", f).Width
	cols, cut, ok := fitCols(nat, word, e.wrapW-float32(len(nat))*2*pad, dots+e.charW)
	if !ok {
		return &gridBox{why: gridWhyWide}
	}
	boxed = boxed || cut // a word cut: a row of the grid may need more rows than its line has
	b.boxed = boxed
	b.boxX = make([]float32, len(cols)+1)
	for c, w := range cols {
		b.boxX[c+1] = e.snapPx(b.boxX[c] + w + 2*pad)
	}
	b.h = e.snapPx(e.lineH/2) + max(1, e.Theme.Space.Unit) // the caption's room above the grid
	for _, row := range b.rows {
		n := 1
		for c := range row {
			cl := &row[c]
			cl.x, cl.w = b.boxX[c]+pad, cols[c]
			if boxed {
				// Rows of right-to-left text are broken in the cell's
				// layout, not fitted shape by shape (fitRowsFont): no
				// shaping past the cells (R102); paintCellRow clips a row
				// that comes out wider to its column.
				breakCell(cl, cols[c], cols[c]-dots)
				n = max(n, cl.wr.rows())
			} else {
				cl.wr = &wrapInfo{width: cols[c], n: len(cl.text), starts: []int32{0}, x0: []float32{0}, tailCol: -1}
				if cl.ll.Width > cols[c] || cl.more {
					cl.cut = []cellCut{cellCutAt(cl, 0, len(cl.text), cols[c]-dots)}
				}
			}
		}
		b.rowN = append(b.rowN, n)
		b.h += float32(n) * e.lineH
	}
	return b
}

// gridBoxes is a box under each table whose grid does not fit its lines.
func (e *Editor) gridBoxes() []Box {
	prose := e.proseOn()
	if !prose && e.grid.hold != nil && e.snap != nil {
		if from, to := e.bounds(); e.grid.hold(e.snap, from, to) {
			return nil // loading: its blocks and marks are not known yet, nor its tables looked for
		}
	}
	if e.gridTabAt(-1); !e.tablesOn() || e.wrapW < 0 || e.wrapW == 0 && e.Wrap || e.shaper == nil || e.lineH <= 0 { // -1: brings the tables to this revision
		return nil
	}
	var out []Box
	for k := range e.grid.tabs {
		first, last := e.grid.tabs[k].first, e.grid.tabs[k].last
		if !prose && !e.reviewTableOK(first, last) {
			continue // its source, nothing said
		}
		if t := e.gridTabAt(first); t != nil && t.b.boxed {
			b := t.b
			out = append(out, Box{Key: "mdgrid:" + strconv.Itoa(first), At: e.text.LineStart(last), Height: b.h,
				Paint: func(c port.Canvas, s port.Shaper, r, vis port.Rect) { e.paintGridBox(c, b, r, vis) }})
		} else if why := e.grid.tabs[k].note(); prose && (why != "" || e.wrapW == 0) {
			if e.wrapW == 0 && e.grid.tabs[k].why == "" { // not a grid of another width's reason
				why = gridWhyWrap
			}
			out = append(out, Box{Key: "mdnote:" + strconv.Itoa(first), At: e.text.LineStart(last), Height: e.lineH,
				Paint: func(c port.Canvas, s port.Shaper, r, vis port.Rect) { e.paintGridNote(c, why, r, vis) },
				Dump:  func() []string { return []string{why} }})
		}
	}
	return out
}

// reviewTableOK reports whether a review item shows the table on lines
// first..last as the box: all of it in the window, no removed block on its
// lines or the line after (a deleted last row), and change bars on all of
// its lines or none (front, 2026-12-10). A comment's range is no change:
// the box stays under it, as under a find hit.
func (e *Editor) reviewTableOK(first, last int) bool {
	if e.windowed() && (e.win.Hide || first < e.win.First || last > e.win.Last) {
		return false
	}
	for _, b := range e.activeBlocks() {
		if b.Line >= first && b.Line <= last+1 {
			return false
		}
	}
	if e.Decor == nil {
		return true
	}
	z := e.text.LineEnd(min(last+1, e.text.LineCount()-1))
	decs := e.Decor(e.snap, e.text.LineStart(first), z+1)
	bars := 0
	for i := first; i <= last; i++ {
		ls, le := e.text.LineStart(i), e.text.LineEnd(i)
		for _, d := range decs {
			if d.Bar != 0 && d.Tick == decor.TickChange && meets(d, ls, le) { // a comment's bar is no change
				bars++
				break
			}
		}
	}
	for _, d := range decs {
		if d.Dot != 0 && d.From == d.To && meets(d, e.text.LineStart(first), z) { // lines only removed there (a replaced range's Dot is its bar's)
			return false
		}
	}
	return bars == 0 || bars == last-first+1
}

// paintGridNote draws the dim line said under a table instead of a grid;
// none of it above vis (under a band over the view's top).
func (e *Editor) paintGridNote(c port.Canvas, why string, r, vis port.Rect) {
	if r.Min.Y < vis.Min.Y {
		return
	}
	l := e.cache.Get(e.shaper, why, e.UIFont)
	m := e.shaper.FontMetrics(e.UIFont)
	base := e.snapPx(r.Min.Y + (e.lineH-(m.Ascent+m.Descent))/2 + m.Ascent)
	right := r.Max.X
	if e.hasLane() {
		right = min(right, e.size.X-laneZone(&e.Theme)) // short of the scrollbar's lane
	}
	c.PushClip(port.R(r.Min.X, r.Min.Y, right, r.Max.Y))
	c.Glyphs(l, 0, len(l.Text), port.Point{X: e.contentLeft(), Y: base}, e.Theme.Tertiary)
	c.Pop()
}

// paintGridBox draws boxed grid b into box r (vis is the text area in view):
// a caption, then the rows with their cells wrapped.
func (e *Editor) paintGridBox(c port.Canvas, b *gridBox, r, vis port.Rect) {
	x0 := e.contentLeft()
	div := max(1, e.Theme.Space.Divider)
	right := x0 + b.boxX[len(b.boxX)-1]
	y := r.Min.Y + e.snapPx(e.lineH/2) + max(1, e.Theme.Space.Unit)
	if cap := e.cache.Get(e.shaper, "read-only view of the table above", e.UIFont); y > vis.Min.Y {
		m := e.shaper.FontMetrics(e.UIFont)
		c.Glyphs(cap, 0, len(cap.Text), port.Point{X: x0, Y: e.snapPx(y - m.Descent - div)}, e.Theme.Tertiary)
	}
	f := e.proseMet[proseBody]
	f.font = e.gridFont()
	c.Fill(port.R(x0, y, right, y+div), e.Theme.Hairline)
	for k, row := range b.rows {
		h := float32(b.rowN[k]) * e.lineH
		if y < vis.Max.Y && y+h > vis.Min.Y {
			if k == 0 {
				c.Fill(port.R(x0, y, right, y+h), e.Theme.Panel)
			}
			for _, bx := range b.boxX {
				c.Fill(port.R(e.snapPx(x0+bx), y, e.snapPx(x0+bx)+div, y+h), e.Theme.Hairline)
			}
			ff := f.font
			if k == 0 {
				ff.Weight = 700 // the header, as its cells were laid out (gridLayout)
			}
			for i := range row {
				for j := range row[i].wr.rows() {
					ry := y + float32(j)*e.lineH
					if ry >= vis.Max.Y || ry+e.lineH <= vis.Min.Y {
						continue // a row of the cell out of view: not laid out (R102)
					}
					e.paintCellRow(c, &row[i], j, x0+row[i].x, ry+f.baseOff, ry, ry+e.lineH, ff)
				}
			}
			rule := e.Theme.Hairline
			if k == 0 {
				rule = e.Theme.ControlBorder
			}
			c.Fill(port.R(x0, y+h-div, right, y+h), rule)
		}
		y += h
	}
}

func (e *Editor) gridColor(st Style) port.Color {
	if st == StyleMarkup {
		return e.Theme.LineNumber
	}
	return e.Theme.Style(st)
}

// gridFont is the grid's face: prose body text in the theme's current
// interface family (a theme change that keeps the bytes does not reset
// the prose metrics).
func (e *Editor) gridFont() port.FontSpec {
	f := e.proseMet[proseBody].font
	f.Family = e.proseBodyFamily()
	return f
}

func (e *Editor) gridPad() float32 { return e.snapPx(max(e.charW*0.75, 1)) }

// gridText is text [a, b) of table line s (line k of the text) as a grid
// cell shows it, with its styles from 0: the bytes the inline parser marks
// as markup (a code span's backticks, an escape's backslash, emphasis and
// link marks) are dropped, and so is the backslash of an escaped pipe in
// code (the cells are split so). A pipe between cells merged into the last
// column (gridCells) stays. The source keeps them all. A line the inline
// styles skip (!inline: too long, or too many pipes, mdstyle.CellsInline)
// has its cells styled one by one, head in the header.
func (e *Editor) gridText(k int, s string, a, b int, head, inline bool) (string, []mdstyle.Span) {
	var spans []mdstyle.Span
	if !inline {
		spans = mdstyle.CellSpans(s[a:b], head)
		for j := range spans {
			spans[j].From, spans[j].To = spans[j].From+a, spans[j].To+a
		}
	} else {
		spans, _ = e.Doc.md.Spans(k)
	}
	out := make([]byte, 0, b-a)
	var sps []mdstyle.Span
	esc, j := false, 0
	for p := a; p < b; p++ {
		escaped := esc
		lead := !esc && s[p] == '\\' // read as Cells reads: a backslash escapes the byte after it
		esc = lead
		for j < len(spans) && spans[j].To <= p {
			j++
		}
		sp := mdstyle.Span{} // a byte no span covers: plain
		if j < len(spans) && spans[j].From <= p {
			sp = spans[j]
		}
		if sp.Style == mdstyle.Marker && (s[p] != '|' || escaped) || lead && p+1 < len(s) && s[p+1] == '|' {
			continue
		}
		if n := len(sps); n > 0 && sps[n-1].Style == sp.Style && sps[n-1].Face == sp.Face {
			sps[n-1].To++
		} else {
			sps = append(sps, mdstyle.Span{From: len(out), To: len(out) + 1, Style: sp.Style, Face: sp.Face})
		}
		out = append(out, s[p])
	}
	return string(out), sps
}

// gridLayout lays out a cell's text with its styles (gridText): the body
// font, bold in the header.
func (e *Editor) gridLayout(text string, spans []mdstyle.Span, head bool) *LineLayout {
	md := &mdLine{kind: mdstyle.TRow, prose: true, slot: proseBody, monoFam: e.Font.Family}
	sig := []byte{'G', byte(btoi(head))}
	for _, sp := range spans {
		md.spans = append(md.spans, sp)
		sig = append(sig, byte(sp.To), byte(sp.To>>8), byte(sp.Style), byte(sp.Face))
	}
	if len(md.spans) == 0 {
		md.spans = append(md.spans, mdstyle.Span{From: 0, To: len(text)})
		sig = sig[:2]
	}
	md.sig = string(sig)
	f := e.gridFont()
	if head {
		f.Weight = 700
	}
	return e.cache.layout(e.shaper, text, f, float32(e.TabWidth)*e.charW, false, 0, md)
}

// gridCells is the cells of table line s cut to n columns (the last takes
// any extra cells whole, so no text is dropped): for each, where its own
// columns start and its text's [a, b) without the blanks around it.
func gridCells(s string, n int) [][3]int {
	cs := mdstyle.Cells(s)
	if len(cs) > n && n > 0 {
		cs[n-1][1] = cs[len(cs)-1][1]
		cs = cs[:n]
	}
	out := make([][3]int, len(cs))
	for c, r := range cs {
		a, b := r[0], r[1]
		for a < b && (s[a] == ' ' || s[a] == '\t') {
			a++
		}
		for b > a && (s[b-1] == ' ' || s[b-1] == '\t') {
			b--
		}
		out[c] = [3]int{r[0], a, b}
		if c == 0 {
			out[c][0] = 0
		}
	}
	return out
}

// breakCell breaks cell cl into rows of width px, in one pass over its
// graphemes: a row ends before a word that does not fit on it (at a place
// breakBefore allows); a word wider than the column has a row of its own,
// cut to room with an ellipsis (cellCutAt), the rest of the word not shown
// (the source above has it). Blanks after a word hang past the edge. A cell
// cut at gridCellMax ends in an ellipsis. Its cost is linear in the cell.
func breakCell(cl *gridCell, width, room float32) {
	text, cs := cl.text, cl.ll.Clusters
	w := &wrapInfo{width: width, n: len(text), starts: []int32{0}, x0: []float32{0}, tailCol: -1}
	cl.wr, cl.cut = w, nil
	setCut := func(row int, c cellCut) {
		for len(cl.cut) <= row {
			cl.cut = append(cl.cut, cellCut{end: -1})
		}
		cl.cut[row] = c
	}
	var (
		k               int     // clusters before byte g
		end             float32 // the row's width, with the blanks after its last word
		ps              int     // the word being read: where it starts, its x,
		px, pw, pblank  float32 // its width without and the width of the blanks after it
		rowHas, rowFull bool
		x               float32 // x of byte g in the layout
		prev            rune
		rest, state, g  = text, -1, 0
	)
	place := func() { // the word [ps, g) is read: put it on a row
		if rowHas && (rowFull || end+pw > width) {
			w.starts, w.x0 = append(w.starts, int32(ps)), append(w.x0, px)
			end, rowHas, rowFull = 0, false, false
		}
		if !rowHas && pw > width {
			setCut(len(w.starts)-1, cellCutAt(cl, ps, g, room))
			rowHas, rowFull = true, true // the next word starts a row of its own
			return
		}
		end, rowHas = end+pw+pblank, true
	}
	for len(rest) > 0 {
		var c string
		c, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		r := runeAt(text, g)
		if g > ps && breakBefore(prev, r) {
			place()
			ps, px, pw, pblank = g, x, 0, 0
			if k < len(cs) {
				px = cs[k].X // the layout's x (the same, left to right)
			}
		}
		var adv float32
		for ; k < len(cs) && int(cs[k].Byte) < g+len(c); k++ {
			adv += cs[k].Adv
		}
		if isBlank(r) {
			pblank += adv
		} else {
			pw, pblank = pw+pblank+adv, 0
		}
		x += adv
		prev, _ = utf8.DecodeLastRuneInString(c)
		g += len(c)
	}
	if g > ps {
		place()
	}
	last := len(w.starts) - 1
	if cl.more && (last >= len(cl.cut) || cl.cut[last].end < 0) {
		a, _ := w.span(last)
		setCut(last, cellCutAt(cl, a, len(text), room))
	}
	if cl.cut != nil {
		for len(cl.cut) < len(w.starts) {
			cl.cut = append(cl.cut, cellCut{end: -1})
		}
	}
	w.rtl = len(w.starts) > 1 && hasRTL(text)
}

// cellCutAt is where text [a, b) of cell cl, the start of a row, ends when cut
// to room px: after the last grapheme cluster that fits (never inside one),
// without the blanks before it; x is where the ellipsis then goes. Widths
// are the cell's own layout's advances: no shaping (R102).
func cellCutAt(cl *gridCell, a, b int, room float32) cellCut {
	text, cs := cl.text, cl.ll.Clusters
	k := sort.Search(len(cs), func(k int) bool { return int(cs[k].Byte) >= a })
	out := cellCut{end: a}
	var used float32
	rest, state := text[a:b], -1
	for g := a; len(rest) > 0; {
		var c string
		c, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		g += len(c)
		var adv float32
		for ; k < len(cs) && int(cs[k].Byte) < g; k++ {
			adv += cs[k].Adv
		}
		if used+adv > room {
			break
		}
		if used += adv; !isBlank(runeBefore(text, g)) {
			out = cellCut{end: g, x: used}
		}
	}
	return out
}

// paintCellRow draws row j of cell cl, the cell's text starting at x, on
// baseline base, top..bot its row's extent; a row cut short ends in an
// ellipsis, at its visual end (the left, in right-to-left text). A row of
// right-to-left text, laid out on its own, may come out wider than its
// column: it is clipped there.
func (e *Editor) paintCellRow(c port.Canvas, cl *gridCell, j int, x, base, top, bot float32, f port.FontSpec) {
	ct := cellCut{end: -1}
	if j < len(cl.cut) {
		ct = cl.cut[j]
	}
	var (
		rr    rowRef
		dots  *port.ShapedLine
		room  = cl.w
		dotsX float32
	)
	if ct.end < 0 {
		rr = e.rowPartFont(cl.ll, cl.wr, cl.text, j, f)
	} else {
		dots = e.cache.Get(e.shaper, "…", f)
		room = max(0, cl.w-dots.Width)
		a, _ := cl.wr.span(j)
		in := cl.wr.indent(j)
		if cl.wr.rtl || hasRTL(cl.text) { // laid out on its own: only what is drawn
			rr = rowRef{ll: e.rowLayoutFont(cl.text[a:ct.end], f), px: float64(in), base: a, to: ct.end - a}
			dotsX = x + in + min(rr.ll.Width, room)
			if hasRTL(cl.text[a:ct.end]) { // the ellipsis at the visual end: the left
				rr.px, dotsX = float64(in+dots.Width), x+in
			}
		} else {
			rr = e.rowPartFont(cl.ll, cl.wr, cl.text, j, f)
			rr.to, dotsX = ct.end, x+in+ct.x
		}
	}
	ox := x + float32(rr.px)
	clip := rr.ll != cl.ll
	if clip {
		c.PushClip(port.R(ox, top, ox+room, bot))
	}
	for _, run := range rr.ll.Runs {
		if a, z := max(run.Base+run.From, rr.from), min(run.Base+run.To, rr.to); a < z {
			c.Glyphs(run.Shaped, a-run.Base, z-run.Base, port.Point{X: ox + run.X, Y: base}, e.gridColor(run.Style))
		}
	}
	if clip {
		c.Pop()
	}
	if dots != nil {
		c.Glyphs(dots, 0, len(dots.Text), port.Point{X: dotsX, Y: base}, e.Theme.Secondary)
	}
}

// cellWidths is the width of a cell's text on one row and of its widest
// word (the narrowest it wraps to without breaking a word).
func cellWidths(ll *LineLayout, text string) [2]float32 {
	var word, cur float32
	var prev rune
	for _, c := range ll.Clusters {
		if int(c.Byte) < len(text) {
			r := runeAt(text, int(c.Byte))
			if isBlank(r) {
				cur, prev = 0, r
				continue
			}
			if prev != 0 && breakBefore(prev, r) { // between wide characters too (breakCell's places)
				cur = 0
			}
			prev = r
		}
		cur += c.Adv
		word = max(word, cur)
	}
	return [2]float32{ll.Width, word}
}

// fitCols gives columns their natural widths when they fit in avail. Else a
// column narrower than its share of what is left keeps its width; the rest
// get their widest word and share the room left in proportion to how much
// more each would take (as browsers lay out tables). If that leaves the
// words no room, every column gets its widest word and they share the rest
// so (a split exists whenever the words fit). If the words do not fit, the
// widest words are cut down to one width, no less than floor, so that the
// columns fill avail (cut). ok is false when even that does not fit.
func fitCols(nat, word []float32, avail, floor float32) (w []float32, cut, ok bool) {
	if w, ok = fitGreedy(nat, word, avail); ok {
		return w, false, true
	}
	var words, more float32
	for c := range word {
		words, more = words+word[c], more+nat[c]-word[c]
	}
	if words <= avail {
		for c := range w {
			w[c] = word[c]
			if more > 0 {
				w[c] += (avail - words) * (nat[c] - word[c]) / more
			}
		}
		return w, false, true
	}
	var least float32
	for c := range word {
		least += min(word[c], floor)
	}
	if least > avail {
		return nil, false, false
	}
	ws := slices.Clone(word)
	slices.Sort(ws)
	level, left := ws[len(ws)-1], avail
	for k, x := range ws { // the narrowest words keep their width while the rest share what is left
		if x*float32(len(ws)-k) > left {
			level = left / float32(len(ws)-k)
			break
		}
		left -= x
	}
	for c := range w {
		w[c] = min(word[c], level)
	}
	return w, true, true
}

// fitGreedy is fitCols's first try: narrow columns whole, the rest from
// their words.
func fitGreedy(nat, word []float32, avail float32) (w []float32, ok bool) {
	w = make([]float32, len(nat))
	open := make([]int, len(nat))
	for c := range open {
		open[c] = c
		word[c] = min(word[c], nat[c])
	}
	left := avail
	for len(open) > 0 {
		share := left / float32(len(open))
		var rest []int
		for _, c := range open {
			if nat[c] <= share {
				w[c], left = nat[c], left-nat[c]
			} else {
				rest = append(rest, c)
			}
		}
		if len(rest) < len(open) {
			open = rest
			continue
		}
		var words, more float32
		for _, c := range rest {
			words, more = words+word[c], more+nat[c]-word[c]
		}
		if words > left || more <= 0 {
			return w, false
		}
		for _, c := range rest {
			w[c] = word[c] + (left-words)*(nat[c]-word[c])/more
		}
		break
	}
	return w, true
}

// paintGridLine draws line i of table t as its grid row, at top (h tall).
func (e *Editor) paintGridLine(c port.Canvas, t *gridTab, i int, top, h float32) {
	b := t.b
	x0 := e.contentLeft()
	div := max(1, e.Theme.Space.Divider)
	right := x0 + b.boxX[len(b.boxX)-1]
	for _, bx := range b.boxX { // the column rules, through the delimiter line's gap too
		c.Fill(port.R(e.snapPx(x0+bx), top, e.snapPx(x0+bx)+div, top+h), e.Theme.Hairline)
	}
	if i == t.first+1 { // the delimiter line: a gap closed by the body's top rule
		c.Fill(port.R(x0, top+h-div, right, top+h), e.Theme.Hairline)
		return
	}
	k := gridRow(t, i)
	if k == 0 {
		c.Fill(port.R(x0, top, right, top+h), e.Theme.Panel)
		c.Fill(port.R(x0, top, right, top+div), e.Theme.Hairline)
	}
	base := top + e.proseMet[proseBody].baseOff
	f := e.gridFont()
	if k == 0 {
		f.Weight = 700 // the header, as its cells were laid out (gridLayout)
	}
	for c2 := range b.rows[k] {
		e.paintCellRow(c, &b.rows[k][c2], 0, x0+b.rows[k][c2].x, base, top, top+h, f)
	}
	rule := e.Theme.Hairline
	if k == 0 {
		rule = e.Theme.ControlBorder
	}
	c.Fill(port.R(x0, top+h-div, right, top+h), rule)
}
