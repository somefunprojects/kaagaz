package reviewdoc

// Review of the per-side index (review/gounits sideIndex): what else in a
// build of one file of many changed functions grows faster than the file.

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

// revPairTime times small and big in turn, seven times, and keeps the
// least of each, so load that comes and goes hits both alike. Wall clock:
// the loops below allocate nothing per pair, so an allocation count does
// not see them.
func revPairTime(small, big func()) (time.Duration, time.Duration) {
	bs, bb := time.Hour, time.Hour
	for range 7 {
		for i, f := range []func(){small, big} {
			runtime.GC()
			st := time.Now()
			f()
			d := time.Since(st)
			if i == 0 {
				bs = min(bs, d)
			} else {
				bb = min(bb, d)
			}
		}
	}
	return bs, bb
}

// TestRevGrowthTaskLinkPairs: one file, n changed functions the task names
// and n it does not. linkTask walks every named declaration for every item
// not named itself: n² per build, though no pair links.
func TestRevGrowthTaskLinkPairs(t *testing.T) {
	// Manager (2026-11-26): no garbage collection while timing; a collection scanning the
	// whole live parse once per call swung the ratio by ±1 at these sizes.
	if testing.Short() {
		t.Skip("wall-clock growth ratio: flakes under a loaded machine at these sizes; scripts/check full tier (manager, 2026-11-26)")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	prep := func(n int) func() {
		words := map[string]bool{}
		var items []*Item
		var fs []*facts
		for i := range 2 * n {
			name := fmt.Sprintf("G%05d", i)
			if i < n {
				name = fmt.Sprintf("F%05d", i)
				words[name] = true
			}
			items = append(items, &Item{})
			fs = append(fs, &facts{
				unit: gounits.Unit{Decls: []string{"func " + name}, Names: []string{name}},
				dir:  "p", pkgs: []string{"p", "p"}, names: []string{name},
				bare: map[string]bool{}, qual: map[string]bool{},
			})
		}
		return func() {
			for i := range fs {
				fs[i].extra = nil
				items[i].Task = nil
			}
			linkTask(items, fs, words)
		}
	}
	small, big := revPairTime(prep(4000), prep(8000))
	r := float64(big) / float64(max(small, 1))
	t.Logf("linkTask, 4000 → 8000 named and as many unnamed items: %v → %v, ratio %.2f", small, big, r)
	if r > 3 {
		t.Errorf("linkTask grows %.2f× when the items double: superlinear (every named declaration per unnamed item)", r)
	}
}

// revGrowthFile is n functions of one line with an inline tool comment on
// each, every one changed; extra appends a line to each.
func revGrowthFile(n, v int, extra string) []byte {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := range n {
		fmt.Fprintf(&b, "//go:noinline\nfunc (T%d[K]) M() int { return %d } //nolint:%d\n%s\n", i%3, v, i, extra)
	}
	return []byte(b.String())
}

// TestRevGrowthSameNamedMethods: methods of one name on generic receivers,
// each with tool comments, the tool comments changed: the index is per
// key, and keys "func (T0) M" repeat (#2, #3 …) n/3 times each.
func TestRevGrowthSameNamedMethods(t *testing.T) {
	var a [2]uint64
	for i, n := range []int{150, 300} {
		l := build(t, gounits.Split(synth(t, "base0001", tree{"p/p.go": revGrowthFile(n, 0, "")}, tree{"p/p.go": revGrowthFile(n, 1, "//go:generate x")})))
		a[i] = growthAllocs(func() { growthOpen(t, NewMemStore(), l) })
	}
	growthCheck(t, "Open, one file of 150 → 300 same-named methods with tool comments", a[0], a[1])
}
