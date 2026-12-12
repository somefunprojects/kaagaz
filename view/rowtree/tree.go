package rowtree

import (
	"fmt"
	"iter"
	"math"

	"github.com/somefunprojects/kaagaz/sumtree"
)

// Tree is the layout of one text window. It is an immutable value: copy it
// to keep a snapshot. The zero Tree has no lines.
type Tree struct {
	items items
	// index finds a block's label from its ID; it is sorted by ID.
	index  index
	rowH   units // default row height
	lastID BlockID
	// err is the first refusal in the history of this value, see Err.
	err *EditError
}

// New returns the layout of a window of lines plain lines, each one row of
// rowHeight pixels. It panics if lines is negative, or the height is
// negative, infinite or NaN. If there are more than MaxLines lines, or the
// window would be taller than MaxTotalHeight, the result has no lines and
// Err says so.
func New(lines int, rowHeight float64) Tree {
	if lines < 0 {
		panic(fmt.Sprintf("rowtree: New with %d lines", lines))
	}
	t := Tree{rowH: toUnits(rowHeight)}
	if lines > MaxLines {
		return t.refuse("New", ErrTooManyLines)
	}
	u := t
	if lines > 0 {
		u.items = sumtree.FromSlice([]item{{lines: lines, rows: 1}})
	}
	return t.settle(u, "New", nil)
}

// lost reports whether the tree is out of step with the caller's text, and
// so takes no more edits. Every edit asks this before it looks at its
// arguments, which are in the caller's line numbers, not the tree's.
func (t Tree) lost() bool { return t.err != nil && t.err.OutOfStep }

// Err reports whether an edit was refused. An edit that would break one of
// the package's limits or rules (ErrTooTall, ErrTooManyLines, ErrFoldDepth,
// ErrHeaderRows)
// changes nothing: it returns the tree it was applied to, with Err set to
// an *EditError. That tree is a sound layout, the one before the edit, and
// answers every query. The error stays on it and on every tree made from
// it, so that a chain of edits can be checked once at its end; it is the
// first refusal that is kept. The one refusal that comes later and still
// shows is that of a Splice, because it changes what the tree can be used
// for; it carries the first one (EditError.Earlier), and errors.Is finds
// both. To go on without the error, keep the tree from before the edit:
//
//	if u := t.SetWraps(first, last, 0); u.Err() == nil {
//		t = u
//	}
//
// A tree with an error takes further edits, unless it was a Splice or New
// that was refused (EditError.OutOfStep). Then the tree no longer has the
// lines of the caller's text, so every later edit is refused as well,
// without a look at its arguments, and the only way on is a new tree.
//
// Arguments that are out of range are bugs in the caller and panic
// instead.
func (t Tree) Err() error {
	if t.err == nil {
		return nil // not a nil *EditError in an interface
	}
	return t.err
}

// settle ends every edit: u is what the edit of t made, and cause why it
// must be refused, if it must. It is here that the height limit is
// enforced. While an edit is at work sums stop at maxUnits instead of
// wrapping, and a sum that did, or any sum above the limit, shows in the
// total, because a total of non-negative heights is no smaller than any
// part of it. So no tree that leaves this function holds a sum above
// maxTotal, and in a tree that left it all arithmetic is exact.
func (t Tree) settle(u Tree, op string, cause error) Tree {
	if cause == nil && u.total() <= maxTotal {
		return u
	}
	return t.refuse(op, cause)
}

// refuse returns t with the refusal of an edit recorded; a nil cause is a
// window that is too tall.
func (t Tree) refuse(op string, cause error) Tree {
	if cause == nil {
		cause = ErrTooTall
	}
	if outOfStep := op == "New" || op == "Splice"; t.err == nil || outOfStep {
		// t.err is never out of step here (a lost tree takes no edits), so
		// it has no Earlier of its own.
		t.err = &EditError{Op: op, Err: cause, OutOfStep: outOfStep, Earlier: t.err}
	}
	return t
}

// Count returns the number of buffer lines.
func (t Tree) Count() int { return t.items.Summary().lines }

