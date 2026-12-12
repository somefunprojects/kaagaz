package sumtree

import (
	"math/rand/v2"
	"testing"
)

// The benchmarks use a two-int summary, about as cheap as a summary gets,
// so they measure the tree itself.
type benchSum struct{ count, total int }

func (a benchSum) Add(b benchSum) benchSum { return benchSum{a.count + b.count, a.total + b.total} }

type benchItem int

func (v benchItem) Summary() benchSum { return benchSum{1, int(v)} }

func benchTree(n int) Tree[benchItem, benchSum] {
	items := make([]benchItem, n)
	for i := range items {
		items[i] = benchItem(i % 100)
	}
	return FromSlice(items)
}

func BenchmarkFromSlice1M(b *testing.B) {
	items := make([]benchItem, 1_000_000)
	b.ReportAllocs()
	for range b.N {
		FromSlice(items)
	}
}

// BenchmarkSplice replaces one item at a random index in a 1M-item tree:
// persistent, and through a Mutable (where repeated edits reuse owned
// nodes).
func BenchmarkSplice(b *testing.B) {
	t := benchTree(1_000_000)
	rng := rand.New(rand.NewPCG(1, 1))
	b.Run("Persistent", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			i := rng.IntN(t.Len())
			t = t.Splice(i, i+1, 7)
		}
	})
	b.Run("Mutable", func(b *testing.B) {
		m := t.Mutable()
		b.ReportAllocs()
		for range b.N {
			i := rng.IntN(m.Len())
			m.Splice(i, i+1, 7)
		}
	})
	b.Run("Insert", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			i := rng.IntN(t.Len())
			t = t.Splice(i, i, 7)
		}
	})
}

func BenchmarkSeek(b *testing.B) {
	t := benchTree(1_000_000)
	total := t.Summary().total
	rng := rand.New(rand.NewPCG(2, 2))
	b.ReportAllocs()
	for range b.N {
		target := rng.IntN(total)
		c := t.Seek(func(s benchSum) bool { return s.total > target })
		c.Item()
	}
}

func BenchmarkSplitConcat(b *testing.B) {
	t := benchTree(1_000_000)
	rng := rand.New(rand.NewPCG(3, 3))
	b.ReportAllocs()
	for range b.N {
		l, r := t.Split(rng.IntN(t.Len()))
		t = r.Concat(l)
	}
}
