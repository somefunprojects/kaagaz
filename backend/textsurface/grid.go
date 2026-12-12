package textsurface

import (
	"math"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

// MarkKind is what a fill too thin to cover a cell became.
type MarkKind uint8

const (
	// MarkCaret is a vertical line narrower than 2 logical px: a caret,
	// standing at the left edge of its cell.
	MarkCaret MarkKind = iota + 1
	// MarkBar is a wider vertical strip (a gutter or comment bar), in the
	// cell it lies in.
	MarkBar
	// MarkUnder is a horizontal line under or across the cells (a focus
	// underline, a separator, an input-method underline).
	MarkUnder
	// MarkTick is a fill smaller than half a cell both ways (a piece of a
	// suspended caret).
	MarkTick
	// MarkRule is a vertical line or strip taller than one and a half
	// rows: a divider, or a bar beside several lines.
	MarkRule
	// MarkControl is a drawn control that named itself
	// (port.ControlNamer): Name says what it is.
	MarkControl
)

func (k MarkKind) String() string {
	switch k {
	case MarkCaret:
		return "caret"
	case MarkBar:
		return "bar"
	case MarkUnder:
		return "under"
	case MarkTick:
		return "tick"
	case MarkRule:
		return "rule"
	case MarkControl:
		return "control"
	}
	return "?"
}

// Mark is one thin fill on a cell, or a control that named itself (Name,
// "role:shape"; Color is its colour).
type Mark struct {
	Kind  MarkKind
	Color port.Color
	Name  string
}

// Cell is one place of the grid. Text is the grapheme cluster that starts
// here ("" for an empty cell or the right half of a wide one, Cont says
// which). Font is the face it was shaped in (zero when the line did not
// come from this package's Shaper).
type Cell struct {
	Text  string
	Cont  bool
	FG    port.Color
	BG    port.Color
	Font  port.FontSpec
	Marks []Mark
}

// Grid is a frame painted into cells. It implements port.Canvas: a fill
// colours the cells whose centre it covers (an opaque one hides the text
// under it), glyphs land in the cell their left edge is nearest to, and a
// fill thinner than half a cell becomes a Mark.
type Grid struct {
	Cols, Rows   int
	CellW, CellH float32
	Cells        []Cell // row-major

	asc   float32
	xf    []port.Affine
	clips []port.Rect

	// One rule for rows: an item drawn beside or under a line of text is
	// in that line's text row. Glyphs records each line's box; a thin
	// horizontal fill or a tick, which cannot tell its line from its own
	// shape, waits in pending until the frame is drawn (its line may come
	// after it) and is filed by resolve. Opaque fills after it may still
	// hide it, as they hide a mark placed at once.
	lines   []lineBox
	pending []pendingMark
	opaque  []opaqueFill
	seq     int

	ctl control // the control being drawn (port.ControlNamer)
}

// control is a named control while it draws: its fills are not painted,
// their visible box is kept, and EndControl files its name where the box
// lies, as a mark waiting for its line (resolve).
type control struct {
	depth int
	name  string
	c     port.Color
	box   port.Rect
	any   bool
}

// BeginControl implements port.ControlNamer. A control drawn inside
// another is part of it.
func (g *Grid) BeginControl(name string, c port.Color) {
	if g.ctl.depth++; g.ctl.depth == 1 {
		g.ctl = control{depth: 1, name: name, c: c}
	}
}

// EndControl files the control begun last in the row of the line its box
// lies in, over the columns whose centre the box covers (at least the one
// its centre is in).
func (g *Grid) EndControl() {
	if g.ctl.depth == 0 {
		return
	}
	if g.ctl.depth--; g.ctl.depth > 0 || !g.ctl.any {
		return
	}
	b := g.ctl.box
	cx, cy := (b.Min.X+b.Max.X)/2, (b.Min.Y+b.Max.Y)/2
	c0, c1 := g.span(b.Min.X, b.Max.X, g.CellW, g.Cols)
	if c0 > c1 {
		c0 = min(g.Cols-1, max(0, int(math.Floor(float64(cx/g.CellW)))))
		c1 = c0
	}
	g.seq++
	g.pending = append(g.pending, pendingMark{cx, cy, c0, c1, int(math.Floor(float64(cy / g.CellH))), Mark{Kind: MarkControl, Color: g.ctl.c, Name: g.ctl.name}, g.seq})
}

// inControl takes a fill of a named control into its box; it reports
// whether one is being drawn.
func (g *Grid) inControl(m port.Rect) bool {
	if g.ctl.depth == 0 {
		return false
	}
	if v := intersect(m, g.clip()); v.Dx() > 0 && v.Dy() > 0 {
		if !g.ctl.any {
			g.ctl.box, g.ctl.any = v, true
		}
		g.ctl.box = port.R(min(g.ctl.box.Min.X, v.Min.X), min(g.ctl.box.Min.Y, v.Min.Y), max(g.ctl.box.Max.X, v.Max.X), max(g.ctl.box.Max.Y, v.Max.Y))
	}
	return true
}

// lineBox is a line of text as drawn: its box in logical px and the row
// its text was filed in.
type lineBox struct {
	top, bot, x0, x1 float32
	row              int
}

// pendingMark is a thin fill waiting for its line: its centre row, the
// columns it covers, and the row the old rule gives when it lies in no
// line.
type pendingMark struct {
	cx, cy   float32
	c0, c1   int
	fallback int
	m        Mark
	seq      int
}

type opaqueFill struct{ r0, r1, c0, c1, seq int }

func newGrid(cols, rows int, cw, ch float32) *Grid {
	g := &Grid{Cols: cols, Rows: rows, CellW: cw, CellH: ch, Cells: make([]Cell, cols*rows)}
	g.asc = Shaper{CellW: cw, CellH: ch}.metrics().Ascent
	return g
}

func (g *Grid) reset() {
	for i := range g.Cells {
		g.Cells[i] = Cell{}
	}
	g.xf = g.xf[:0]
	g.clips = g.clips[:0]
	g.lines, g.pending, g.opaque, g.seq = g.lines[:0], g.pending[:0], g.opaque[:0], 0
	g.ctl = control{}
}

// resolve files the marks that waited for their line (see Grid.lines). A
// tick whose centre lies in a line's box [top, bot) goes in that line's
// text row. A horizontal line is judged a quarter row lower: one across
// or under a line's text, down to a quarter row below its box, is that
// line's; one in the top quarter of a box is drawn under the line above
// it (a separator), not across this one. Of several such lines, the one
// nearest it across wins, then the last drawn. A mark in no line keeps the
// row of its shape.
func (g *Grid) resolve() {
	for _, p := range g.pending {
		row, best := p.fallback, float32(math.Inf(1))
		for _, l := range g.lines {
			top, bot := l.top, l.bot
			in := p.cy >= top && p.cy < bot
			if p.m.Kind == MarkUnder {
				top, bot = top+g.CellH/4, bot+g.CellH/4
				in = p.cy > top && p.cy <= bot
			}
			if !in {
				continue
			}
			d := max(l.x0-p.cx, p.cx-l.x1, 0)
			if d <= best {
				row, best = l.row, d
			}
		}
		for col := p.c0; col <= p.c1; col++ {
			if !g.hidden(row, col, p.seq) {
				g.mark(row, col, p.m)
			}
		}
	}
	g.pending = g.pending[:0]
}

// hidden: an opaque fill drawn after seq covers the cell.
func (g *Grid) hidden(row, col, seq int) bool {
	for _, o := range g.opaque {
		if o.seq > seq && row >= o.r0 && row <= o.r1 && col >= o.c0 && col <= o.c1 {
			return true
		}
	}
	return false
}

// At returns the cell at row r, column c.
func (g *Grid) At(r, c int) *Cell { return &g.Cells[r*g.Cols+c] }

func (g *Grid) cur() port.Affine {
	if len(g.xf) == 0 {
		return port.Identity
	}
	return g.xf[len(g.xf)-1]
}

func (g *Grid) clip() port.Rect {
	full := port.R(0, 0, float32(g.Cols)*g.CellW, float32(g.Rows)*g.CellH)
	if len(g.clips) == 0 {
		return full
	}
	return g.clips[len(g.clips)-1]
}

func (g *Grid) mapRect(r port.Rect) port.Rect {
	a, b := g.cur().Apply(r.Min), g.cur().Apply(r.Max)
	return port.R(min(a.X, b.X), min(a.Y, b.Y), max(a.X, b.X), max(a.Y, b.Y))
}

func intersect(a, b port.Rect) port.Rect {
	r := port.R(max(a.Min.X, b.Min.X), max(a.Min.Y, b.Min.Y), min(a.Max.X, b.Max.X), min(a.Max.Y, b.Max.Y))
	if r.Max.X < r.Min.X {
		r.Max.X = r.Min.X
	}
	if r.Max.Y < r.Min.Y {
		r.Max.Y = r.Min.Y
	}
	return r
}

// cells whose centre lies in [lo, hi)
func (g *Grid) span(lo, hi, size float32, n int) (int, int) {
	a := int(math.Ceil(float64(lo/size - 0.5)))
	b := int(math.Ceil(float64(hi/size-0.5))) - 1
	return max(a, 0), min(b, n-1)
}

// rows whose centre lies in (lo, hi]: rounded as Glyphs rounds a line's
// top, so a line's fills and its text share a row when the line starts
// exactly half a row into a cell.
func (g *Grid) rowSpan(lo, hi float32) (int, int) {
	a := int(math.Floor(float64(lo/g.CellH + 0.5)))
	b := int(math.Floor(float64(hi/g.CellH+0.5))) - 1
	return max(a, 0), min(b, g.Rows-1)
}

func (g *Grid) Fill(r port.Rect, c port.Color) {
	clip := g.clip()
	m := g.mapRect(r)
	if g.inControl(m) {
		return
	}
	vis := intersect(m, clip)
	if vis.Dx() <= 0 || vis.Dy() <= 0 {
		return
	}
	w, h := m.Dx(), m.Dy() // the shape is judged by its own size, not by how much of it is visible
	thinX, thinY := w < g.CellW/2, h < g.CellH/2
	switch {
	case !thinX && !thinY:
		r0, r1 := g.rowSpan(vis.Min.Y, vis.Max.Y)
		c0, c1 := g.span(vis.Min.X, vis.Max.X, g.CellW, g.Cols)
		opaque := c&0xff == 0xff
		if opaque {
			g.seq++
			g.opaque = append(g.opaque, opaqueFill{r0, r1, c0, c1, g.seq})
		}
		for row := r0; row <= r1; row++ {
			for col := c0; col <= c1; col++ {
				cell := g.At(row, col)
				cell.BG = c
				if opaque {
					cell.Text, cell.Cont, cell.FG, cell.Font, cell.Marks = "", false, 0, port.FontSpec{}, nil
				}
			}
		}
	case thinX && !thinY:
		kind := MarkBar
		cx := (m.Min.X + m.Max.X) / 2
		col := int(math.Floor(float64(cx / g.CellW)))
		if w < 2 {
			kind = MarkCaret
			col = int(math.Floor(float64(cx/g.CellW + 0.5)))
		}
		if h > 1.5*g.CellH {
			kind = MarkRule // a divider, not a caret or a bar of one line
		}
		if cx < clip.Min.X || cx > clip.Max.X {
			return
		}
		r0, r1 := g.rowSpan(vis.Min.Y, vis.Max.Y)
		for row := r0; row <= r1; row++ {
			g.mark(row, col, Mark{Kind: kind, Color: c})
		}
	case thinY && !thinX:
		cy := (m.Min.Y + m.Max.Y) / 2
		if cy < clip.Min.Y || cy > clip.Max.Y {
			return
		}
		// in the text row of the line it lies in (resolve); in no line,
		// the row it is drawn under: the row above the cell boundary
		// nearest to it
		row := int(math.Floor(float64(cy/g.CellH+0.5))) - 1
		c0, c1 := g.span(vis.Min.X, vis.Max.X, g.CellW, g.Cols)
		g.seq++
		g.pending = append(g.pending, pendingMark{(m.Min.X + m.Max.X) / 2, cy, c0, c1, row, Mark{Kind: MarkUnder, Color: c}, g.seq})
	default:
		cx, cy := (m.Min.X+m.Max.X)/2, (m.Min.Y+m.Max.Y)/2
		if !in(clip, cx, cy) {
			return
		}
		col := int(math.Floor(float64(cx/g.CellW + 0.5)))
		g.seq++
		g.pending = append(g.pending, pendingMark{cx, cy, col, col, int(math.Floor(float64(cy / g.CellH))), Mark{Kind: MarkTick, Color: c}, g.seq})
	}
}

func in(r port.Rect, x, y float32) bool {
	return x >= r.Min.X && x <= r.Max.X && y >= r.Min.Y && y <= r.Max.Y
}

func (g *Grid) mark(row, col int, m Mark) {
	if row < 0 || row >= g.Rows || col < 0 || col >= g.Cols {
		return
	}
	cell := g.At(row, col)
	for _, o := range cell.Marks {
		if o == m {
			return
		}
	}
	cell.Marks = append(cell.Marks, m)
}

// FillPath fills the polygon's bounding box. A control's paths name it
// instead (port.ControlNamer).
func (g *Grid) FillPath(poly []port.Point, c port.Color) {
	if len(poly) == 0 {
		return
	}
	r := port.Rect{Min: poly[0], Max: poly[0]}
	for _, p := range poly[1:] {
		r.Min.X, r.Min.Y = min(r.Min.X, p.X), min(r.Min.Y, p.Y)
		r.Max.X, r.Max.Y = max(r.Max.X, p.X), max(r.Max.Y, p.Y)
	}
	g.Fill(r, c)
}

func (g *Grid) Glyphs(l *port.ShapedLine, from, to int, origin port.Point, c port.Color) {
	clip := g.clip()
	xf := g.cur()
	// the row whose box holds the line's box: its top is the baseline less
	// the ascent (the line's own: a line in a font k times the base size
	// is k rows tall, and its text stands in its top row)
	asc := g.asc
	fs, _ := l.Glyphs.(faces)
	if fs != nil {
		asc = l.Metrics.Ascent
	}
	top := xf.Apply(port.Point{X: origin.X, Y: origin.Y - asc}).Y
	row := int(math.Floor(float64((top + g.CellH/2) / g.CellH)))
	if row < 0 || row >= g.Rows {
		return
	}
	h := g.CellH
	if fs != nil {
		h = l.Metrics.Ascent + l.Metrics.Descent
	}
	bot := xf.Apply(port.Point{X: origin.X, Y: origin.Y - asc + h}).Y
	box := lineBox{top: min(top, bot), bot: max(top, bot), x0: float32(math.Inf(1)), x1: float32(math.Inf(-1)), row: row}
	defer func() { // a line with no cluster drawn (an empty one) stands at its origin
		if box.x0 > box.x1 {
			x := xf.Apply(origin).X
			box.x0, box.x1 = x, x
		}
		g.lines = append(g.lines, box)
	}()
	for _, cl := range l.Clusters {
		if int(cl.Byte) < from || int(cl.Byte) >= to {
			continue
		}
		p := xf.Apply(port.Point{X: origin.X + cl.X, Y: origin.Y})
		col := int(math.Floor(float64(p.X/g.CellW + 0.5)))
		n := max(1, int(math.Floor(float64(cl.Adv/g.CellW+0.5))))
		cx, cy := (float32(col)+0.5)*g.CellW, (float32(row)+0.5)*g.CellH
		if col < 0 || col >= g.Cols || !in(clip, cx, cy) {
			continue
		}
		box.x0 = min(box.x0, float32(col)*g.CellW)
		box.x1 = max(box.x1, float32(col+n)*g.CellW)
		text := printable(l.Text[cl.Byte : cl.Byte+cl.Len])
		cell := g.At(row, col)
		f := fs.at(int(cl.Byte))
		cell.Text, cell.Cont, cell.FG, cell.Font = text, false, c, f
		for k := 1; k < n && col+k < g.Cols; k++ {
			nc := g.At(row, col+k)
			nc.Text, nc.Cont, nc.FG, nc.Font = "", true, c, f
		}
	}
}

// printable keeps a cluster as it is unless it would break the dump's
// rows: control characters show as the replacement character.
func printable(s string) string {
	for _, r := range s {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return "�"
		}
	}
	return s
}

func (g *Grid) PushClip(r port.Rect) {
	g.clips = append(g.clips, intersect(g.clip(), g.mapRect(r)))
	g.xf = append(g.xf, g.cur())
}

func (g *Grid) PushTransform(a port.Affine) {
	g.clips = append(g.clips, g.clip())
	g.xf = append(g.xf, g.cur().Mul(a))
}

func (g *Grid) Pop() {
	if n := len(g.xf); n > 0 {
		g.xf, g.clips = g.xf[:n-1], g.clips[:n-1]
	}
}
