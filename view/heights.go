package view

import "github.com/somefunprojects/kaagaz/internal/work"

// The list's item heights as prefix sums (a Fenwick tree), for the
// scrollbar's extent, its ticks' places and the grip's place, without a
// pass over every item each frame (R102: a review of 5000 files is some
// 30 000 items). The index is made again when the snapshot, the width or
// the line height change; each frame, the items whose height may have
// changed since are measured again: those with an editor (laid out), those
// painted (headers laid out), and those whose editor went. An item off
// screen keeps the height it was last measured at, which is the one a pass
// would give it too (it is laid out only on screen).
//
// A snapshot made of blocks (Blocked: a review's segments, one file's run
// each) keeps, in the next snapshot, the heights of every block shown
// again: one file's rows made again measure that file's items only (R103
// Stage 0 part 3). The index is two levels: each block's items, and the
// blocks' totals.

// Shaped is a SourceSnapshot that can give an item as its height needs it
// (ID, Kind, Folded, Head kind, EstLines) without the work Item does for
// the screen: the index measures every item of a new snapshot once.
type Shaped interface {
	Shape(i int) Item
}

// Blocked is a SourceSnapshot made of blocks of consecutive items. A block
// with the same key and id as one of the snapshot before has the same
// items, laid out the same way: its heights (and its items' scrollbar
// ticks) carry over. Keys ascend with k.
type Blocked interface {
	Blocks() int
	Block(k int) (key uint64, id any, start, n int)
	BlockAt(i int) int
}

// sums is a Fenwick tree over heights h.
type sums struct {
	h    []Units
	tree []Units // 1-based
}

func (x *sums) build(h []Units) {
	x.h = h
	if cap(x.tree) >= len(h)+1 {
		x.tree = x.tree[:len(h)+1]
		clear(x.tree)
	} else {
		x.tree = make([]Units, len(h)+1)
	}
	for i, v := range h {
		k := i + 1
		x.tree[k] += v
		if p := k + (k & -k); p <= len(h) {
			x.tree[p] += x.tree[k]
		}
	}
}

func (x *sums) set(i int, v Units) {
	d := v - x.h[i]
	if d == 0 {
		return
	}
	x.h[i] = v
	for k := i + 1; k < len(x.tree); k += k & -k {
		x.tree[k] += d
	}
}

// prefix is the sum of the heights 0..i-1.
func (x *sums) prefix(i int) Units {
	var s Units
	for k := min(i, len(x.h)); k > 0; k -= k & -k {
		s += x.tree[k]
	}
	return s
}

func (x *sums) total() Units { return x.prefix(len(x.h)) }

// find is the entry at u and how far into it u is (the last entry and
// past its top, for u at or past the end); ok is false with none.
func (x *sums) find(u Units) (int, Units, bool) {
	n := len(x.h)
	if n == 0 {
		return 0, u, false
	}
	pos, rest := 0, u
	step := 1
	for step*2 <= n {
		step *= 2
	}
	for ; step > 0; step /= 2 {
		if k := pos + step; k <= n && x.tree[k] <= rest {
			pos, rest = k, rest-x.tree[k]
		}
	}
	if pos >= n {
		return n - 1, rest + x.h[n-1], true
	}
	return pos, rest, true
}

// blockH is one block's items' heights.
type blockH struct {
	key   uint64
	id    any
	start int
	sums
	next int // items below next are measured; the others are at the estimate
}

type heightIndex struct {
	snap   SourceSnapshot
	w      float32
	lineH  float32
	blocks []*blockH
	top    sums // the blocks' totals
	dirty  []ItemID
	// todo: the blocks with items still at the estimate, in order
	todo []int
	// ver counts the changes of any height (ticks placed at one are placed
	// again only after another); fresh, the blocks the last rebuild did not
	// carry over (their items' ticks are asked again); blocked, the
	// snapshot is a Blocked one
	spare    []*blockH
	ver      uint64
	fresh    []int
	blocked  bool
	prevSnap SourceSnapshot // the snapshot before the last rebuild's
	// gone: the blocks of prevSnap the last rebuild did not carry over
	// (their items' ticks are taken down at once: listlane.go)
	gone []span
	// what moved under ticks placed before (takeMoved): low, the top of
	// the highest item whose height or place changed (all above it is
	// where it was); drift, a bound on how far anything below moved
	moved bool
	low   Units
	drift Units
}

// span is a run of items, [start, start+n), of the block id.
type span struct {
	start, n int
	id       any
}

// driftAll is a drift that moves everything (a new width, a snapshot not
// made of blocks): the ticks below low are all stale.
const driftAll = Units(1) << 60

// markMoved records that items at and below at may have moved by d.
func (x *heightIndex) markMoved(at, d Units) {
	if !x.moved || at < x.low {
		x.low = at
	}
	x.moved = true
	x.drift = min(driftAll, x.drift+max(d, -d))
}

