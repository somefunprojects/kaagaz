package view

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review 1: cost of one keystroke plus one frame on a file that is a single
// long line (minified JS, a JSON dump, a log line). The view reads the
// whole line into one string, hashes it as a cache key several times per
// frame, and rebuilds a cluster for every character of it on each edit:
// everything is O(line length) per keystroke and per frame.
//
//	R1_PERF=1 go test -run Review1LongLineCost -v ./view
func TestReview1LongLineCost(t *testing.T) {
	loadbudget.Watch(t)
	sizes := []int{100 << 10, 5 << 20}
	if os.Getenv("R1_PERF") != "" {
		sizes = append(sizes, 50<<20)
	}
	var prev time.Duration
	for _, size := range sizes {
		x := newHarness(t, strings.Repeat("lorem ipsum dolor sit amet 0123456789 ", size/38))
		x.setSel(0, selection.Caret(size/2))
		x.frame()
		med := func(f func()) time.Duration {
			var ds []time.Duration
			for range 7 {
				t0 := time.Now()
				f()
				ds = append(ds, time.Since(t0))
			}
			for i := range ds {
				for j := i + 1; j < len(ds); j++ {
					if ds[j] < ds[i] {
						ds[i], ds[j] = ds[j], ds[i]
					}
				}
			}
			return ds[len(ds)/2]
		}
		key := med(func() { x.doArgs("edit.insert", Args{Text: "x"}); x.frame() })
		idle := med(func() { x.frame() })
		move := med(func() { x.do("cursor.charRight"); x.frame() })
		t.Logf("single line of %8d bytes: keystroke+frame %v, caret move+frame %v, idle frame %v", size, key, move, idle)
		if size == 5<<20 && key > loadbudget.Budget(16*time.Millisecond) {
			t.Errorf("a keystroke on a 5 MB line takes %v (budget: one 60 Hz frame); at 100 KB it took %v: the cost grows with the line", key, prev)
		}
		prev = key
	}
}