// Rows returns the number of visible wrap rows. Blocks are not rows.
func (t Tree) Rows() int { return t.items.Summary().rows }

// NumBlocks returns the number of blocks, hidden ones included.
func (t Tree) NumBlocks() int { return t.index.Len() }

// DefaultRowHeight returns the row height of lines that have none of their
// own.
func (t Tree) DefaultRowHeight() float64 { return t.rowH.pixels() }

// TotalHeight returns the height of everything: all visible rows and
// blocks.
func (t Tree) TotalHeight() float64 { return t.total().pixels() }

func (t Tree) total() units {
	s := t.items.Summary()
	return s.height(t.rowH)
}

// seekLine returns the run containing line and what lies above that run.
// The run's own Above blocks are part of that, since they precede it. The
// run is the zero item if line is not below Count.
func (t Tree) seekLine(line int) (run item, before place) {
	c, before := sumtree.SeekBy(t.items, byPlace, func(p place) bool { return p.lines > line })
	run, _ = c.Item()
	return run, before
}

// LineTop returns the y of the top of line's first text row, below any
// Above blocks of the line. A line without height (hidden, or without
// rows) reports the y where its text would appear. Lines past the end
// report TotalHeight.
func (t Tree) LineTop(line int) float64 { return t.rowTop(line, 0).pixels() }

// RowTop returns the y of the top of wrap row row of line. The row is
// clamped to the rows the line has.
func (t Tree) RowTop(line, row int) float64 { return t.rowTop(line, row).pixels() }

func (t Tree) rowTop(line, row int) units {
	line = max(line, 0)
	run, before := t.seekLine(line)
	y := before.height(t.rowH).plus(run.lineHeight(t.rowH).times(line - before.lines))
	if run.depth > 0 || run.rows == 0 {
		return y
	}
	return y.plus(run.rowHeight(t.rowH).times(clamp(row, 0, int(run.rows)-1)))
}

// LineHeight returns the height of line's text rows: 0 if it is hidden,
// has no rows or is out of range. Blocks are not included.
func (t Tree) LineHeight(line int) float64 {
	if line < 0 {
		return 0
	}
	run, _ := t.seekLine(line)
	return run.lineHeight(t.rowH).pixels()
}

// LineInfo describes one line's own layout.
type LineInfo struct {
	Rows      int     // wrap rows, as set; a hidden line keeps its count
	RowHeight float64 // height of each row, as stored: a multiple of 1/64 px
	Hidden    bool    // inside a fold: takes no rows and no height
}

// Line returns the layout of line. It panics if line is out of range.
func (t Tree) Line(line int) LineInfo {
	t.checkLine(line)
	run, _ := t.seekLine(line)
	return LineInfo{Rows: int(run.rows), RowHeight: run.rowHeight(t.rowH).pixels(), Hidden: run.depth > 0}
}

// HiddenRange returns the first and last line of the unbroken stretch of
// hidden lines that contains line, or false if line is not hidden. The
// line before first is the header the stretch is folded under. It costs
// O(log n) plus the nodes in the stretch.
func (t Tree) HiddenRange(line int) (first, last int, ok bool) {
	if line < 0 || line >= t.Count() {
		return 0, 0, false
	}
	c, before := sumtree.SeekBy(t.items, byRow, func(r rowCount) bool { return r.lines > line })
	run, _ := c.Item()
	if run.depth == 0 {
		return 0, 0, false
	}
	first, last = before.lines, before.lines+run.lines-1
	for down := c; down.Next(); {
		if it, _ := down.Item(); !it.isBlock() {
			if it.depth == 0 {
				break
			}
			last += it.lines
		}
	}
	for c.Prev() {
		if it, _ := c.Item(); !it.isBlock() {
			if it.depth == 0 {
				break
			}
			first -= it.lines
		}
	}
	return first, last, true
}

// seekRows is seekLine for row arithmetic.
func (t Tree) seekRows(line int) (run item, before rowCount) {
	c, before := sumtree.SeekBy(t.items, byRow, func(r rowCount) bool { return r.lines > line })
	run, _ = c.Item()
	return run, before
}