// takeMoved is what moved since the last call (listlane.go).
func (x *heightIndex) takeMoved() (moved bool, low, drift Units) {
	moved, low, drift = x.moved, x.low, x.drift
	x.moved, x.low, x.drift = false, 0, 0
	return
}

// heightSlice is how many items of a new snapshot (or width, or line
// height) a frame measures beyond those it shows (R102: a new snapshot of
// 30 000 items is not read whole in the frame that takes it in). The ones
// not measured yet count at the last index's mean height meanwhile: the
// scrollbar's extent, grip and ticks are near for those frames, and the
// rows are laid out from the anchor item, never from the index. New blocks
// of no more items in all are measured at once; a block shown again is not
// measured.
const heightSlice = 512

// measuring reports whether items are still at the estimate (the list
// asks for another frame).
func (x *heightIndex) measuring() bool { return len(x.todo) > 0 }

// blockOf is the block of item i, and i's place in it.
func (x *heightIndex) blockOf(i int) (*blockH, int, int) {
	if len(x.blocks) == 1 {
		return x.blocks[0], 0, i
	}
	k := 0
	if b, ok := x.snap.(Blocked); ok {
		k = b.BlockAt(i)
	}
	if k >= len(x.blocks) {
		k = len(x.blocks) - 1
	}
	bl := x.blocks[k]
	return bl, k, i - bl.start
}

func (x *heightIndex) set(i int, v Units) {
	bl, k, j := x.blockOf(i)
	if j < 0 || j >= len(bl.h) {
		return
	}
	if bl.h[j] == v {
		return
	}
	x.markMoved(x.top.prefix(k)+bl.prefix(j), v-bl.h[j])
	x.ver++
	bl.set(j, v)
	x.top.set(k, bl.total())
}

// prefix is the sum of the heights of items 0..i-1: item i's top.
func (x *heightIndex) prefix(i int) Units {
	if len(x.blocks) == 0 {
		return 0
	}
	n := x.snap.Len()
	if i >= n {
		return x.top.total()
	}
	bl, k, j := x.blockOf(i)
	return x.top.prefix(k) + bl.prefix(j)
}

func (x *heightIndex) total() Units { return x.top.total() }

// find is the item at u down the list and how far into it u is (the last
// item and past its top, for u at or past the end).
func (x *heightIndex) find(u Units) (int, Units) {
	k, rest, ok := x.top.find(u)
	if !ok {
		return 0, u
	}
	bl := x.blocks[k]
	j, rest, ok := bl.find(rest)
	if !ok { // an empty block: the end of the list
		return max(0, x.snap.Len()-1), rest
	}
	return bl.start + j, rest
}

// paintedAt is the item at y px down the list by the heights as last
// synced, which are the last painted frame's until a frame syncs them
// again, and how far into it y is (laneAim).
func (l *List) paintedAt(y float64) (ItemID, Units, bool) {
	x := &l.heights
	if x.snap == nil || x.snap.Len() == 0 || len(x.blocks) == 0 {
		return 0, 0, false
	}
	i, dy := x.find(ToUnits(y))
	if i < 0 || i >= x.snap.Len() {
		return 0, 0, false
	}
	shape := x.snap.Item
	if s, ok := x.snap.(Shaped); ok {
		shape = s.Shape
	}
	return shape(i).ID, dy, true
}

// syncHeights brings the index to this frame (see above).
func (l *List) syncHeights() *heightIndex {
	x := &l.heights
	n := l.snap.Len()
	shape := l.snap.Item
	if s, ok := l.snap.(Shaped); ok {
		shape = s.Shape
	}
	left := heightSlice // this call's measuring of items not shown: one slice (R102)
	if x.snap != l.snap || x.w != l.size.X || x.lineH != l.lineH {
		left = l.rebuildHeights(shape)
	}
	if len(x.todo) > 0 && left > 0 { // a slice of the rest (heightSlice)
		for len(x.todo) > 0 && left > 0 {
			k := x.todo[0]
			bl := x.blocks[k]
			end := min(len(bl.h), bl.next+left)
			work.Add(work.Items, end-bl.next)
			at, d := x.top.prefix(k)+bl.prefix(bl.next), Units(0)
			for j := bl.next; j < end; j++ {
				v := l.height(shape(bl.start + j))
				d += max(v-bl.h[j], bl.h[j]-v)
				bl.set(j, v)
			}
			x.markMoved(at, d)
			left -= end - bl.next
			bl.next = end
			x.ver++
			x.top.set(k, bl.total())
			if bl.next >= len(bl.h) {
				x.todo = x.todo[1:]
			}
		}
	}
	measure := func(id ItemID) {
		work.Add(work.Items, 1)
		if i, ok := l.at(id); ok && i < n {
			x.set(i, l.height(l.snap.Item(i)))
		}
	}
	for id := range l.eds {
		measure(id)
	}
	for _, v := range l.vis {
		measure(v.id)
	}
	for _, id := range x.dirty {
		measure(id)
	}
	x.dirty = x.dirty[:0]
	return x
}

