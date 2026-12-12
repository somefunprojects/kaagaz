package history

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
	"github.com/somefunprojects/kaagaz/text/selection"
)

var benchTexts sync.Map // size -> string

func benchText(n int) string {
	if s, ok := benchTexts.Load(n); ok {
		return s.(string)
	}
	line := "\tif err := doSomething(ctx, x); err != nil { return fmt.Errorf(\"wrap: %w\", err) }\n"
	s := strings.Repeat(line, n/len(line)+1)[:n]
	benchTexts.Store(n, s)
	return s
}

// BenchmarkKeystroke measures one typed character end to end: change set,
// rebase check, rope edit, log append, marker update, snapshot publish,
// and event dispatch to the history and to a view that maps its
// selection. It reports the median and 99th percentile per keystroke.
func BenchmarkKeystroke(b *testing.B) {
	for _, size := range []int{1 << 20, 100 << 20} {
		for _, markers := range []int{0, 10_000, 1_000_000} {
			b.Run(fmt.Sprintf("%dMB/markers=%d", size>>20, markers), func(b *testing.B) {
				buf := buffer.New(rope.FromString(benchText(size)), buffer.Options{})
				r := rand.New(rand.NewPCG(1, 2))
				for i := range markers {
					// Spread evenly, a few bytes long, mixed stickiness.
					start := int(int64(i) * int64(size) / int64(markers))
					if _, err := buf.AddMarker(marker.Spec{Start: start, End: min(size, start+r.IntN(40)),
						Stick: marker.Stickiness(i % 4), Layer: marker.Layer(i % 2)}); err != nil {
						b.Fatal(err)
					}
				}
				New(buf, Options{})
				sel, _ := selection.New(0, selection.Caret(0))
				buf.Subscribe(func(ev buffer.Event) { sel = sel.Map(ev.Entry.Changes) })
				caret := size / 2
				lat := make([]time.Duration, 0, b.N)
				b.ReportAllocs()
				b.ResetTimer()
				for i := range b.N {
					if i%200 == 0 { // a click elsewhere every 200 keys
						caret = buf.Snapshot().Text().ClipOffset(r.IntN(buf.Snapshot().Text().Len()), rope.Left)
					}
					t0 := time.Now()
					s := buf.Snapshot()
					cs, _ := change.New(s.Text().Len(), change.Replace{Start: caret, End: caret, Text: "x"})
					if _, err := buf.Apply(buffer.Tx{Actor: human, Base: s.Rev(), Changes: cs}); err != nil {
						b.Fatal(err)
					}
					lat = append(lat, time.Since(t0))
					caret++
				}
				b.StopTimer()
				slices.Sort(lat)
				b.ReportMetric(float64(lat[len(lat)/2].Nanoseconds()), "p50-ns")
				b.ReportMetric(float64(lat[len(lat)*99/100].Nanoseconds()), "p99-ns")
			})
		}
	}
}

// BenchmarkSelectiveUndo measures computing the inverse of a group made
// before E other entries (what Undo does before applying it).
func BenchmarkSelectiveUndo(b *testing.B) {
	for _, e := range []int{1_000, 10_000} {
		b.Run(fmt.Sprintf("E=%d", e), func(b *testing.B) {
			buf := buffer.New(rope.FromString(benchText(1<<20)), buffer.Options{})
			h := New(buf, Options{})
			turn := buf.BeginTurn(agent)
			for i := range 20 { // the agent's turn: 20 edits, one group
				cs, _ := change.New(buf.Snapshot().Text().Len(), change.Replace{Start: 1000 + i*5000, End: 1000 + i*5000 + 10, Text: "agentcode()"})
				buf.Apply(buffer.Tx{Actor: agent, Base: buf.Snapshot().Rev(), Turn: turn, Changes: cs})
			}
			r := rand.New(rand.NewPCG(3, 4))
			for range e { // then the human types elsewhere
				s := buf.Snapshot()
				p := 200_000 + r.IntN(500_000)
				cs, _ := change.New(s.Text().Len(), change.Replace{Start: p, End: p, Text: "y"})
				buf.Apply(buffer.Tx{Actor: human, Base: s.Rev(), Changes: cs})
			}
			undo, _ := h.Groups(agent)
			b.ResetTimer()
			for range b.N {
				p, err := previewGroup(h, undo[0].ID)
				if err != nil || len(p.Conflicts) != 0 {
					b.Fatal(err, p.Conflicts)
				}
			}
		})
	}
}

// BenchmarkHistoryMemory applies b.N single-character edits, each its own
// undo group, and reports the heap retained per edit by the log and the
// history together (run with -benchtime=1000000x; compare
// buffer.BenchmarkLogMemory for the log alone).
func BenchmarkHistoryMemory(b *testing.B) {
	buf := buffer.New(rope.FromString(benchText(1<<20)), buffer.Options{})
	h := New(buf, Options{})
	r := rand.New(rand.NewPCG(5, 6))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	b.ResetTimer()
	for range b.N {
		s := buf.Snapshot()
		p := r.IntN(s.Text().Len())
		p = s.Text().ClipOffset(p, rope.Left)
		cs, _ := change.New(s.Text().Len(), change.Replace{Start: p, End: p, Text: "z"})
		buf.Apply(buffer.Tx{Actor: human, Base: s.Rev(), Changes: cs, Group: buffer.GroupNew})
	}
	b.StopTimer()
	runtime.GC()
	runtime.ReadMemStats(&after)
	b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc))/float64(b.N), "heap-B/edit")
	runtime.KeepAlive(h)
}