// RowOf returns the row number of wrap row row of line, counting visible
// rows from the top of the window. The row is clamped to the rows the line
// has; a line without rows (hidden, or zero wrap rows) reports the row
// number of the next row below it.
func (t Tree) RowOf(line, row int) int {
	line = max(line, 0)
	run, before := t.seekRows(line)
	if run.depth > 0 || run.rows == 0 {
		return before.rows
	}
	return before.rows + (line-before.lines)*int(run.rows) + clamp(row, 0, int(run.rows)-1)
}

// RowAt returns the line and wrap row of row number row, clamped to the
// rows there are. It is the inverse of RowOf on visible lines.
func (t Tree) RowAt(row int) (line, wrapRow int) {
	row = clamp(row, 0, t.Rows()-1)
	c, before := sumtree.SeekBy(t.items, byRow, func(r rowCount) bool { return r.rows > row })
	run, ok := c.Item()
	if !ok {
		return 0, 0
	}
	in := row - before.rows
	return before.lines + in/int(run.rows), in % int(run.rows)
}

// Pos is a place in the window that is not a pixel y: a wrap row of a
// line, or a block, and an offset below its top. It is what At returns and
// what a scroll position should be stored as.
type Pos struct {
	// Line is the buffer line; for a place inside a block, the line the
	// block was attached to when the Pos was made.
	Line int
	// Row is the wrap row within Line; 0 inside a block.
	Row int
	// Dy is the offset in pixels below the top of the row, or of the
	// block. It is within the row or block for a y inside the window.
	Dy float64
	// Block is the block the place is in, or 0 for a text row.
	Block BlockID
}

// At returns the place at y: the row or block whose extent contains it.
// Lines and blocks without height have no extent and are never returned.
// A y above the window gives the first place with a negative Dy, and a y
// at or below the bottom the last place with a Dy past its height, so that
// Y(At(y)) is y whenever anything in the window has height, for every y
// from the top of the window down, however far below it (see posAt for
// ys beyond what a float64 can add to a row's top). If nothing has, the result is line 0 with Dy y. A NaN y is taken as 0.
//
// At and the functions that report a y agree exactly: At(LineTop(i)) is
// line i, row 0, with Dy 0, for every line that has height, and likewise
// for RowTop and for a block's Top.
//
// When nothing has height the answer names line 0, row 0 whether or not
// there is such a row; HasRow tells.
func (t Tree) At(y float64) Pos {
	if math.IsNaN(y) {
		y = 0
	}
	p, _ := t.posAt(y)
	return p
}

// dyTo returns the Dy for which top + Dy, as Y computes it, is y, and
// whether there is one. Inside a window it is y - top: a window is at most
// 2^47 px tall, so for a y on the tree's grid the subtraction and the
// addition are both exact. A y far below the window is not on the grid:
// y - top is rounded, and top + Dy rounded again, to a neighbour of y. A
// neighbouring Dy often gives y and a step or two finds it; where none
// does (rounding to even skips y), it reports false with y - top.
func dyTo(y, top float64) (float64, bool) {
	dy := y - top
	for i := 0; i < 4 && !math.IsInf(dy, 0); i++ {
		switch got := top + dy; {
		case got < y:
			dy = math.Nextafter(dy, math.Inf(1))
		case got > y:
			dy = math.Nextafter(dy, math.Inf(-1))
		default:
			return dy, true
		}
	}
	if top+dy == y {
		return dy, true
	}
	return y - top, false
}

// posAt returns the place at y with its Dy in pixels. For a y below the
// bottom that the last place cannot name exactly (see dyTo; only ys of
// 2^48 px and more, twice the tallest window), it is the first place
// instead, whose top is 0 and whose Dy is therefore y itself: what is
// promised of such a y is that Y gives it back, and "the last place" means
// nothing a float64 can still tell apart there.
func (t Tree) posAt(y float64) (Pos, bool) {
	u := yUnits(y)
	p, top, ok := t.at(u)
	if !ok {
		return Pos{Dy: y}, false
	}
	dy, exact := dyTo(y, top.pixels())
	if !exact && u >= t.total() {
		p, _, _ = t.at(0)
		dy = y
	}
	p.Dy = dy
	return p, true
}

