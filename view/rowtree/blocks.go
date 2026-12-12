package rowtree

import (
	"math"
	"slices"

	"github.com/somefunprojects/kaagaz/sumtree"
)

// AddBlock attaches a block of the given height above or below line and
// returns its ID. Among the blocks on the same side of the line, lower
// order is higher up; equal orders go by ID, so by default a newer block
// goes below older ones. It panics if line is out of range or the height
// is negative, infinite or NaN, or side is not Above or Below. If the
// block would make the window taller than MaxTotalHeight it is not added
// (see Err) and the ID is 0.
func (t Tree) AddBlock(line int, side Side, order int, height float64) (Tree, BlockID) {
	if t.lost() {
		return t, 0
	}
	t.checkLine(line)
	checkSide(side)
	h := toUnits(height)
	u := t
	u.lastID++
	u = u.place(item{id: u.lastID, side: side, order: order, h: h}, line)
	if u.total() > maxTotal {
		return t.settle(u, "AddBlock", nil), 0
	}
	return u, u.lastID
}

// ResizeBlock sets a block's height, as when a comment thread grows. It
// reports false, changing nothing, if there is no such block, or if the
// window would be taller than MaxTotalHeight (see Err). It panics if the
// height is negative, infinite or NaN.
func (t Tree) ResizeBlock(id BlockID, height float64) (Tree, bool) {
	if t.lost() {
		return t, false
	}
	h := toUnits(height)
	c, it, _, ok := t.seekBlock(id)
	if !ok {
		return t, false
	}
	it.h = h
	u := t
	u.items = t.items.Splice(c.Index(), c.Index()+1, it)
	if u.total() > maxTotal {
		return t.settle(u, "ResizeBlock", nil), false
	}
	return u, true
}

// MoveBlock attaches an existing block to another line or side, keeping
// its ID, order and height. It reports false, changing nothing, if there
// is no such block, or if the move, from a hidden line to one that shows,
// would make the window taller than MaxTotalHeight (see Err). It panics if
// line is out of range or side is not Above or Below.
func (t Tree) MoveBlock(id BlockID, line int, side Side) (Tree, bool) {
	if t.lost() {
		return t, false
	}
	t.checkLine(line)
	checkSide(side)
	u, b, ok := t.take(id)
	if !ok {
		return t, false
	}
	b.side, b.label = side, 0
	u = u.place(b, line)
	if u.total() > maxTotal {
		return t.settle(u, "MoveBlock", nil), false
	}
	return u, true
}

// RemoveBlock removes a block. It reports false, changing nothing, if
// there is no such block.
func (t Tree) RemoveBlock(id BlockID) (Tree, bool) {
	if t.lost() {
		return t, false
	}
	u, _, ok := t.take(id)
	return u, ok
}

// place puts block b, which has no label yet, on line.
func (t Tree) place(b item, line int) Tree {
	w := t.open(line, line)
	i := w.cut(line) // in front of the line's run: among its Above blocks
	if b.side == Below {
		i = w.cut(line + 1) // in front of the next run: the same group as the line's Below blocks
	}
	w.items = slices.Insert(w.items, i, b)
	t, _ = t.commit(&w, false) // blocks have no part in the rule about headers
	return t
}

// take removes a block and returns it.
func (t Tree) take(id BlockID) (Tree, item, bool) {
	_, b, before, ok := t.seekBlock(id)
	if !ok {
		return t, item{}, false
	}
	// Go through a window, because the runs on either side of the block
	// may now be one.
	line := ownerLine(&b, before.lines, t.Count())
	w := t.open(line, line)
	i := slices.IndexFunc(w.items, func(it item) bool { return it.id == id })
	w.items = slices.Delete(w.items, i, i+1)
	t, _ = t.commit(&w, false)
	c2 := t.index.Seek(func(m maxID) bool { return m >= maxID(id) })
	t.index = t.index.Splice(c2.Index(), c2.Index()+1)
	return t, b, true
}

