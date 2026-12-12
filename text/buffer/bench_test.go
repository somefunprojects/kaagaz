package buffer

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

func benchBuffer(e int) *Buffer {
	line := "\tx := compute(a, b) // some code here\n"
	b := New(rope.FromString(strings.Repeat(line, (1<<20)/len(line))), Options{})
	r := rand.New(rand.NewPCG(1, 1))
	for range e { // the human types at scattered points, away from the agent's line
		s := b.Snapshot()
		p := 100_000 + r.IntN(s.Text().Len()-100_000)
		p = s.Text().ClipOffset(p, rope.Left)
		cs, _ := change.New(s.Text().Len(), change.Replace{Start: p, End: p, Text: "y"})
		b.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: cs})
	}
	return b
}

// BenchmarkRebase measures rebasing an agent's stale patch (10 hunks,
// based on a pinned revision E entries back) to the head, without
// applying it.
func BenchmarkRebase(b *testing.B) {
	for _, e := range []int{1_000, 100_000} {
		b.Run(fmt.Sprintf("E=%d", e), func(b *testing.B) {
			buf := benchBuffer(e)
			base, _ := buf.SnapshotAt(0)
			var edits []change.Replace
			for i := range 10 {
				edits = append(edits, change.Replace{Start: 1000 + 8000*i, End: 1010 + 8000*i, Text: "agent()"})
			}
			cs, _ := change.New(base.Text().Len(), edits...)
			cur := buf.Snapshot()
			b.ReportAllocs()
			b.ResetTimer()
			start := prepared{at: base, cs: refine(cs, base.Text())}
			for range b.N {
				p := start
				if p.rebaseOnto(cur) || p.cs.IsEmpty() {
					b.Fatal(p.conflicts)
				}
			}
		})
	}
}

// BenchmarkChangesSince measures composing E entries.
func BenchmarkChangesSince(b *testing.B) {
	for _, e := range []int{1_000, 10_000} {
		b.Run(fmt.Sprintf("E=%d", e), func(b *testing.B) {
			s := benchBuffer(e).Snapshot()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				s.ChangesSince(0)
			}
		})
	}
}

// BenchmarkSnapshot measures loading the current snapshot.
func BenchmarkSnapshot(b *testing.B) {
	buf := benchBuffer(10)
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_ = buf.Snapshot()
		}
	})
}

// BenchmarkSnapshotOne measures one goroutine loading the current
// snapshot: the yield point in the head read (no handler) is in it.
func BenchmarkSnapshotOne(b *testing.B) {
	buf := benchBuffer(10)
	for range b.N {
		_ = buf.Snapshot()
	}
}

// BenchmarkPublish measures what a keystroke costs beyond the rope edit:
// the log entry, the snapshot and its atomic publication, with no
// markers or subscribers.
func BenchmarkPublish(b *testing.B) {
	buf := benchBuffer(0)
	cs, _ := change.New(buf.Snapshot().Text().Len(), change.Replace{Start: 500, End: 500, Text: "x"})
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		buf.mu.Lock()
		cur := buf.cur.Load()
		if cur.text.Len() != cs.LenBefore() {
			cs, _ = change.New(cur.text.Len(), change.Replace{Start: 500, End: 500, Text: "x"})
		}
		_, ev := buf.commit(cur, Tx{}, cs)
		buf.mu.Unlock()
		buf.events.publish(ev)
	}
}

// BenchmarkLogMemory applies b.N single-character edits and reports the
// heap the log retains per edit (run with -benchtime=1000000x for the
// 1M-edit figure of design §4.17).
func BenchmarkLogMemory(b *testing.B) {
	buf := benchBuffer(0)
	r := rand.New(rand.NewPCG(5, 6))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	b.ResetTimer()
	for range b.N {
		s := buf.Snapshot()
		p := s.Text().ClipOffset(r.IntN(s.Text().Len()), rope.Left)
		cs, _ := change.New(s.Text().Len(), change.Replace{Start: p, End: p, Text: "z"})
		buf.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: cs})
	}
	b.StopTimer()
	runtime.GC()
	runtime.ReadMemStats(&after)
	b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc))/float64(b.N), "heap-B/edit")
	runtime.KeepAlive(buf)
}

// BenchmarkMarkerByID measures finding a marker by ID after E keystrokes
// elsewhere: its stamp is mapped through the entries since it was last
// re-stamped (at most restampEvery).
func BenchmarkMarkerByID(b *testing.B) {
	for _, e := range []int{10_000, 100_000} {
		b.Run(fmt.Sprintf("E=%d", e), func(b *testing.B) {
			buf := benchBuffer(0)
			mk, _ := buf.AddMarker(marker.Spec{Start: 10, End: 20})
			for i := range e {
				s := buf.Snapshot()
				p := s.Text().ClipOffset(100_000+(i*7919)%(s.Text().Len()-100_000), rope.Left)
				buf.Apply(Tx{Actor: 1, Base: s.Rev(), Changes: mustSetP(s.Text().Len(), change.Replace{Start: p, End: p, Text: "y"})})
			}
			for buf.restamping.Load() {
				runtime.Gosched()
			}
			s := buf.Snapshot()
			b.ResetTimer()
			for range b.N {
				if _, ok := s.Marker(mk.ID); !ok {
					b.Fatal("lost")
				}
			}
		})
	}
}

// BenchmarkGoid measures reading the goroutine's ID, which every Apply
// with subscribers pays once (events.go).
func BenchmarkGoid(b *testing.B) {
	for range b.N {
		goid()
	}
}
