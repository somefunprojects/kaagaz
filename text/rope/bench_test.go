package rope

import (
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// corpus returns n bytes of source-code-like text: lines of 20-100 bytes,
// mostly ASCII with an occasional "é" or emoji, so conversions take their
// non-ASCII paths in a realistic minority of chunks.
func corpus(n int) string {
	rng := rand.New(rand.NewPCG(1, 2))
	var b strings.Builder
	b.Grow(n + 128)
	for b.Len() < n {
		for range 20 + rng.IntN(80) {
			switch rng.IntN(500) {
			case 0:
				b.WriteString("é")
			case 1:
				b.WriteString("😀")
			default:
				b.WriteByte(byte('a' + rng.IntN(26)))
			}
		}
		b.WriteByte('\n')
	}
	s := b.String()
	return s[:floorRuneModel(s, n)]
}

var (
	ropes   = map[int]Rope{}
	ropesMu sync.Mutex
)

// ropeOf returns a cached rope of corpus(n).
func ropeOf(n int) Rope {
	ropesMu.Lock()
	defer ropesMu.Unlock()
	if r, ok := ropes[n]; ok {
		return r
	}
	r := FromString(corpus(n))
	ropes[n] = r
	return r
}

const (
	oneMB     = 1 << 20
	hundredMB = 100 << 20
)

var sizes = []struct {
	name string
	n    int
}{{"1MB", oneMB}, {"100MB", hundredMB}}

// randOffsets returns k clean offsets of r.
func randOffsets(r Rope, k int) []int {
	rng := rand.New(rand.NewPCG(3, 4))
	offs := make([]int, k)
	for i := range offs {
		offs[i] = r.ClipOffset(rng.IntN(r.Len()+1), Left)
	}
	return offs
}

// insertOffsets returns k random offsets for a sequence of one-byte
// inserts into r, each adjusted for the inserts before it so that all of
// them land on rune boundaries.
func insertOffsets(r Rope, k int) []int {
	offs := randOffsets(r, k)
	adj := make([]int, k)
	for j, o := range offs {
		adj[j] = o
		for _, p := range offs[:j] {
			if p <= o {
				adj[j]++
			}
		}
	}
	return adj
}

// BenchmarkInsertRandom is a single-byte insert at a random offset. Every
// 4096 inserts it starts again from the original text, so that the
// precomputed offsets stay on rune boundaries.
func BenchmarkInsertRandom(b *testing.B) {
	for _, sz := range sizes {
		b.Run(sz.name, func(b *testing.B) {
			base := ropeOf(sz.n)
			offs := insertOffsets(base, 4096)
			r := base
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				if i%len(offs) == 0 {
					r = base
				}
				r = r.Replace(offs[i%len(offs)], offs[i%len(offs)], "x")
			}
		})
	}
}

// BenchmarkInsertLatency reports the median and 99th percentile of single
// inserts timed one by one (each sample includes ~20 ns of clock overhead).
func BenchmarkInsertLatency(b *testing.B) {
	for _, sz := range sizes {
		b.Run(sz.name, func(b *testing.B) {
			base := ropeOf(sz.n)
			offs := insertOffsets(base, 4096)
			r := base
			lat := make([]time.Duration, 0, b.N)
			b.ResetTimer()
			for i := range b.N {
				if i%len(offs) == 0 {
					r = base
				}
				t0 := time.Now()
				r = r.Replace(offs[i%len(offs)], offs[i%len(offs)], "x")
				lat = append(lat, time.Since(t0))
			}
			b.StopTimer()
			slices.Sort(lat)
			b.ReportMetric(float64(lat[len(lat)/2].Nanoseconds()), "p50-ns")
			b.ReportMetric(float64(lat[len(lat)*99/100].Nanoseconds()), "p99-ns")
		})
	}
}

// BenchmarkTyping types and occasionally backspaces at a moving caret.
func BenchmarkTyping(b *testing.B) {
	r := ropeOf(oneMB)
	caret := r.LineStart(r.LineCount() / 2)
	b.ReportAllocs()
	for i := range b.N {
		if i%10 == 9 {
			r = r.Replace(caret-1, caret, "")
			caret--
			continue
		}
		r = r.Replace(caret, caret, "a")
		caret++
	}
}

// BenchmarkBatch applies 1000 single-byte inserts spread over 1 MB, as one
// Editor batch versus 1000 persistent Replace calls.
func BenchmarkBatch(b *testing.B) {
	base := ropeOf(oneMB)
	offs := randOffsets(base, 1000) // applied back to front, so no adjustment
	slices.Sort(offs)
	b.Run("Editor", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			e := NewEditor(base)
			for _, off := range slices.Backward(offs) {
				e.Replace(off, off, "x")
			}
			_ = e.Rope()
		}
	})
	b.Run("Replace", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			r := base
			for _, off := range slices.Backward(offs) {
				r = r.Replace(off, off, "x")
			}
		}
	})
}

