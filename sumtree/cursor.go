package sumtree

// maxDepth bounds the number of branch levels a cursor can record. Every
// non-root node has at least minFan entries, so a tree with more branch
// levels would hold at least 2*minFan^maxDepth (about 10^11) items, more
// than fits in memory.
const maxDepth = 12

// Cursor is a position in a tree: an item index in [0, Len()], where
// Len() is the end position. A cursor reads the tree it was created from
// and stays valid while that tree is alive, except that a Mutable's
// cursors are invalidated by its next Splice.
type Cursor[T Item[S], S Summary[S]] struct {
	path  [maxDepth]frame[T, S] // the branches from the root down to the leaf's parent
	depth int
	leaf  *leaf[T, S]
	li    int // entry index in leaf; leaf.n at the end position
	index int
	total int
	// prefix is the summary of items [0, index) unless stale (after a
	// seek by measure, or after Prev: summaries have no inverse).
	prefix S
	stale  bool
}

type frame[T Item[S], S Summary[S]] struct {
	b *branch[T, S]
	i int
}

// Source is a tree a cursor can be created from: a Tree or a *Mutable.
type Source[T Item[S], S Summary[S]] interface {
	top() sub[T, S]
}

// Measure projects summaries onto a smaller monoid D, so that a seek can
// accumulate only the quantities it compares instead of whole summaries.
// Summary must agree with Item: the D of a subtree is the fold of the D of
// its items. The functions take pointers so that large summaries are not
// copied.
type Measure[T Item[S], S Summary[S], D Summary[D]] struct {
	Summary func(*S) D
	Item    func(*T) D
}

// SeekBy is Seek with the predicate applied to prefixes measured by m. It
// returns the cursor and the measure of the items before it. Use it on hot
// paths: folding a small D costs much less than folding full summaries.
func SeekBy[T Item[S], S Summary[S], D Summary[D]](src Source[T, S], m Measure[T, S, D], pred func(D) bool) (Cursor[T, S], D) {
	root := src.top()
	c := Cursor[T, S]{total: root.count, stale: true}
	var acc D
	n := root.node
	for b := n.branch; b != nil; b = n.branch {
		i := 0
		for ; i < b.n; i++ {
			next := acc.Add(m.Summary(&b.sums[i]))
			if pred(next) {
				break
			}
			acc = next
			c.index += b.counts[i]
		}
		if i == b.n { // only possible at the root; see seek
			c.toEnd(root)
			return c, acc
		}
		c.path[c.depth] = frame[T, S]{b, i}
		c.depth++
		n = b.kids[i]
	}
	if l := n.leaf; l != nil {
		i := 0
		for ; i < l.n; i++ {
			next := acc.Add(m.Item(&l.items[i]))
			if pred(next) {
				break
			}
			acc = next
			c.index++
		}
		c.leaf, c.li = l, i
	}
	return c, acc
}

func seek[T Item[S], S Summary[S]](root sub[T, S], pred func(S) bool) Cursor[T, S] {
	c := Cursor[T, S]{total: root.count}
	n := root.node
	for b := n.branch; b != nil; b = n.branch {
		i := 0
		for ; i < b.n; i++ {
			next := c.prefix.Add(b.sums[i])
			if pred(next) {
				break
			}
			c.prefix = next
			c.index += b.counts[i]
		}
		if i == b.n {
			// Only possible at the root: if a parent's prefix through this
			// node satisfied pred, so does some prefix inside it (Add is
			// associative and pred monotone). Park at the end.
			c.toEnd(root)
			return c
		}
		c.path[c.depth] = frame[T, S]{b, i}
		c.depth++
		n = b.kids[i]
	}
	if l := n.leaf; l != nil {
		i := 0
		for ; i < l.n; i++ {
			next := c.prefix.Add(l.items[i].Summary())
			if pred(next) {
				break
			}
			c.prefix = next
			c.index++
		}
		c.leaf, c.li = l, i // i == l.n only for a leaf root: the end
	}
	return c
}

// toEnd parks c at the end position of the tree root: the path to the last
// leaf, one past its last entry. The prefix is then the whole tree's.
func (c *Cursor[T, S]) toEnd(root sub[T, S]) {
	c.depth, c.index, c.prefix, c.stale = 0, root.count, root.sum, false
	n := root.node
	for b := n.branch; b != nil; b = n.branch {
		c.path[c.depth] = frame[T, S]{b, b.n - 1}
		c.depth++
		n = b.kids[b.n-1]
	}
	c.leaf, c.li = n.leaf, n.leaf.n
}

// Index returns the cursor's position, the number of items before it.
func (c *Cursor[T, S]) Index() int { return c.index }

// Item returns the item at the cursor, or false at the end.
func (c *Cursor[T, S]) Item() (T, bool) {
	if c.index >= c.total {
		var zero T
		return zero, false
	}
	return c.leaf.items[c.li], true
}

