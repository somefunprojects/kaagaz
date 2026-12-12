package rowtree

// Exact reads a Tree in Units. It is the contract the text view lays out
// by (view.Heights): the same answers as the float64 methods of Tree, as
// integers, so that a caller can add and compare them without ever
// rounding. Make one with Tree.Exact; it is a view of that snapshot.
type Exact struct{ t Tree }

// Exact returns t read in Units.
func (t Tree) Exact() Exact { return Exact{t} }

// Count returns the number of buffer lines.
func (x Exact) Count() int { return x.t.Count() }

// Total is TotalHeight.
func (x Exact) Total() Units { return x.t.total() }

// Top is LineTop: the y of the top of line's first text row.
func (x Exact) Top(line int) Units { return x.t.rowTop(line, 0) }

// RowTop is Tree.RowTop: Top(line) plus row row heights, the row clamped
// to the rows the line has.
func (x Exact) RowTop(line, row int) Units { return x.t.rowTop(line, row) }

// Height is LineHeight: the height of line's text rows, 0 if it is
// hidden, has no rows or is out of range.
func (x Exact) Height(line int) Units {
	if line < 0 {
		return 0
	}
	run, _ := x.t.seekLine(line)
	return run.lineHeight(x.t.rowH)
}

// Rows returns the wrap rows of line as set (a hidden line keeps its
// count), or 0 if line is out of range.
func (x Exact) Rows(line int) int {
	if line < 0 {
		return 0
	}
	run, _ := x.t.seekRows(line)
	return int(run.rows)
}

// RowHeight returns the height of each row of line; the default row
// height if line is out of range.
func (x Exact) RowHeight(line int) Units {
	if line < 0 {
		return x.t.rowH
	}
	run, _ := x.t.seekRows(line)
	return run.rowHeight(x.t.rowH)
}

// RowAt returns the line and wrap row of the row at y, clamped to the
// window. It names a row that exists (HasRow) whenever the window has one,
// which Tree.At does not promise. Heights has no word for "block", so for
// a y inside a block the answer is a row beside it: row 0 of the line the
// block is attached to, as Tree.At says, if that line has a row; if it has
// none (a widget standing in for a range of lines is a block above the
// first of them, all of them without rows), the last row above the block,
// whose top is at or above y like that of a row containing y, and only if
// there is no row above, the first row below. Rows without height count.
// If the window has no row at all it is 0, 0.
func (x Exact) RowAt(y Units) (line, row int) {
	p, _, ok := x.t.at(y)
	if ok && (p.Block == 0 || x.t.HasRow(p.Line, 0)) {
		return p.Line, p.Row
	}
	return x.t.rowNear(y)
}

// LineAt returns the line of RowAt.
func (x Exact) LineAt(y Units) int {
	line, _ := x.RowAt(y)
	return line
}

// At returns the place at y and the y of the top of the row or block it
// is in; p.Dy is y less that top, as in Tree.At. It reports false, with
// line 0 and row 0, if nothing in the window has height.
func (x Exact) At(y Units) (p Pos, top Units, ok bool) {
	p, top, ok = x.t.at(y)
	if !ok {
		return Pos{Dy: y.Px()}, 0, false
	}
	p.Dy = (y - top).Px()
	return p, top, true
}

// The float32 methods below are a lossy convenience and no part of the
// layout: a float32 has 24 bits, so past about 2^18 px (some 15,000 rows)
// they are no longer exact, and past about 800,000 lines LineAt(Top(i))
// need not be i. Nothing in the tree is computed from them. Lay out with
// Exact, or with the float64 methods, which are exact.

// Top is LineTop rounded to a float32.
func (t Tree) Top(line int) float32 { return float32(t.LineTop(line)) }

// Height is LineHeight rounded to a float32.
func (t Tree) Height(line int) float32 { return float32(t.LineHeight(line)) }

// LineAt returns the line at y, clamped to [0, Count): the line whose text
// rows contain y, or the line a block containing y is attached to.
func (t Tree) LineAt(y float32) int { return t.At(float64(y)).Line }

// Total is TotalHeight rounded to a float32.
func (t Tree) Total() float32 { return float32(t.TotalHeight()) }
