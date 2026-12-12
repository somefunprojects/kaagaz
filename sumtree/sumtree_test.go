package sumtree

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

var seedFlag = flag.Uint64("seed", 0, "seed for randomised tests (0 picks one from the clock)")

// newRand returns a seeded generator and arranges for the seed to be
// printed if the test fails.
func newRand(t testing.TB) *rand.Rand {
	seed := *seedFlag
	if seed == 0 {
		seed = uint64(time.Now().UnixNano())
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("reproduce with: go test ./sumtree -run '%s' -seed %d", t.Name(), seed)
		}
	})
	return rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15))
}

// val is the test item; testSum its summary. The hash is order-sensitive,
// so a summary computed over misordered items will not match.
type val int

type testSum struct {
	count, total int
	hash, powm1  uint64 // polynomial hash, and hashBase^count - 1 (so the zero value is the identity)
}

const hashBase = 1_000_003

func (a testSum) Add(b testSum) testSum {
	return testSum{
		count: a.count + b.count,
		total: a.total + b.total,
		hash:  a.hash*(b.powm1+1) + b.hash,
		powm1: (a.powm1+1)*(b.powm1+1) - 1,
	}
}

func (v val) Summary() testSum {
	return testSum{count: 1, total: int(v), hash: uint64(v) + 1, powm1: hashBase - 1}
}

type tree = Tree[val, testSum]

func fold(vs []val) testSum {
	var s testSum
	for _, v := range vs {
		s = s.Add(v.Summary())
	}
	return s
}

func items(tr tree) []val {
	var out []val
	for c := tr.Seek(func(testSum) bool { return true }); ; c.Next() {
		v, ok := c.Item()
		if !ok {
			return out
		}
		out = append(out, v)
	}
}

// check verifies S1 (contents and summary match the model) and S2 (shape).
func check(t *testing.T, tr tree, want []val) {
	t.Helper()
	if got := items(tr); !slices.Equal(got, want) {
		t.Fatalf("items = %v\nwant    %v", got, want)
	}
	if tr.Len() != len(want) {
		t.Fatalf("Len() = %d, want %d", tr.Len(), len(want))
	}
	if got, w := tr.Summary(), fold(want); got != w {
		t.Fatalf("Summary() = %+v, want %+v", got, w)
	}
	if tr.root != nil {
		checkShape(t, *tr.root, true)
	}
}

// checkShape verifies S2 below s: equal leaf depth, fan-out bounds, cached
// totals equal to recomputed ones, and no stale entries past the end.
func checkShape(t *testing.T, s sub[val, testSum], root bool) {
	t.Helper()
	w := s.width()
	switch {
	case root && s.height() > 0 && w < 2:
		t.Fatalf("branch root with %d children", w)
	case root && w == 0:
		t.Fatalf("empty root")
	case !root && (w < minFan || w > maxFan):
		t.Fatalf("node at height %d has %d entries", s.height(), w)
	case s.node.leaf != nil && s.node.branch != nil:
		t.Fatalf("node is both leaf and branch")
	}
	var sum testSum
	count := 0
	if l := s.node.leaf; l != nil {
		for i := range l.n {
			sum = sum.Add(l.items[i].Summary())
		}
		count = l.n
		for i := l.n; i < maxFan; i++ {
			if l.items[i] != 0 {
				t.Fatalf("stale item %d beyond n=%d", i, l.n)
			}
		}
	} else {
		b := s.node.branch
		for i := range b.n {
			kid := b.kid(i)
			if kid.height() != b.height-1 {
				t.Fatalf("child height %d under height %d", kid.height(), b.height)
			}
			checkShape(t, kid, false)
			sum = sum.Add(b.sums[i])
			count += b.counts[i]
		}
		for i := b.n; i <= maxFan; i++ {
			if b.kids[i] != (node[val, testSum]{}) || b.sums[i] != (testSum{}) {
				t.Fatalf("stale child %d beyond n=%d", i, b.n)
			}
		}
	}
	if sum != s.sum || count != s.count {
		t.Fatalf("cached summary/count (%+v, %d) != recomputed (%+v, %d)", s.sum, s.count, sum, count)
	}
}

// totalDim measures items by their running total only.
type totalDim int

func (a totalDim) Add(b totalDim) totalDim { return a + b }

var byTotal = Measure[val, testSum, totalDim]{
	Summary: func(s *testSum) totalDim { return totalDim(s.total) },
	Item:    func(v *val) totalDim { return totalDim(*v) },
}

func seq(from, n int) []val {
	vs := make([]val, n)
	for i := range vs {
		vs[i] = val(from + i)
	}
	return vs
}

func TestFromSliceShapes(t *testing.T) {
	for n := range 600 {
		check(t, FromSlice(seq(1, n)), seq(1, n))
	}
}

func TestEmpty(t *testing.T) {
	var tr tree
	check(t, tr, nil)
	l, r := tr.Split(0)
	check(t, l, nil)
	check(t, r, nil)
	check(t, tr.Concat(tr), nil)
	check(t, tr.Splice(0, 0), nil)
	c := tr.Seek(func(testSum) bool { return true })
	if _, ok := c.Item(); ok || c.Next() || c.Prev() || c.Index() != 0 {
		t.Fatal("cursor on empty tree is not at the end")
	}
}