// Prefix returns the summary of the items before the cursor.
func (c *Cursor[T, S]) Prefix() S {
	if c.stale {
		var sum S
		for _, f := range c.path[:c.depth] {
			for j := range f.i {
				sum = sum.Add(f.b.sums[j])
			}
		}
		for j := range c.li {
			sum = sum.Add(c.leaf.items[j].Summary())
		}
		c.prefix, c.stale = sum, false
	}
	return c.prefix
}

// Next moves to the next item and reports whether there is one; at the
// last item it moves to the end position and returns false.
func (c *Cursor[T, S]) Next() bool {
	if c.index >= c.total {
		return false
	}
	if !c.stale {
		c.prefix = c.prefix.Add(c.leaf.items[c.li].Summary())
	}
	c.index++
	if c.li++; c.li < c.leaf.n {
		return true
	}
	for d := c.depth - 1; d >= 0; d-- {
		if f := &c.path[d]; f.i+1 < f.b.n {
			f.i++
			c.descend(d, func(*branch[T, S]) int { return 0 })
			return true
		}
	}
	return false // c.li == c.leaf.n: the end position
}

// SeekForward moves the cursor forward to the first item, from the one at
// the cursor on, for which pred is true of the summary of the items from
// the cursor's position through that item, and reports whether there is
// one; if not, it moves to the end and returns false. pred must be
// monotone over those growing runs. Whole subtrees are skipped while the
// run through them still fails pred, so one search costs O(log n) however
// far it goes. It exists for sorted batches: finding, among markers sorted
// by start, the next one that reaches a position.
func (c *Cursor[T, S]) SeekForward(pred func(S) bool) bool {
	if c.index >= c.total {
		return false
	}
	var acc S
	defer func() {
		if !c.stale {
			c.prefix = c.prefix.Add(acc)
		}
	}()
	// The rest of the current leaf.
	for ; c.li < c.leaf.n; c.li++ {
		s := c.leaf.items[c.li].Summary()
		if pred(acc.Add(s)) {
			return true
		}
		acc = acc.Add(s)
		c.index++
	}
	// Climb until a later sibling's run satisfies pred, then go down into it.
	for d := c.depth - 1; d >= 0; d-- {
		f := &c.path[d]
		for f.i+1 < f.b.n {
			f.i++
			s := f.b.sums[f.i]
			if pred(acc.Add(s)) {
				c.searchDown(d, pred, &acc)
				return true
			}
			acc = acc.Add(s)
			c.index += f.b.counts[f.i]
		}
	}
	// Nothing satisfies pred. Every level now points at its last entry, so
	// the path leads to the last leaf: park one past its last item.
	for d := 0; d+1 < c.depth; d++ {
		f := c.path[d]
		b := f.b.kids[f.i].branch
		c.path[d+1] = frame[T, S]{b, b.n - 1}
	}
	if c.depth > 0 {
		f := c.path[c.depth-1]
		c.leaf = f.b.kids[f.i].leaf
	}
	c.li = c.leaf.n
	return false
}

// searchDown descends from path[d], whose entry completes a run that
// satisfies pred after acc, to the first item that does, skipping the
// entries before it at each level.
func (c *Cursor[T, S]) searchDown(d int, pred func(S) bool, acc *S) {
	for ; d+1 < c.depth; d++ {
		f := c.path[d]
		b := f.b.kids[f.i].branch
		k := 0
		for ; k < b.n-1; k++ {
			next := (*acc).Add(b.sums[k])
			if pred(next) {
				break
			}
			*acc = next
			c.index += b.counts[k]
		}
		c.path[d+1] = frame[T, S]{b, k}
	}
	f := c.path[c.depth-1]
	c.leaf, c.li = f.b.kids[f.i].leaf, 0
	for ; c.li < c.leaf.n-1; c.li++ {
		next := (*acc).Add(c.leaf.items[c.li].Summary())
		if pred(next) {
			break
		}
		*acc = next
		c.index++
	}
}

// Prev moves to the previous item and reports whether it did; at index 0
// it returns false without moving. The prefix is recomputed lazily, so a
// backward scan costs O(1) amortised per step.
func (c *Cursor[T, S]) Prev() bool {
	if c.index == 0 {
		return false
	}
	c.index--
	c.stale = true
	if c.li > 0 {
		c.li--
		return true
	}
	for d := c.depth - 1; d >= 0; d-- {
		if f := &c.path[d]; f.i > 0 {
			f.i--
			c.descend(d, func(b *branch[T, S]) int { return b.n - 1 })
			c.li = c.leaf.n - 1
			return true
		}
	}
	panic("sumtree: cursor path inconsistent with index")
}

// descend refreshes the path below level d after path[d].i changed,
// entering each lower branch at the entry pick chooses, and sets the leaf
// (with li = 0).
func (c *Cursor[T, S]) descend(d int, pick func(*branch[T, S]) int) {
	for ; d+1 < c.depth; d++ {
		f := c.path[d]
		b := f.b.kids[f.i].branch
		c.path[d+1] = frame[T, S]{b, pick(b)}
	}
	f := c.path[c.depth-1]
	c.leaf, c.li = f.b.kids[f.i].leaf, 0
}