// rebuildHeights makes the index of a new snapshot, width or line height:
// the blocks shown again keep their heights (same width and line height).
func (l *List) rebuildHeights(shape func(int) Item) (left int) {
	x := &l.heights
	n := l.snap.Len()
	same := x.w == l.size.X && x.lineH == l.lineH
	est := ToUnits(3 * float64(l.lineH))
	if t := x.total(); len(x.blocks) > 0 && x.snap != nil && x.snap.Len() > 0 {
		est = t / Units(x.snap.Len())
	}
	old := x.blocks
	x.blocks, x.spare = x.spare[:0], old // two arrays of blocks, taken in turn: none made a rebuild
	x.todo, x.fresh = x.todo[:0], x.fresh[:0]
	x.ver++
	x.prevSnap = x.snap
	left = heightSlice // the new blocks' items this frame measures, all blocks together
	fresh := func(key uint64, id any, start, m int) *blockH {
		bl := &blockH{key: key, id: id, start: start}
		h := make([]Units, m)
		if m <= left {
			left -= m
			work.Add(work.Items, m)
			for j := range h {
				h[j] = l.height(shape(start + j))
			}
			bl.next = m
		} else {
			for j := range h {
				h[j] = est
			}
		}
		bl.build(h)
		return bl
	}
	_, x.blocked = l.snap.(Blocked)
	x.gone = x.gone[:0]
	if b, ok := l.snap.(Blocked); ok && same && x.snap != nil {
		// what moved (markMoved): the first block not where it was, and
		// the most any block kept moved; the old blocks' tops are summed
		// as the walk goes (the old totals are x.top.h until built below)
		nb := b.Blocks()
		work.Add(work.Items, nb/64) // the blocks' list: words
		o, last := 0, -1
		var oldTop, newTop, drift Units
		first := -1
		goneTo := func(to int) { // old blocks last+1..to-1: not carried over
			for q := last + 1; q < to; q++ {
				x.gone = append(x.gone, span{old[q].start, len(old[q].h), old[q].id})
			}
		}
		for k := 0; k < nb; k++ {
			key, id, start, m := b.Block(k)
			for o < len(old) && old[o].key < key {
				oldTop += x.top.h[o]
				o++
			}
			kept := o < len(old) && old[o].key == key && old[o].id == id && len(old[o].h) == m
			if kept {
				goneTo(o)
				if first < 0 && (o != last+1 || oldTop != newTop) {
					first = k
				}
				drift = max(drift, newTop-oldTop, oldTop-newTop)
				last = o
				bl := old[o] // its heights, at its new start (the old index is let go)
				bl.start = start
				x.blocks = append(x.blocks, bl)
			} else {
				if first < 0 {
					first = k
				}
				x.fresh = append(x.fresh, len(x.blocks))
				x.blocks = append(x.blocks, fresh(key, id, start, m))
			}
			newTop += x.blocks[len(x.blocks)-1].total()
		}
		goneTo(len(old))
		if first < 0 && last+1 < len(old) {
			first = nb // blocks taken off the end
		}
		if first >= 0 {
			defer func() { x.markMoved(x.top.prefix(first), drift) }()
		}
	} else if b, ok := l.snap.(Blocked); ok {
		// a new width or line height, or the first: every block measured
		// again, the kept ones' ticks as they were (their items are the same)
		nb := b.Blocks()
		work.Add(work.Items, nb/64)
		o := 0
		for k := 0; k < nb; k++ {
			key, id, start, m := b.Block(k)
			for o < len(old) && old[o].key < key {
				o++
			}
			if !(o < len(old) && old[o].key == key && old[o].id == id && len(old[o].h) == m) {
				x.fresh = append(x.fresh, len(x.blocks))
			}
			x.blocks = append(x.blocks, fresh(key, id, start, m))
		}
		x.markMoved(0, driftAll)
	} else {
		x.blocks = append(x.blocks, fresh(0, l.snap, 0, n))
		x.markMoved(0, driftAll)
	}
	totals := x.top.h[:0] // the last index's array: taken over (sums.build)
	for k, bl := range x.blocks {
		totals = append(totals, bl.total())
		if bl.next < len(bl.h) {
			x.todo = append(x.todo, k)
		}
	}
	x.top.build(totals)
	x.snap, x.w, x.lineH = l.snap, l.size.X, l.lineH // dirty stays: a block kept has items whose editors went (syncHeights measures them)
	return left
}

// blockID is the identity of the block item i is in: the snapshot's, or
// of a Blocked snapshot its block's (what an item's ticks were asked for:
// listlane.go).
func (l *List) blockID(i int) any {
	if b, ok := l.snap.(Blocked); ok && i >= 0 && i < l.snap.Len() {
		_, id, _, _ := b.Block(b.BlockAt(i))
		return id
	}
	return l.snap
}

// heightChanged notes that item id's height may have changed off screen
// (its editor went).
func (l *List) heightChanged(id ItemID) {
	l.heights.dirty = append(l.heights.dirty, id)
}