// at finds the row or block at y, clamped to the window, and its top. Dy
// is left to the caller. It reports false if nothing has height.
func (t Tree) at(y units) (p Pos, top units, ok bool) {
	total := t.total()
	if total == 0 {
		return Pos{}, 0, false
	}
	target := max(0, min(y, total-1))
	c, before := sumtree.SeekBy(t.items, byPlace, func(p place) bool { return p.height(t.rowH) > target })
	// The whole tree's height is above target, so the seek stops at an
	// item, and that item has height.
	it, _ := c.Item()
	top = before.height(t.rowH)
	if it.isBlock() {
		return Pos{Line: ownerLine(&it, before.lines, t.Count()), Block: it.id}, top, true
	}
	lineH, rowH := it.lineHeight(t.rowH), it.rowHeight(t.rowH)
	i := int((target - top) / lineH)
	top += lineH * units(i)
	row := int((target - top) / rowH)
	top += rowH * units(row)
	return Pos{Line: before.lines + i, Row: row}, top, true
}

// rowNear returns the row to name for a y that is in no row: the last row
// above the thing at y, or the first row of the window if there is none
// above, or 0, 0 if the window has no rows.
func (t Tree) rowNear(y units) (line, row int) {
	if t.Rows() == 0 {
		return 0, 0
	}
	target := max(0, min(y, t.total()-1))
	_, before := sumtree.SeekBy(t.items, byPlaceRows, func(p placeRows) bool { return p.height(t.rowH) > target })
	return t.RowAt(max(before.rows-1, 0))
}

// HasRow reports whether line has a wrap row row: the line exists, is not
// hidden, and has more than row rows. A row can exist and have no height
// (a row height of 0).
func (t Tree) HasRow(line, row int) bool {
	if line < 0 || row < 0 || line >= t.Count() {
		return false
	}
	run, _ := t.seekRows(line)
	return run.depth == 0 && row < int(run.rows)
}

// Y returns the y of p in this tree: the top of its row, or of its block,
// plus Dy. A Pos made by another tree's At resolves to wherever that row
// or block is now, which is what keeps a view still when things above it
// change. If p's block has been removed, the result is the top of p's row.
// Line and Row are clamped to what exists.
func (t Tree) Y(p Pos) float64 {
	if p.Block != 0 {
		if b, ok := t.Block(p.Block); ok {
			return b.Top + p.Dy
		}
		return t.RowTop(p.Line, p.Row)
	}
	return t.RowTop(p.Line, p.Row) + p.Dy
}

// Splice carries p through the buffer change that Tree.Splice(at, del,
// ins) lays out. A row below the change moves with its line, including
// when lines are inserted exactly at its line (text added above what is on
// screen pushes it down). A row on a removed line becomes the top of line
// at. A place inside a block stays with the block, which Splice never
// removes.
func (p Pos) Splice(at, del, ins int) Pos {
	switch {
	case p.Line < at:
	case p.Line >= at+del:
		p.Line += ins - del
	default:
		p.Line = at
		if p.Block == 0 {
			p.Row, p.Dy = 0, 0
		}
	}
	return p
}

// Anchor is a scroll position for text whose rows do not stay put: a
// paragraph laid out as one flow re-breaks when it is edited or the window
// is resized, and then (line, row) names a different piece of text, or
// none. An Anchor therefore also remembers the buffer byte at which its row
// starts. The tree knows nothing of bytes: the caller supplies the offset
// when the anchor is made, keeps it current through buffer edits (a marker
// does that), and translates it back to a row when the anchor is resolved.
type Anchor struct {
	Pos
	// RowStart is the byte offset of the first byte of the anchored row,
	// meaningful when HasRowStart. It is not used for a Pos in a block.
	RowStart    int
	HasRowStart bool
}