func TestSplitEveryIndex(t *testing.T) {
	const n = 1000
	all := FromSlice(seq(1, n))
	for i := 0; i <= n; i++ {
		l, r := all.Split(i)
		check(t, l, seq(1, i))
		check(t, r, seq(1+i, n-i))
		check(t, l.Concat(r), seq(1, n))
	}
}

func TestConcatHeights(t *testing.T) {
	sizes := []int{0, 1, 7, 8, 16, 17, 100, 129, 1000, 5000}
	for _, a := range sizes {
		for _, b := range sizes {
			got := FromSlice(seq(1, a)).Concat(FromSlice(seq(1+a, b)))
			check(t, got, seq(1, a+b))
		}
	}
}

func TestSplicePanicsOutOfRange(t *testing.T) {
	tr := FromSlice(seq(1, 10))
	for _, r := range [][2]int{{-1, 0}, {5, 4}, {0, 11}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Splice(%d, %d) did not panic", r[0], r[1])
				}
			}()
			tr.Splice(r[0], r[1])
		}()
	}
}

func TestCursorWalk(t *testing.T) {
	want := seq(1, 777)
	tr := FromSlice(want)
	// Forward from every position, checking Prefix as we go.
	c := tr.Seek(func(testSum) bool { return true })
	for i := 0; ; i++ {
		if c.Index() != i || c.Prefix() != fold(want[:i]) {
			t.Fatalf("at step %d: index %d prefix %+v", i, c.Index(), c.Prefix())
		}
		if !c.Next() {
			if i+1 != len(want) {
				t.Fatalf("Next false after %d items", i+1)
			}
			break
		}
	}
	if c.Index() != len(want) {
		t.Fatalf("end index %d", c.Index())
	}
	// Backward from the end.
	for i := len(want) - 1; i >= 0; i-- {
		if !c.Prev() {
			t.Fatalf("Prev false at %d", i)
		}
		v, ok := c.Item()
		if !ok || v != want[i] || c.Prefix() != fold(want[:i]) {
			t.Fatalf("Prev to %d: item %v ok %v", i, v, ok)
		}
	}
	if c.Prev() {
		t.Fatal("Prev at 0 returned true")
	}
}

// TestRandomOps is S1 and S2: random splices, splits, concats and Mutable
// batches against a slice model, checking contents, summary and shape after
// every operation. It also checks S3: snapshots taken along the way, as Tree
// values or by freezing a Mutable that keeps editing, never change.
func TestRandomOps(t *testing.T) {
	rng := newRand(t)
	ops := 100_000
	if testing.Short() {
		ops = 10_000
	}
	type snap struct {
		tr   tree
		want []val
	}
	var snaps []snap
	var model []val
	var tr tree
	next := 1
	fresh := func(n int) []val {
		vs := seq(next, n)
		next += n
		return vs
	}
	randIns := func() []val {
		switch rng.IntN(10) {
		case 0:
			return fresh(rng.IntN(60)) // past the fast path
		case 1:
			return nil
		default:
			return fresh(1 + rng.IntN(3))
		}
	}
	randRange := func() (int, int) {
		from := rng.IntN(len(model) + 1)
		span := rng.IntN(4)
		if rng.IntN(10) == 0 {
			span = rng.IntN(len(model) + 1)
		}
		return from, min(from+span, len(model))
	}
	for op := range ops {
		if len(model) > 3000 { // keep check() affordable
			tr, model = tr.Splice(0, 2000), model[2000:]
		}
		switch k := rng.IntN(10); {
		case k < 5:
			from, to := randRange()
			ins := randIns()
			tr = tr.Splice(from, to, ins...)
			model = slices.Concat(model[:from], ins, model[to:])
		case k < 7: // split and rejoin the other way round
			i := rng.IntN(len(model) + 1)
			l, r := tr.Split(i)
			check(t, l, model[:i])
			check(t, r, model[i:])
			tr = r.Concat(l)
			model = slices.Concat(model[i:], model[:i])
		case k < 8:
			ins := fresh(rng.IntN(500))
			other := FromSlice(ins)
			if rng.IntN(2) == 0 {
				tr, model = tr.Concat(other), slices.Concat(model, ins)
			} else {
				tr, model = other.Concat(tr), slices.Concat(ins, model)
			}
		default:
			m := tr.Mutable()
			for range 1 + rng.IntN(20) {
				from, to := randRange()
				ins := randIns()
				m.Splice(from, to, ins...)
				model = slices.Concat(model[:from], ins, model[to:])
				if rng.IntN(4) == 0 {
					snaps = append(snaps, snap{m.Freeze(), slices.Clone(model)})
				}
			}
			tr = m.Freeze()
		}
		check(t, tr, model)
		if rng.IntN(20) == 0 {
			snaps = append(snaps, snap{tr, slices.Clone(model)})
		}
		if len(snaps) > 30 {
			snaps = snaps[len(snaps)-30:]
		}
		if op%100 == 0 {
			for _, s := range snaps {
				check(t, s.tr, s.want)
			}
		}
		if op%10 == 0 {
			checkSeek(t, rng, tr, model)
		}
	}
	for _, s := range snaps {
		check(t, s.tr, s.want)
	}
}

