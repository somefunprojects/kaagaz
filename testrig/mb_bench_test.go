package testrig

import (
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// BenchmarkMultibuffer500 measures the multibuffer of 500 excerpts over 200
// files (note 06 plan, step 2) in the whole workspace, no display: the
// time to open it until every file it holds is read (open-ms), a wheel
// across every item to the end until idle (end-ms), the heap it adds
// (heap-MB, after a GC), and the time of each of 200 wheel steps of five
// rows, one frame each, through the whole list (frame-p50-ms,
// frame-p99-ms). Wall-clock numbers measure the machine; the budget the
// tests hold is scenario mb-500's count of editors made.
//
//	go test ./testrig -run '^$' -bench Multibuffer500 -benchtime 5x
func BenchmarkMultibuffer500(b *testing.B) {
	var steps strings.Builder
	steps.WriteString("size 120 30\ngenerated gen 200 8\nloop gen/f000.go\nmb-many 500 gen 200\nwait idle\nwheel 10:80 100000\nwait idle\nmb-reveal 1\nwait idle\n")
	for range 200 {
		steps.WriteString("wheel 10:80 5\n")
	}
	steps.WriteString("expect panics == 0\n")
	sc, err := ParseText("mb-bench.txt", steps.String())
	if err != nil {
		b.Fatal(err)
	}
	var open, end time.Duration
	var heapMB float64
	var frames []time.Duration
	for range b.N {
		var last time.Time
		var base uint64
		var opened, wheeled time.Time
		RunScenario(b, sc, Options{Step: func(l Line, _ func(string, ...string) (string, error)) {
			now := time.Now()
			switch {
			case l.Raw == "loop gen/f000.go":
				base = heapNow()
				opened = time.Now()
			case l.Raw == "wait idle" && l.N == 5:
				open += now.Sub(opened)
				heapMB += float64(int64(heapNow())-int64(base)) / (1 << 20)
				now = time.Now() // the GC is not the wheel's
				wheeled = now
			case l.Raw == "wait idle" && l.N == 7:
				end += now.Sub(wheeled)
			case l.Raw == "wheel 10:80 5":
				frames = append(frames, now.Sub(last))
			}
			last = now
		}})
	}
	n := float64(b.N)
	slices.Sort(frames)
	pct := func(p float64) float64 {
		return float64(frames[int(p*float64(len(frames)-1))].Microseconds()) / 1000
	}
	b.ReportMetric(float64(open.Milliseconds())/n, "open-ms")
	b.ReportMetric(float64(end.Milliseconds())/n, "end-ms")
	b.ReportMetric(heapMB/n, "heap-MB")
	b.ReportMetric(pct(0.5), "frame-p50-ms")
	b.ReportMetric(pct(0.99), "frame-p99-ms")
	b.Logf("%d wheel frames", len(frames))
}

func heapNow() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}
