package rowtree

import (
	"math/rand/v2"
	"runtime"
	"sync"
	"testing"
)

// The benchmarks run on a 5-million-line window in four states.
const benchLines = 5_000_000

type fixture struct {
	name  string
	build func() Tree
	once  sync.Once
	tree  Tree
}

func (f *fixture) get() Tree {
	f.once.Do(func() { f.tree = f.build() })
	return f.tree
}

var fixtures = []*fixture{
	{name: "Plain", build: func() Tree { return New(benchLines, 20) }},
	{name: "Wrapped1pct", build: func() Tree {
		rng := rand.New(rand.NewPCG(1, 1))
		t := New(benchLines, 20)
		for range benchLines / 100 {
			t = t.SetWrap(rng.IntN(benchLines), 2+rng.IntN(3))
		}
		return t
	}},
	{name: "Blocks100k", build: func() Tree {
		rng := rand.New(rand.NewPCG(2, 1))
		t := New(benchLines, 20)
		for range 100_000 {
			t, _ = t.AddBlock(rng.IntN(benchLines), Side(rng.IntN(2)), 0, float64(40+rng.IntN(200)))
		}
		return t
	}},
	{name: "Folds10k", build: func() Tree {
		rng := rand.New(rand.NewPCG(3, 1))
		t := New(benchLines, 20)
		for i := range 10_000 {
			first := i*(benchLines/10_000) + rng.IntN(100)
			t = t.Fold(first, first+5+rng.IntN(300))
		}
		return t
	}},
}

var (
	sinkF float64
	sinkI int
	sinkT Tree
	sinkP Pos
)

func BenchmarkQuery(b *testing.B) {
	for _, f := range fixtures {
		t := f.get()
		rng := rand.New(rand.NewPCG(9, 9))
		total, rows := t.TotalHeight(), t.Rows()
		b.Run(f.name+"/LineTop", func(b *testing.B) {
			for b.Loop() {
				sinkF = t.LineTop(rng.IntN(benchLines))
			}
		})
		b.Run(f.name+"/RowTop", func(b *testing.B) {
			for b.Loop() {
				sinkF = t.RowTop(rng.IntN(benchLines), 1)
			}
		})
		b.Run(f.name+"/LineHeight", func(b *testing.B) {
			for b.Loop() {
				sinkF = t.LineHeight(rng.IntN(benchLines))
			}
		})
		b.Run(f.name+"/At", func(b *testing.B) {
			for b.Loop() {
				sinkP = t.At(rng.Float64() * total)
			}
		})
		b.Run(f.name+"/RowOf", func(b *testing.B) {
			for b.Loop() {
				sinkI = t.RowOf(rng.IntN(benchLines), 0)
			}
		})
		b.Run(f.name+"/RowAt", func(b *testing.B) {
			for b.Loop() {
				sinkI, _ = t.RowAt(rng.IntN(rows))
			}
		})
		if n := t.NumBlocks(); n > 0 {
			b.Run(f.name+"/Block", func(b *testing.B) {
				for b.Loop() {
					blk, _ := t.Block(BlockID(1 + rng.IntN(n)))
					sinkF = blk.Top
				}
			})
			b.Run(f.name+"/Y", func(b *testing.B) {
				for b.Loop() {
					sinkF = t.Y(Pos{Block: BlockID(1 + rng.IntN(n)), Dy: 3})
				}
			})
		}
	}
}

// BenchmarkEdit measures single persistent edits: each iteration edits
// the same snapshot and drops the result.
func BenchmarkEdit(b *testing.B) {
	for _, f := range fixtures {
		t := f.get()
		rng := rand.New(rand.NewPCG(9, 9))
		b.Run(f.name+"/InsertLine", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				sinkT = t.Splice(rng.IntN(benchLines), 0, 1)
			}
		})
		b.Run(f.name+"/DeleteLine", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				sinkT = t.Splice(rng.IntN(benchLines), 1, 0)
			}
		})
		b.Run(f.name+"/Replace3With2", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				sinkT = t.Splice(rng.IntN(benchLines-3), 3, 2)
			}
		})
		b.Run(f.name+"/SetWrap", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				sinkT = t.SetWrap(rng.IntN(benchLines), 7)
			}
		})
		b.Run(f.name+"/Fold", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				first := rng.IntN(benchLines - 40)
				sinkT = t.Fold(first, first+30)
			}
		})
		b.Run(f.name+"/AddBlock", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				sinkT, _ = t.AddBlock(rng.IntN(benchLines), Below, 0, 120)
			}
		})
		if n := t.NumBlocks(); n > 0 {
			b.Run(f.name+"/ResizeBlock", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					sinkT, _ = t.ResizeBlock(BlockID(1+rng.IntN(n)), 77)
				}
			})
			b.Run(f.name+"/RemoveBlock", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					sinkT, _ = t.RemoveBlock(BlockID(1 + rng.IntN(n)))
				}
			})
		}
		b.Run(f.name+"/Zoom", func(b *testing.B) {
			for b.Loop() {
				sinkT = t.SetDefaultRowHeight(24)
			}
		})
	}
}

// BenchmarkTyping is the common case: an editing session that keeps
// adding and removing a line near the same place, each edit applied to the
// result of the one before.
func BenchmarkTyping(b *testing.B) {
	for _, f := range fixtures {
		t := f.get()
		b.Run(f.name, func(b *testing.B) {
			b.ReportAllocs()
			at := benchLines / 2
			for b.Loop() {
				t = t.Splice(at, 0, 1)
				t = t.Splice(at, 1, 0)
			}
		})
	}
}

// TestFootprint logs the heap each fixture holds; run with -v.
func TestFootprint(t *testing.T) {
	if testing.Short() {
		t.Skip("builds 5-million-line fixtures")
	}
	for _, f := range fixtures {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		tree := f.build()
		runtime.GC()
		runtime.ReadMemStats(&after)
		t.Logf("%-12s %7d nodes, %9d bytes, %d blocks", f.name, tree.items.Len(), int64(after.HeapAlloc)-int64(before.HeapAlloc), tree.NumBlocks())
		runtime.KeepAlive(tree)
	}
}