// AnchorAt returns the anchor for the place at y. rowStart is asked for
// the byte offset at which the row found there starts; it may be nil, or
// report false, and the anchor is then by line and row only. rowStart is
// only ever asked about a row that exists (HasRow): when nothing in the
// window has height and At falls back to line 0, row 0, it is asked only
// if line 0 has a row.
func (t Tree) AnchorAt(y float64, rowStart func(line, row int) (offset int, ok bool)) Anchor {
	if math.IsNaN(y) {
		y = 0
	}
	a := Anchor{}
	var found bool
	a.Pos, found = t.posAt(y)
	if !found {
		// Nothing has height; a place otherwise is a block, or a row
		// that exists.
		found = t.HasRow(0, 0)
	}
	if found && a.Block == 0 && rowStart != nil {
		a.RowStart, a.HasRowStart = rowStart(a.Line, a.Row)
	}
	return a
}

// AnchorY returns the y of a in this tree. If the anchor has a row start,
// rowOf is asked which row now starts at, or contains, that byte, and the
// answer replaces the anchor's line and row; if rowOf is nil or reports
// false, the line and row are used as they are, as in Y.
func (t Tree) AnchorY(a Anchor, rowOf func(offset int) (line, row int, ok bool)) float64 {
	if a.Block == 0 && a.HasRowStart && rowOf != nil {
		if line, row, ok := rowOf(a.RowStart); ok {
			a.Line, a.Row = line, row
		}
	}
	return t.Y(a.Pos)
}

// Block describes a block and where it currently is.
type Block struct {
	ID     BlockID
	Line   int     // the line it is attached to
	Side   Side    // above or below that line's text rows
	Order  int     // position among the blocks on the same side: lower is higher up
	Height float64 // as set, also while hidden
	Top    float64 // y of its top edge
	Hidden bool    // its line is inside a fold, so it takes no height
}

// Block returns the block with the given ID, if the tree has it.
func (t Tree) Block(id BlockID) (Block, bool) {
	_, it, before, ok := t.seekBlock(id)
	if !ok {
		return Block{}, false
	}
	return t.describe(&it, before), true
}

func (t Tree) describe(it *item, before place) Block {
	return Block{
		ID: it.id, Line: ownerLine(it, before.lines, t.Count()), Side: it.side, Order: it.order,
		Height: it.h.pixels(), Top: before.height(t.rowH).pixels(), Hidden: it.hidden,
	}
}

// ownerLine is the line a block is attached to, given the number of lines
// before it in the sequence: an Above block belongs to the line that
// follows it, a Below block to the line that precedes it. Without any
// lines it reports 0.
func ownerLine(b *item, linesBefore, count int) int {
	if b.side == Above {
		return max(min(linesBefore, count-1), 0)
	}
	return max(linesBefore-1, 0)
}

// BlocksOn yields the blocks attached to lines first..last, top to
// bottom, hidden ones included. It costs O(log n) plus the nodes in the
// range. A tree without lines yields all its blocks.
func (t Tree) BlocksOn(first, last int) iter.Seq[Block] {
	return func(yield func(Block) bool) {
		n := t.Count()
		first, last = max(first, 0), min(last, n-1)
		if n == 0 {
			first, last = 0, 0
		}
		// The first item that reaches line first is the run holding it,
		// or the run ending just above it; either way every block of
		// line first comes later.
		c, before := sumtree.SeekBy(t.items, byPlace, func(p place) bool { return p.lines >= first })
		for {
			it, ok := c.Item()
			if !ok {
				return
			}
			if !it.isBlock() {
				if before.lines > last {
					return
				}
			} else if line := ownerLine(&it, before.lines, n); line > last {
				return
			} else if line >= first && !yield(t.describe(&it, before)) {
				return
			}
			before = before.Add(byPlace.Item(&it))
			c.Next()
		}
	}
}

func (t Tree) checkLine(line int) {
	if line < 0 || line >= t.Count() {
		panic(fmt.Sprintf("rowtree: line %d out of range [0, %d)", line, t.Count()))
	}
}

func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }
