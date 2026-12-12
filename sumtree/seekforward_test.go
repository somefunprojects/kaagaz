package sumtree

import (
	"math/rand/v2"
	"testing"
)

// TestSeekForward checks SeekForward against a linear scan, from random
// starting cursors, on trees of many shapes (built in bulk and by
// splicing, so leaves are not all full), including runs of searches as a
// sorted batch uses them, and the prefix it leaves behind.
func TestSeekForward(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	for iter := range 3000 {
		n := r.IntN(600)
		vs := make([]val, n)
		for i := range vs {
			vs[i] = val(r.IntN(10))
		}
		tr := FromSlice(vs)
		for range r.IntN(5) { // reshape
			i := r.IntN(len(vs) + 1)
			ins := []val{val(r.IntN(10)), val(r.IntN(10))}
			tr = tr.Splice(i, i, ins...)
			vs = append(vs[:i], append(ins, vs[i:]...)...)
		}
		start := r.IntN(len(vs) + 1)
		c := tr.Seek(func(s testSum) bool { return s.count > start })
		for range 4 {
			from := c.Index()
			target := r.IntN(60)
			// Naive: first j >= from whose run from..j totals >= target.
			want, sum := len(vs), 0
			for j := from; j < len(vs); j++ {
				sum += int(vs[j])
				if sum >= target {
					want = j
					break
				}
			}
			ok := c.SeekForward(func(s testSum) bool { return s.total >= target })
			if c.Index() != want || ok != (want < len(vs)) {
				t.Fatalf("iter %d: SeekForward(%d) from %d: index %d ok %v, want %d", iter, target, from, c.Index(), ok, want)
			}
			if got := c.Prefix(); got != fold(vs[:want]) {
				t.Fatalf("iter %d: prefix after SeekForward wrong", iter)
			}
			if it, has := c.Item(); has != (want < len(vs)) || has && it != vs[want] {
				t.Fatalf("iter %d: item %v %v", iter, it, has)
			}
			if !ok {
				break
			}
			c.Next()
		}
	}
}

func BenchmarkSeekForward(b *testing.B) {
	vs := make([]val, 1_000_000)
	for i := range vs {
		vs[i] = 0
	}
	vs[len(vs)-1] = 1
	tr := FromSlice(vs)
	b.ResetTimer()
	for range b.N {
		c := tr.Seek(func(s testSum) bool { return s.count > 0 })
		c.SeekForward(func(s testSum) bool { return s.total >= 1 })
	}
}
