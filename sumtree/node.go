package sumtree

// Fan-out bounds. Every node except the root holds between minFan and
// maxFan entries. maxFan must be at least 2*minFan-1 so that an
// overflowing node (maxFan+1 entries) splits into two legal halves and two
// underfull neighbours always merge into one legal node.
const (
	minFan = 8
	maxFan = 16
)

// Layout. Leaves hold items and nothing else. A branch holds, for each
// child, the child's summary and item count next to the child pointer, in
// three parallel arrays: a seek scans one contiguous array of summaries per
// level instead of dereferencing every child, and leaves carry no per-child
// bookkeeping. The root's totals live in the Tree value.

type leaf[T Item[S], S Summary[S]] struct {
	owner *owner
	n     int
	items [maxFan]T
}

type branch[T Item[S], S Summary[S]] struct {
	owner  *owner
	n      int
	height int // >= 1; children are leaves when height == 1
	// One spare slot lets an insertion overflow before the node splits.
	sums   [maxFan + 1]S
	counts [maxFan + 1]int
	kids   [maxFan + 1]node[T, S]
}

// node refers to a leaf or a branch (exactly one field is set), or to
// nothing in the empty tree.
type node[T Item[S], S Summary[S]] struct {
	leaf   *leaf[T, S]
	branch *branch[T, S]
}

// sub is a subtree together with its totals: what a branch stores per child
// and a Tree stores for its root.
type sub[T Item[S], S Summary[S]] struct {
	node  node[T, S]
	sum   S
	count int
}

func (s sub[T, S]) empty() bool { return s.node.leaf == nil && s.node.branch == nil }

func (s sub[T, S]) height() int {
	if s.node.branch != nil {
		return s.node.branch.height
	}
	return 0
}

// width returns the number of entries of the subtree's top node.
func (s sub[T, S]) width() int {
	switch {
	case s.node.branch != nil:
		return s.node.branch.n
	case s.node.leaf != nil:
		return s.node.leaf.n
	}
	return 0
}

// ---- leaves ----

func newLeaf[T Item[S], S Summary[S]](items []T, own *owner) sub[T, S] {
	l := &leaf[T, S]{owner: own}
	return l.set(items)
}

// mut returns l itself if own owns it, else an owned copy of l.
func (l *leaf[T, S]) mut(own *owner) *leaf[T, S] {
	if own != nil && l.owner == own {
		return l
	}
	c := *l
	c.owner = own
	return &c
}

// set stores items (which must not alias l.items) and returns l as a sub.
// Slots beyond the new length are zeroed so that the node does not keep
// dropped items alive.
func (l *leaf[T, S]) set(items []T) sub[T, S] {
	if len(items) < l.n {
		clear(l.items[len(items):l.n])
	}
	l.n = copy(l.items[:], items)
	return l.sub()
}

func (l *leaf[T, S]) sub() sub[T, S] {
	var sum S
	for i := range l.n {
		sum = sum.Add(l.items[i].Summary())
	}
	return sub[T, S]{node[T, S]{leaf: l}, sum, l.n}
}

// splice replaces items [from, to) of l with ins, returning l's
// replacement as one or two leaves (the second empty if unused). A lone
// result may be underfull.
func (l *leaf[T, S]) splice(from, to int, ins []T, own *owner) (a, b sub[T, S]) {
	total := l.n - (to - from) + len(ins)
	if total <= maxFan {
		w := l.mut(own)
		copy(w.items[from+len(ins):total], l.items[to:l.n]) // copy handles overlap
		copy(w.items[from:], ins)
		if total < l.n {
			clear(w.items[total:l.n])
		}
		w.n = total
		return w.sub(), b
	}
	var buf [2 * maxFan]T
	items := append(append(append(buf[:0], l.items[:from]...), ins...), l.items[to:l.n]...)
	return l.pack(items, own)
}

// pack stores items (which must not alias l.items) in l, or in l and a new
// right sibling if they do not fit in one leaf.
func (l *leaf[T, S]) pack(items []T, own *owner) (a, b sub[T, S]) {
	w := l.mut(own)
	if len(items) <= maxFan {
		return w.set(items), b
	}
	half := len(items) / 2
	return w.set(items[:half]), newLeaf[T, S](items[half:], own)
}

// ---- branches ----

func newBranch[T Item[S], S Summary[S]](height int, kids []sub[T, S], own *owner) sub[T, S] {
	b := &branch[T, S]{owner: own, height: height}
	return b.set(kids)
}

// set stores kids as b's children and returns b as a sub.
func (b *branch[T, S]) set(kids []sub[T, S]) sub[T, S] {
	if len(kids) < b.n {
		clear(b.kids[len(kids):b.n])
		clear(b.sums[len(kids):b.n])
	}
	for i, k := range kids {
		b.put(i, k)
	}
	b.n = len(kids)
	return b.sub()
}

func (b *branch[T, S]) mut(own *owner) *branch[T, S] {
	if own != nil && b.owner == own {
		return b
	}
	c := *b
	c.owner = own
	return &c
}

func (b *branch[T, S]) kid(i int) sub[T, S] {
	return sub[T, S]{b.kids[i], b.sums[i], b.counts[i]}
}

