package zz_review2

import (
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

func pct(d []time.Duration, p float64) time.Duration {
	return d[min(len(d)-1, int(float64(len(d))*p))]
}

func summarize(t *testing.T, name string, d []time.Duration) {
	slices.Sort(d)
	t.Logf("%-58s n=%d p50=%v p99=%v p99.9=%v max=%v", name, len(d), pct(d, .5), pct(d, .99), pct(d, .999), d[len(d)-1])
}

// typeKeys types n characters at a caret that moves on, timing each Apply.
func typeKeys(t *testing.T, b *buffer.Buffer, n int, at int) []time.Duration {
	out := make([]time.Duration, 0, n)
	for range n {
		s := b.Snapshot()
		at = min(at, s.Text().Len())
		cs := mustSet(t, s.Text().Len(), change.Replace{Start: at, End: at, Text: "k"})
		t0 := time.Now()
		res, err := b.Apply(buffer.Tx{Actor: 1, Base: s.Rev(), Changes: cs})
		out = append(out, time.Since(t0))
		if err != nil {
			t.Fatal(err)
		}
		// follow our own insertion over whatever else was committed
		at++
		_ = res
	}
	return out
}

// Measurements for the report. Run with REVIEW2_PERF=1.
func TestPerfKeystroke(t *testing.T) {
	if os.Getenv("REVIEW2_PERF") == "" {
		t.Skip("set REVIEW2_PERF=1")
	}
	line := strings.Repeat("x", 99) + "\n"
	doc := rope.FromString(strings.Repeat(line, 1_000_000)) // 100 MB
	const M = 1_000_000
	build := func(spec func(i int) marker.Spec) *buffer.Buffer {
		b := buffer.New(doc, buffer.Options{})
		t0 := time.Now()
		for i := range M {
			if _, err := b.AddMarker(spec(i)); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("added %d markers in %v", M, time.Since(t0))
		return b
	}
	spread := func(i int) marker.Spec {
		return marker.Spec{Start: i * 100, End: i*100 + 10, Stick: marker.Stickiness(i % 4)}
	}

	b := build(spread)
	typeKeys(t, b, 2000, 50_000_000) // warm up
	summarize(t, "1M spread markers, no subscriber (10k keys, 2 restamps)", typeKeys(t, b, 10_000, 50_000_005))

	// Slow subscriber: 1 ms per event.
	cancel := b.Subscribe(func(buffer.Event) { time.Sleep(time.Millisecond) })
	summarize(t, "1M spread markers, 1 ms subscriber, human alone", typeKeys(t, b, 1000, 50_000_005))

	// Slow subscriber and an agent committing as fast as it can elsewhere.
	var stop atomic.Bool
	done := make(chan int)
	go func() {
		n := 0
		for !stop.Load() {
			s := b.Snapshot()
			b.Apply(buffer.Tx{Actor: 2, Base: s.Rev(), Changes: mustSet(t, s.Text().Len(), change.Replace{Start: 10, End: 10, Text: "a"})})
			n++
		}
		done <- n
	}()
	time.Sleep(20 * time.Millisecond)
	d := typeKeys(t, b, 300, 50_000_005)
	stop.Store(true)
	agent := <-done
	summarize(t, "1M spread markers, 1 ms subscriber, agent also committing", d)
	t.Logf("   (agent committed %d entries meanwhile; a keystroke's Apply delivers whatever is queued)", agent)
	cancel()

	// Fast subscriber, agent committing: the plain contended case.
	stop.Store(false)
	var seen atomic.Int64
	cancel = b.Subscribe(func(buffer.Event) { seen.Add(1) })
	go func() {
		n := 0
		for !stop.Load() {
			s := b.Snapshot()
			b.Apply(buffer.Tx{Actor: 2, Base: s.Rev(), Changes: mustSet(t, s.Text().Len(), change.Replace{Start: 10, End: 10, Text: "a"})})
			n++
		}
		done <- n
	}()
	time.Sleep(20 * time.Millisecond)
	d = typeKeys(t, b, 10_000, 50_000_005)
	stop.Store(true)
	<-done
	summarize(t, "1M spread markers, trivial subscriber, agent committing", d)
	cancel()

	// Worst placement: every marker covers the caret.
	b = nil
	b2 := build(func(i int) marker.Spec {
		return marker.Spec{Start: 50_000_000 - 1 - i%1000, End: 50_000_000 + 1 + i%1000, Stick: marker.AlwaysGrows}
	})
	summarize(t, "1M markers all covering the caret, no subscriber", typeKeys(t, b2, 200, 50_000_000))
	b3 := build(func(i int) marker.Spec {
		return marker.Spec{Start: 50_000_000, End: 50_000_000, Stick: marker.Stickiness(i % 4)}
	})
	summarize(t, "1M empty markers at the caret, no subscriber", typeKeys(t, b3, 200, 50_000_000))
}