func BenchmarkLines(b *testing.B) {
	for _, sz := range sizes {
		r := ropeOf(sz.n)
		lines := make([]int, 4096)
		rng := rand.New(rand.NewPCG(5, 6))
		for i := range lines {
			lines[i] = rng.IntN(r.LineCount())
		}
		b.Run("LineStart/"+sz.name, func(b *testing.B) {
			for i := range b.N {
				r.LineStart(lines[i%len(lines)])
			}
		})
		b.Run("LineLen/"+sz.name, func(b *testing.B) {
			for i := range b.N {
				r.LineLen(lines[i%len(lines)])
			}
		})
		b.Run("LineCount/"+sz.name, func(b *testing.B) {
			for range b.N {
				r.LineCount()
			}
		})
	}
}

func BenchmarkConversions(b *testing.B) {
	for _, sz := range sizes {
		r := ropeOf(sz.n)
		offs := randOffsets(r, 4096)
		pts := make([]PointUTF16, len(offs))
		for i, off := range offs {
			pts[i] = r.OffsetToPointUTF16(off)
		}
		b.Run("OffsetToPoint/"+sz.name, func(b *testing.B) {
			for i := range b.N {
				r.OffsetToPoint(offs[i%len(offs)])
			}
		})
		b.Run("OffsetToPointUTF16/"+sz.name, func(b *testing.B) {
			for i := range b.N {
				r.OffsetToPointUTF16(offs[i%len(offs)])
			}
		})
		b.Run("PointUTF16ToOffset/"+sz.name, func(b *testing.B) {
			for i := range b.N {
				r.PointUTF16ToOffset(pts[i%len(pts)], Left)
			}
		})
		b.Run("OffsetToUTF16/"+sz.name, func(b *testing.B) {
			for i := range b.N {
				r.OffsetToUTF16(offs[i%len(offs)])
			}
		})
		b.Run("OffsetToRune/"+sz.name, func(b *testing.B) {
			for i := range b.N {
				r.OffsetToRune(offs[i%len(offs)])
			}
		})
	}
}

var sink []Rope

// BenchmarkSnapshot keeps a snapshot of a 100 MB rope: a one-word copy.
func BenchmarkSnapshot(b *testing.B) {
	r := ropeOf(hundredMB)
	sink = make([]Rope, 0, 1024)
	b.ReportAllocs()
	for range b.N {
		if len(sink) == cap(sink) {
			sink = sink[:0]
		}
		sink = append(sink, r)
	}
}

// BenchmarkFromReader loads 100 MB and reports the heap the rope occupies
// per byte of text (the target is at most 1.15).
func BenchmarkFromReader(b *testing.B) {
	text := corpus(hundredMB)
	b.SetBytes(int64(len(text)))
	var heapPerByte float64
	for range b.N {
		var before, after runtime.MemStats
		b.StopTimer()
		runtime.GC()
		runtime.ReadMemStats(&before)
		b.StartTimer()
		r, err := FromReader(strings.NewReader(text))
		if err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		runtime.GC()
		runtime.ReadMemStats(&after)
		heapPerByte = float64(after.HeapAlloc-before.HeapAlloc) / float64(len(text))
		runtime.KeepAlive(r)
		b.StartTimer()
	}
	b.ReportMetric(heapPerByte, "heap/byte")
}

// BenchmarkFragmentation makes 100k random small edits (inserts and
// deletes of 1-8 bytes) to a 1 MB rope, then reports chunks per bound
// (R5 requires <= 1), mean chunk fill, and heap per byte of text.
func BenchmarkFragmentation(b *testing.B) {
	for range b.N {
		rng := rand.New(rand.NewPCG(7, 8))
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		r := FromString(corpus(oneMB))
		for range 100_000 {
			off := r.ClipOffset(rng.IntN(r.Len()+1), Left)
			if rng.IntN(2) == 0 {
				r = r.Replace(off, off, strings.Repeat("y", 1+rng.IntN(8)))
			} else {
				r = r.Replace(off, r.ClipOffset(min(off+1+rng.IntN(8), r.Len()), Right), "")
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		bound := (r.Len()+minChunk-1)/minChunk + 1
		b.ReportMetric(float64(r.t.Len())/float64(bound), "chunks/bound")
		b.ReportMetric(float64(r.Len())/float64(r.t.Len()), "bytes/chunk")
		b.ReportMetric(float64(after.HeapAlloc-before.HeapAlloc)/float64(r.Len()), "heap/byte")
	}
}