func (b *branch[T, S]) put(i int, s sub[T, S]) {
	b.kids[i], b.sums[i], b.counts[i] = s.node, s.sum, s.count
}

// replace replaces children [lo, hi) with x, and y unless it is empty. The
// node may overflow by one; finish splits it.
func (b *branch[T, S]) replace(lo, hi int, x, y sub[T, S]) {
	add := 1
	if !y.empty() {
		add = 2
	}
	n := b.n - (hi - lo) + add
	copy(b.kids[lo+add:n], b.kids[hi:b.n])
	copy(b.sums[lo+add:n], b.sums[hi:b.n])
	copy(b.counts[lo+add:n], b.counts[hi:b.n])
	if n < b.n {
		clear(b.kids[n:b.n])
		clear(b.sums[n:b.n])
	}
	b.n = n
	b.put(lo, x)
	if add == 2 {
		b.put(lo+1, y)
	}
}

func (b *branch[T, S]) sub() sub[T, S] {
	var sum S
	count := 0
	for i := range b.n {
		sum = sum.Add(b.sums[i])
		count += b.counts[i]
	}
	return sub[T, S]{node[T, S]{branch: b}, sum, count}
}

// finish returns b as one sub, or as two if it overflowed.
func (b *branch[T, S]) finish(own *owner) (x, y sub[T, S]) {
	if b.n <= maxFan {
		return b.sub(), y
	}
	half := b.n / 2
	r := &branch[T, S]{owner: own, height: b.height, n: b.n - half}
	copy(r.kids[:], b.kids[half:b.n])
	copy(r.sums[:], b.sums[half:b.n])
	copy(r.counts[:], b.counts[half:b.n])
	clear(b.kids[half:b.n])
	clear(b.sums[half:b.n])
	b.n = half
	return b.sub(), r.sub()
}

// slice returns a new branch holding children [lo, hi) of b, or an empty
// sub if the range is empty.
func (b *branch[T, S]) slice(lo, hi int, own *owner) sub[T, S] {
	if lo == hi {
		return sub[T, S]{}
	}
	r := &branch[T, S]{owner: own, height: b.height, n: hi - lo}
	copy(r.kids[:], b.kids[lo:hi])
	copy(r.sums[:], b.sums[lo:hi])
	copy(r.counts[:], b.counts[lo:hi])
	return r.sub()
}

// locate returns the child holding item i and the number of items before
// it. i == count maps to the last child.
func (b *branch[T, S]) locate(i int) (k, before int) {
	last := b.n - 1
	for k = 0; k < last; k++ {
		if i < before+b.counts[k] {
			return k, before
		}
		before += b.counts[k]
	}
	return last, before
}

// ---- whole subtrees ----

// balancePair returns l and r, adjacent subtrees of equal height, as one or
// two subtrees holding the same items in order. The results are legal
// unless l and r together hold fewer than minFan entries: a merge keeps at
// most maxFan entries, and a split of more than maxFan leaves at least
// minFan on each side.
func balancePair[T Item[S], S Summary[S]](l, r sub[T, S], own *owner) (a, b sub[T, S]) {
	if l.width() >= minFan && r.width() >= minFan {
		return l, r
	}
	if l.node.leaf != nil {
		var buf [2 * maxFan]T
		x, y := l.node.leaf, r.node.leaf
		return x.pack(append(append(buf[:0], x.items[:x.n]...), y.items[:y.n]...), own)
	}
	var buf [2 * maxFan]sub[T, S]
	es := buf[:0]
	for _, br := range []*branch[T, S]{l.node.branch, r.node.branch} {
		for i := range br.n {
			es = append(es, br.kid(i))
		}
	}
	w := l.node.branch.mut(own)
	if len(es) <= maxFan {
		return w.set(es), b
	}
	half := len(es) / 2
	return w.set(es[:half]), newBranch(w.height, es[half:], own)
}

// withRoot returns the root of a tree whose top level is a, or a and b.
func withRoot[T Item[S], S Summary[S]](a, b sub[T, S], own *owner) sub[T, S] {
	if !b.empty() {
		return newBranch(a.height()+1, []sub[T, S]{a, b}, own)
	}
	return collapse(a)
}

// collapse removes root levels that hold a single child, and returns the
// empty sub for an empty root.
func collapse[T Item[S], S Summary[S]](s sub[T, S]) sub[T, S] {
	for s.node.branch != nil && s.node.branch.n == 1 {
		s = s.node.branch.kid(0)
	}
	if s.width() == 0 {
		return sub[T, S]{}
	}
	return s
}

// build returns a tree holding items, built bottom-up with every node as
// full as the shape invariants allow.
func build[T Item[S], S Summary[S]](items []T, own *owner) sub[T, S] {
	if len(items) == 0 {
		return sub[T, S]{}
	}
	// Spread n entries evenly over k = ceil(n/maxFan) nodes. For k >= 2 each
	// gets more than maxFan*(k-1)/k >= maxFan/2 entries.
	spread := func(n int, f func(lo, hi int)) {
		k := (n + maxFan - 1) / maxFan
		for i := range k {
			f(i*n/k, (i+1)*n/k)
		}
	}
	var level []sub[T, S]
	spread(len(items), func(lo, hi int) { level = append(level, newLeaf[T, S](items[lo:hi], own)) })
	for height := 1; len(level) > 1; height++ {
		var up []sub[T, S]
		spread(len(level), func(lo, hi int) { up = append(up, newBranch(height, level[lo:hi], own)) })
		level = up
	}
	return level[0]
}

