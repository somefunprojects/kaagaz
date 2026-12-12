// Package sumtree implements a persistent B+tree whose nodes cache a monoid
// summary of their subtree. Any quantity that grows monotonically along the
// sequence and can be read off a summary (item count, byte offset, line
// number, ...) can therefore be searched in O(log n).
//
// A Tree is an immutable value. Every operation returns a new Tree that
// shares all untouched nodes with the old one, so keeping a snapshot costs a
// pointer copy. Batches of edits can go through a Mutable instead, which
// edits in place the nodes it created itself and copies everything else.
//
// Shape invariants, which every operation preserves and the tests check:
//
//   - all leaves are at the same depth;
//   - every node except the root holds between minFan and maxFan entries;
//   - every node's cached summary and item count are the folds of its
//     entries' summaries and counts.
package sumtree

import "fmt"

// Summary is a monoid: Add must be associative, and the zero value of S
// must be its identity. Summaries are combined left to right; Add need not
// be commutative.
type Summary[S any] interface {
	Add(S) S
}

// Item is an element stored in a Tree. Summary is called often (every seek
// folds the summaries of the entries it passes), so it should be cheap,
// typically a read of a precomputed field.
type Item[S any] interface {
	Summary() S
}

// Tree is an immutable sequence of items. The zero value is the empty tree.
// Copying a Tree is O(1) and the copy is unaffected by later operations on
// either value.
type Tree[T Item[S], S Summary[S]] struct {
	// root is nil for the empty tree. Keeping a Tree one pointer wide makes
	// snapshots a word copy and lets a Tree be passed as a Source without
	// allocating.
	root *sub[T, S]
}

func treeOf[T Item[S], S Summary[S]](s sub[T, S]) Tree[T, S] {
	if s.empty() {
		return Tree[T, S]{}
	}
	return Tree[T, S]{&s}
}

func (t Tree[T, S]) top() sub[T, S] {
	if t.root == nil {
		return sub[T, S]{}
	}
	return *t.root
}

// FromSlice builds a tree holding items, in order, in O(len(items)). The
// leaves are packed as full as the shape invariants allow.
func FromSlice[T Item[S], S Summary[S]](items []T) Tree[T, S] {
	return treeOf(build(items, nil))
}

// Len returns the number of items in O(1).
func (t Tree[T, S]) Len() int { return t.top().count }

// Summary returns the fold of all item summaries in O(1).
func (t Tree[T, S]) Summary() S { return t.top().sum }

// Seek returns a cursor at the first item i for which pred, applied to the
// summary of items [0, i], is true. pred must be monotone: once true for a
// prefix it must stay true for every longer prefix. If pred is false for
// the whole tree the cursor is at the end (Index() == Len()).
//
// Choosing between "at or after" and "strictly after" a boundary is done by
// the predicate, e.g. s.Bytes >= off finds the item ending at off while
// s.Bytes > off finds the item starting at off. SeekBy does the same with a
// cheaper measure.
func (t Tree[T, S]) Seek(pred func(S) bool) Cursor[T, S] {
	return seek(t.top(), pred)
}

// Split returns the trees holding items [0, i) and [i, Len()). It costs
// O(log n) and shares all nodes off the split path. It panics if i is out
// of range.
func (t Tree[T, S]) Split(i int) (left, right Tree[T, S]) {
	checkRange(i, i, t.Len())
	l, r := split(t.top(), i, nil)
	return treeOf(collapse(l)), treeOf(collapse(r))
}

// Concat returns the tree holding the items of t followed by those of u, in
// O(log n).
func (t Tree[T, S]) Concat(u Tree[T, S]) Tree[T, S] {
	return treeOf(concat(t.top(), u.top(), nil))
}

// Splice returns a tree in which items [from, to) are replaced by ins. It
// costs O(log n + len(ins)). It panics unless 0 <= from <= to <= Len().
func (t Tree[T, S]) Splice(from, to int, ins ...T) Tree[T, S] {
	checkRange(from, to, t.Len())
	return treeOf(splice(t.top(), from, to, ins, nil))
}

// Mutable returns a Mutable whose initial contents are t. t itself is
// never modified.
func (t Tree[T, S]) Mutable() *Mutable[T, S] {
	return &Mutable[T, S]{root: t.top()}
}

func checkRange(from, to, n int) {
	if from < 0 || from > to || to > n {
		panic(fmt.Sprintf("sumtree: range [%d, %d) out of bounds [0, %d]", from, to, n))
	}
}