// checkSeek compares Seek by running total against a linear scan, and
// walks a few steps each way from the result.
func checkSeek(t *testing.T, rng *rand.Rand, tr tree, model []val) {
	t.Helper()
	total := fold(model).total
	target := rng.IntN(total + 2)
	c := tr.Seek(func(s testSum) bool { return s.total >= target })
	want, run := len(model), 0
	for i, v := range model {
		if run += int(v); run >= target {
			want = i
			break
		}
	}
	if c.Index() != want || c.Prefix() != fold(model[:want]) {
		t.Fatalf("Seek(total >= %d): index %d, want %d", target, c.Index(), want)
	}
	// SeekBy with a measure that folds only totals agrees, on the tree and
	// on a Mutable holding the same items.
	for _, src := range []Source[val, testSum]{tr, tr.Mutable()} {
		cb, d := SeekBy(src, byTotal, func(d totalDim) bool { return int(d) >= target })
		if cb.Index() != want || int(d) != fold(model[:want]).total || cb.Prefix() != fold(model[:want]) {
			t.Fatalf("SeekBy(total >= %d): index %d, measure %d, want %d", target, cb.Index(), d, want)
		}
	}
	for i := want; i > max(0, want-20); i-- {
		c.Prev()
	}
	for i := c.Index(); i <= min(len(model), want+20); i++ {
		v, ok := c.Item()
		if c.Index() != i || ok != (i < len(model)) || (ok && v != model[i]) || c.Prefix() != fold(model[:i]) {
			t.Fatalf("walk at %d: index %d item %v %v", i, c.Index(), v, ok)
		}
		c.Next()
	}
}

// TestMutableIsolation is S3 in its sharpest form: a Mutable edits in place
// only nodes it owns, so the tree it came from, and every tree it froze,
// are untouched however it is edited afterwards. Splices of up to 40 items
// over ranges of up to 40 force leaf and branch splits and merges under
// ownership; every snapshot is re-checked after every step.
func TestMutableIsolation(t *testing.T) {
	rng := newRand(t)
	base := seq(1, 3000)
	orig := FromSlice(base)
	m := orig.Mutable()
	model := slices.Clone(base)
	type snap struct {
		tr   tree
		want []val
	}
	snaps := []snap{{orig, base}}
	next := 1 << 20
	steps := 400
	if testing.Short() {
		steps = 100
	}
	for range steps {
		from := rng.IntN(len(model) + 1)
		to := min(from+rng.IntN(40), len(model))
		ins := seq(next, rng.IntN(40))
		next += len(ins)
		m.Splice(from, to, ins...)
		model = slices.Concat(model[:from], ins, model[to:])
		if rng.IntN(3) == 0 {
			snaps = append(snaps, snap{m.Freeze(), slices.Clone(model)})
		}
		for _, s := range snaps {
			check(t, s.tr, s.want)
		}
	}
	check(t, m.Freeze(), model)
}

// TestCopiedMutable is the regression test for a copied Mutable editing
// nodes of a tree the original had frozen (found in review).
func TestCopiedMutable(t *testing.T) {
	m := FromSlice(seq(0, 100)).Mutable()
	m.Splice(0, 1, 1000) // m now owns the root-to-leaf path
	// What m2 := *m does, field by field (go vet rejects the plain copy;
	// testdata/vetcopy shows it doing so).
	m2 := &Mutable[val, testSum]{root: m.root, own: m.own}
	f := m.Freeze()
	want := items(f)
	m2.Splice(1, 2, 2000)
	check(t, f, want)
	m3 := &Mutable[val, testSum]{root: m.root, own: m.own}
	m3.Splice(1, 2, 3000)
	m.Splice(2, 3, 4000)
	check(t, f, want)
}

func TestZeroMutable(t *testing.T) {
	var m Mutable[val, testSum]
	m.Splice(0, 0, seq(0, 50)...)
	m.Splice(10, 20)
	if m.Len() != 40 || m.Summary() != fold(slices.Concat(seq(0, 10), seq(20, 30))) {
		t.Fatalf("Len %d Summary %+v", m.Len(), m.Summary())
	}
	c := m.Seek(func(s testSum) bool { return s.count > 15 })
	if v, _ := c.Item(); v != 25 {
		t.Fatalf("Seek on Mutable found %v", v)
	}
	check(t, m.Freeze(), slices.Concat(seq(0, 10), seq(20, 30)))
}

func Example() {
	// Find the item covering offset 10 in a sequence of lengths.
	tr := FromSlice([]val{4, 4, 4, 4})
	c := tr.Seek(func(s testSum) bool { return s.total > 10 })
	v, _ := c.Item()
	fmt.Println(c.Index(), c.Prefix().total, v)
	// Output: 2 8 4
}