// splice replaces items [from, to) of the tree root with ins.
func splice[T Item[S], S Summary[S]](root sub[T, S], from, to int, ins []T, own *owner) sub[T, S] {
	if from == to && len(ins) == 0 {
		return root
	}
	if !root.empty() && len(ins) <= maxFan && withinLeaf(root, from, to) {
		a, b := spliceLeaf(root, from, to, ins, own)
		return withRoot(a, b, own)
	}
	// General case: cut out [from, to) and join the three parts.
	left, rest := split(root, from, own)
	_, right := split(rest, to-from, own)
	return concat(concat(left, build(ins, own), own), right, own)
}

// withinLeaf reports whether items [from, to) lie in the leaf that locate
// picks for from, so that spliceLeaf can handle the edit.
func withinLeaf[T Item[S], S Summary[S]](s sub[T, S], from, to int) bool {
	for b := s.node.branch; b != nil; {
		k, before := b.locate(from)
		if to > before+b.counts[k] {
			return false
		}
		from, to = from-before, to-before
		b = b.kids[k].branch
	}
	return true
}

// spliceLeaf is the fast path of splice for edits inside one leaf, with at
// most maxFan new items. It path-copies (or, if owned, edits in place) the
// nodes from s down to the leaf and returns s's replacement as one or two
// subtrees; a lone result may be underfull, and the caller repairs it by
// balancing it with a sibling.
func spliceLeaf[T Item[S], S Summary[S]](s sub[T, S], from, to int, ins []T, own *owner) (a, b sub[T, S]) {
	if l := s.node.leaf; l != nil {
		return l.splice(from, to, ins, own)
	}
	br := s.node.branch.mut(own)
	k, before := br.locate(from)
	x, y := spliceLeaf(br.kid(k), from-before, to-before, ins, own)
	lo, hi := k, k+1 // children replaced by x (and y)
	if y.empty() && x.width() < minFan && br.n > 1 {
		if k > 0 {
			lo = k - 1
			x, y = balancePair(br.kid(k-1), x, own)
		} else {
			hi = k + 2
			x, y = balancePair(x, br.kid(k+1), own)
		}
	}
	br.replace(lo, hi, x, y)
	return br.finish(own)
}

// split returns the trees holding items [0, i) and [i, count) of s. The
// results may be roots with a single child; callers collapse final ones.
//
// It is the classic split-by-join: the children left of the split path are
// joined with the left half of the split child, and likewise on the right.
// Each join costs the height difference, so the total telescopes to
// O(height).
func split[T Item[S], S Summary[S]](s sub[T, S], i int, own *owner) (l, r sub[T, S]) {
	if s.empty() || i == 0 {
		return l, s
	}
	if i >= s.count {
		return s, r
	}
	if lf := s.node.leaf; lf != nil {
		return newLeaf[T, S](lf.items[:i], own), newLeaf[T, S](lf.items[i:lf.n], own)
	}
	b := s.node.branch
	k, before := b.locate(i)
	kl, kr := split(b.kid(k), i-before, own)
	return concat(b.slice(0, k, own), kl, own), concat(kr, b.slice(k+1, b.n, own), own)
}

// concat returns the tree holding l's items followed by r's. Both must
// satisfy the shape invariants except that their roots may be underfull.
func concat[T Item[S], S Summary[S]](l, r sub[T, S], own *owner) sub[T, S] {
	switch {
	case l.empty():
		return collapse(r)
	case r.empty():
		return collapse(l)
	case l.height() >= r.height():
		a, b := joinRight(l, r, own)
		return withRoot(a, b, own)
	default:
		a, b := joinLeft(l, r, own)
		return withRoot(a, b, own)
	}
}

// joinRight hangs r (no taller than l) on the right edge of l at r's
// height, returning l's replacement as one or two subtrees.
func joinRight[T Item[S], S Summary[S]](l, r sub[T, S], own *owner) (a, b sub[T, S]) {
	if l.height() == r.height() {
		return balancePair(l, r, own)
	}
	br := l.node.branch.mut(own)
	last := br.n - 1
	x, y := joinRight(br.kid(last), r, own)
	br.replace(last, last+1, x, y)
	return br.finish(own)
}

// joinLeft mirrors joinRight: it hangs l (shorter than r) on r's left edge.
func joinLeft[T Item[S], S Summary[S]](l, r sub[T, S], own *owner) (a, b sub[T, S]) {
	if l.height() == r.height() {
		return balancePair(l, r, own)
	}
	br := r.node.branch.mut(own)
	x, y := joinLeft(l, br.kid(0), own)
	br.replace(0, 1, x, y)
	return br.finish(own)
}