// Finding a block by ID.
//
// The tree is ordered by line, and a block's line changes whenever lines
// above it come or go, so an ID cannot be mapped to a position directly.
// Instead every block carries a label, a number that only has to increase
// along the sequence. A summary records the last label under it, which
// makes "the block with label L" an ordinary seek; the index, a second
// small tree sorted by ID, maps IDs to labels. Line splices touch neither
// labels nor index.
//
// A new block takes a label between its neighbours'. When two neighbours
// have no number left between them, every block is relabelled with even
// spacing, which costs O(nodes) but needs dozens of insertions into one
// ever-narrowing gap to provoke.

// labelStride is the gap left after the last label when a block is added
// with no block after it, and the most a new label is placed above its
// predecessor. Appending in document order, the common way to add many
// blocks, therefore never narrows a gap.
const labelStride = 1 << 32

// labelBetween picks a label in (lo, hi), or above lo if there is no hi.
func labelBetween(lo, hi uint64, bounded bool) (uint64, bool) {
	if !bounded {
		hi = math.MaxUint64
	}
	if hi-lo < 2 {
		return 0, false
	}
	return lo + min(labelStride, (hi-lo)/2), true
}

// seekBlock returns a cursor at block id, the block, and what lies above
// it.
func (t Tree) seekBlock(id BlockID) (c cursor, b item, before place, ok bool) {
	ic := t.index.Seek(func(m maxID) bool { return m >= maxID(id) })
	e, ok := ic.Item()
	if !ok || e.id != id {
		return c, b, before, false
	}
	c, at := sumtree.SeekBy(t.items, byLabel, func(l labelled) bool { return l.label >= e.label })
	b, _ = c.Item()
	return c, b, at.place, true
}

// setLabel records a block's label in the index.
func (t *Tree) setLabel(id BlockID, label uint64) {
	c := t.index.Seek(func(m maxID) bool { return m >= maxID(id) })
	i, j := c.Index(), c.Index()
	if e, ok := c.Item(); ok && e.id == id {
		j++
	}
	t.index = t.index.Splice(i, j, entry{id, label})
}

// relabel makes the labels of a canonical window increase again, after an
// edit that added or reordered blocks, and updates the index. The blocks
// that had labels share those same labels out in their new order; a new
// block gets one between its neighbours. It reports false if a new block
// found no room, in which case the caller must relabelAll.
func (t *Tree) relabel(w *window) bool {
	var old []uint64
	blocks := 0
	for i := range w.items {
		if it := &w.items[i]; it.isBlock() {
			blocks++
			if it.label != 0 {
				old = append(old, it.label)
			}
		}
	}
	if slices.IsSorted(old) {
		if len(old) == blocks {
			return true // nothing new, nothing moved
		}
	} else {
		slices.Sort(old)
	}
	ok := true
	prev := w.lo
	for i := range w.items {
		it := &w.items[i]
		if !it.isBlock() {
			continue
		}
		label := prev // a duplicate, if there is no room: relabelAll will fix it
		if it.label != 0 {
			label, old = old[0], old[1:]
		} else {
			next, bounded := uint64(0), false
			if len(old) > 0 {
				next, bounded = old[0], true
			} else if c := w.end; c.SeekForward(func(s summary) bool { return s.label != 0 }) {
				b, _ := c.Item()
				next, bounded = b.label, true
			}
			if l, fits := labelBetween(prev, next, bounded); fits {
				label = l
			} else {
				ok = false
			}
		}
		if label != it.label {
			it.label = label
			t.setLabel(it.id, label)
		}
		prev = label
	}
	return ok
}

// relabelAll gives every block a fresh, evenly spaced label and rebuilds
// the index.
func (t Tree) relabelAll() Tree {
	all := t.all()
	blocks := 0
	for i := range all {
		if all[i].isBlock() {
			blocks++
		}
	}
	step := min(labelStride, math.MaxUint64/uint64(blocks+1))
	entries := make([]entry, 0, blocks)
	label := uint64(0)
	for i := range all {
		if it := &all[i]; it.isBlock() {
			label += step
			it.label = label
			entries = append(entries, entry{it.id, label})
		}
	}
	slices.SortFunc(entries, func(a, b entry) int {
		if a.id < b.id {
			return -1
		}
		return 1
	})
	t.items = sumtree.FromSlice(all)
	t.index = sumtree.FromSlice(entries)
	return t
}
