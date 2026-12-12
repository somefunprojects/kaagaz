package view

import "sort"

// A row block (a hunk's removed lines, drawn inside an excerpt) may hold
// tens of thousands of lines. Its height is the sum of its lines' wrapped
// rows; measuring them is laying each line out. R102: no frame does work
// that grows with what is not on screen, so a block's rows are measured a
// slice a frame (blockMeasure lines across the editor's blocks), a line not
// measured yet counting one row meanwhile, and painting finds the first
// line in view by the rows before each line (a binary search), not by a
// walk from the block's top.

// blockMeasure is how many lines of row blocks a frame measures.
const blockMeasure = 2000

// blockIndex is one block's rows: before[i] is the rows of lines 0..i-1
// for i <= done (the lines measured so far).
type blockIndex struct {
	lines  []string // the block's lines (their slice is the block's identity)
	wrapW  float32
	charW  float32
	tab    int
	before []int32
	done   int
}

// same reports whether x was measured for lines as the editor wraps now.
func (x *blockIndex) same(e *Editor, lines []string) bool {
	return x.wrapW == e.wrapW && x.charW == e.charW && x.tab == e.TabWidth && len(x.lines) == len(lines) &&
		(len(lines) == 0 || &x.lines[0] == &lines[0])
}

// total is the block's rows: measured, and one for each line not yet.
func (x *blockIndex) total() int {
	return int(x.before[x.done]) + len(x.lines) - x.done
}

// top is the rows before line i.
func (x *blockIndex) top(i int) int {
	if i <= x.done {
		return int(x.before[i])
	}
	return int(x.before[x.done]) + i - x.done
}

// lineAt is the line holding row r of the block (the last line for r past
// its end).
func (x *blockIndex) lineAt(r int) int {
	if r >= int(x.before[x.done]) {
		return min(len(x.lines)-1, x.done+r-int(x.before[x.done]))
	}
	return sort.Search(x.done, func(i int) bool { return int(x.before[i+1]) > r })
}

// blockIdx is the index of block b, made or measured afresh when its lines
// or the wrap changed.
func (e *Editor) blockIdx(b RowBlock) *blockIndex {
	if e.blkRows == nil {
		e.blkRows = map[uint64]*blockIndex{}
	}
	x := e.blkRows[b.Key]
	if x == nil || !x.same(e, b.Lines) {
		x = &blockIndex{lines: b.Lines, wrapW: e.wrapW, charW: e.charW, tab: e.TabWidth, before: make([]int32, 1, len(b.Lines)+1)}
		e.blkRows[b.Key] = x
	}
	return x
}

// measure lays out up to n more lines of x; it returns how many it did.
func (e *Editor) measure(x *blockIndex, n int) int {
	did := 0
	for ; x.done < len(x.lines) && did < n; did++ {
		rows := 1
		if e.wrapW > 0 && e.shaper != nil {
			if _, w := e.blockWrap(x.lines[x.done]); w != nil {
				rows = w.rows()
			}
		}
		x.before = append(x.before, x.before[x.done]+int32(rows))
		x.done++
	}
	return did
}
