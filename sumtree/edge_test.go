package sumtree

import (
	"slices"
	"testing"
)

// Every size around fan-out multiples, every splice position class, both
// persistent and Mutable, with all prior snapshots re-verified.
func TestBoundarySplices(t *testing.T) {
	sizes := []int{0, 1, 2, 7, 8, 9, 15, 16, 17, 31, 32, 33, 127, 128, 129, 255, 256, 257, 2047, 2048, 2049}
	insLens := []int{0, 1, 8, 15, 16, 17, 33, 300}
	next := 100000
	for _, n := range sizes {
		base := seq(0, n)
		tr := FromSlice(base)
		check(t, tr, base)
		pts := []int{0, 1, n / 2, n - 1, n}
		for _, from := range pts {
			if from < 0 || from > n {
				continue
			}
			for _, to := range pts {
				if to < from || to > n {
					continue
				}
				for _, k := range insLens {
					ins := seq(next, k)
					next += k
					want := slices.Concat(base[:from], ins, base[to:])
					got := tr.Splice(from, to, ins...)
					check(t, got, want)
					m := tr.Mutable()
					m.Splice(from, to, ins...)
					f := m.Freeze()
					check(t, f, want)
					// edit again in place; f must not change
					if m.Len() > 0 {
						m.Splice(0, min(1, m.Len()), seq(next, 20)...)
						next += 20
					}
					check(t, f, want)
					check(t, tr, base)
				}
			}
		}
	}
}

// Two Mutables derived from the same frozen tree, interleaved, plus a third
// derived from an unfrozen-state freeze; general-path splices (big inserts,
// big deletes) with snapshots after every op; verify all snapshots each op.
func TestInterleavedMutables(t *testing.T) {
	rng := newRand(t)
	rounds := 40
	if testing.Short() {
		rounds = 8 // all forty in scripts/check full
	}
	for round := 0; round < rounds; round++ {
		base := seq(0, rng.IntN(3000))
		t0 := FromSlice(base)
		type mm struct {
			m     *Mutable[val, testSum]
			model []val
		}
		ms := []*mm{{t0.Mutable(), slices.Clone(base)}, {t0.Mutable(), slices.Clone(base)}}
		type snap struct {
			tr   tree
			want []val
		}
		snaps := []snap{{t0, base}}
		next := 1 << 20
		for op := 0; op < 300; op++ {
			x := ms[rng.IntN(len(ms))]
			n := len(x.model)
			from := rng.IntN(n + 1)
			to := from + rng.IntN(n-from+1)
			if rng.IntN(3) > 0 {
				to = min(from+rng.IntN(3), n)
			}
			k := rng.IntN(4)
			if rng.IntN(5) == 0 {
				k = rng.IntN(200)
			}
			ins := seq(next, k)
			next += k
			x.m.Splice(from, to, ins...)
			x.model = slices.Concat(x.model[:from], ins, x.model[to:])
			if rng.IntN(3) == 0 {
				f := x.m.Freeze()
				snaps = append(snaps, snap{f, slices.Clone(x.model)})
				if rng.IntN(4) == 0 && len(ms) < 6 {
					ms = append(ms, &mm{f.Mutable(), slices.Clone(x.model)})
				}
				if rng.IntN(4) == 0 {
					// persistent ops on the frozen tree must not disturb x either
					l, r := f.Split(rng.IntN(f.Len() + 1))
					snaps = append(snaps, snap{r.Concat(l), nil})
					_ = l
				}
			}
			for _, s := range snaps {
				if s.want != nil {
					check(t, s.tr, s.want)
				}
			}
			for _, y := range ms {
				check(t, treeOf(y.m.root), y.model)
			}
		}
	}
}

// Seek to the end and walk backwards on tall trees (toEnd below the root).
func TestSeekEndTall(t *testing.T) {
	for _, n := range []int{17, 300, 5000, 70000} {
		tr := FromSlice(seq(0, n))
		c := tr.Seek(func(s testSum) bool { return s.count > n })
		if c.Index() != n {
			t.Fatalf("index %d", c.Index())
		}
		if _, ok := c.Item(); ok {
			t.Fatal("item at end")
		}
		if c.Prefix() != fold(seq(0, n)) {
			t.Fatal("prefix")
		}
		for i := n - 1; i >= 0; i-- {
			if !c.Prev() {
				t.Fatalf("prev failed at %d", i)
			}
			v, ok := c.Item()
			if !ok || int(v) != i || c.Index() != i {
				t.Fatalf("at %d got %v", i, v)
			}
			if i%997 == 0 && c.Prefix() != fold(seq(0, i)) {
				t.Fatal("prefix after prev")
			}
		}
		if c.Prev() {
			t.Fatal("prev at 0")
		}
		// Next back to the end
		for i := 0; i < n; i++ {
			c.Next()
		}
		if c.Index() != n || c.Next() {
			t.Fatal("next to end")
		}
	}
}
