package reviewdoc

// Doubling tests (growth audit, 2026-11-26): building the review document
// grows linearly in the size of one file's diff, and in the number of
// marks it holds. Each compares heap allocations (minimum of three runs,
// which load does not change) at size n and 2n and bounds the ratio well
// below the 4 a quadratic step would give.

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

// growthMaxRatio bounds allocations at 2n over n: linear work gives 2 or a
// little less (fixed costs), quadratic work 4 or a little less.
const growthMaxRatio = 2.3

// growthAllocs is the fewest heap allocations f made in three runs.
func growthAllocs(f func()) uint64 {
	best := ^uint64(0)
	for i := 0; i < 3; i++ {
		runtime.GC()
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		f()
		runtime.ReadMemStats(&b)
		best = min(best, b.Mallocs-a.Mallocs)
	}
	return best
}

// growthGo is a Go file of funcs functions of lines body lines each, with a
// doc comment on each function; variant changes every body line.
func growthGo(funcs, lines, variant int) []byte {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for f := 0; f < funcs; f++ {
		fmt.Fprintf(&b, "// F%04d does its work.\nfunc F%04d() int {\n", f, f)
		for l := 0; l < lines; l++ {
			fmt.Fprintf(&b, "\tv%d := %d\n\t_ = v%d\n", l, l+variant*100003, l)
		}
		b.WriteString("\treturn 0\n}\n\n")
	}
	return []byte(b.String())
}

// growthLedger is the ledger of files Go files of funcs functions each going
// from variant 0 to variant, split into one unit per declaration as the
// loader does.
func growthLedger(t testing.TB, files, funcs, lines, variant int) *ledger.Ledger {
	t.Helper()
	base := tree{"q/q.go": []byte("package q\n\nfunc Q() int { return 1 }\n")}
	work := tree{"q/q.go": []byte("package q\n\nfunc Q() int { return 2 }\n")}
	for i := 0; i < files; i++ {
		p := fmt.Sprintf("p/p%04d.go", i)
		base[p], work[p] = growthGo(funcs, lines, 0), growthGo(funcs, lines, variant)
	}
	return build(t, gounits.Split(synth(t, "base0001", base, work)))
}

// growthAbove is x less base: the cost of what was added to the base
// scene (at least 1).
func growthAbove(base, x uint64) uint64 {
	if x <= base {
		return 1
	}
	return x - base
}

func growthOpen(t testing.TB, store Store, l *ledger.Ledger) *Session {
	t.Helper()
	s, err := Open(store, l, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func growthCheck(t *testing.T, what string, small, big uint64) {
	t.Helper()
	r := float64(big) / float64(max(small, 1))
	t.Logf("%s: %d → %d allocations, ratio %.2f", what, small, big, r)
	if r > growthMaxRatio {
		t.Errorf("%s: allocations grow %.2f× when the size doubles (%d → %d), want at most %.1f×: superlinear", what, r, small, big, growthMaxRatio)
	}
}

// Lines in one file: 8 functions of 250 and 500 lines (4000 and 8000
// changed lines, 8 items).
func TestGrowthOneFileDiffLines(t *testing.T) {
	var a [2]uint64
	for i, lines := range []int{250, 500} {
		l := growthLedger(t, 1, 8, lines, 1)
		a[i] = growthAllocs(func() { growthOpen(t, NewMemStore(), l) })
	}
	growthCheck(t, "Open, one file of 4000 → 8000 changed lines in 8 functions", a[0], a[1])
}

// Marks, applying and lapsed, and MarkAll: n and 2n of a document of 240
// items (one function in each of 240 files) held fixed. What is compared is
// the cost above the document without marks (MarkAll: with one), so the
// fixed cost of the document does not hide growth.
func TestGrowthMarks(t *testing.T) {
	l1 := growthLedger(t, 240, 1, 1, 1)
	l2 := growthLedger(t, 240, 1, 1, 2) // every item's content changed again: marks of l1 lapse
	marked := func(n int) *MemStore {
		store := NewMemStore()
		s := growthOpen(t, store, l1)
		var bulk []ContentID
		for _, it := range s.Doc().Items {
			if len(bulk) < n && strings.HasPrefix(it.Header.Title, "p/") {
				bulk = append(bulk, it.Content)
			}
		}
		if len(bulk) < n {
			t.Fatalf("only %d items to mark", len(bulk))
		}
		if _, err := s.MarkAll(bulk); err != nil {
			t.Fatal(err)
		}
		return store
	}
	const n = 60
	for _, c := range []struct {
		name string
		l    *ledger.Ledger
	}{{"applying", l1}, {"lapsed", l2}} {
		var a [3]uint64
		for i, k := range []int{0, n, 2 * n} {
			store := marked(k)
			if got := len(growthOpen(t, store, c.l).Doc().Marks); got != k {
				t.Fatalf("%s: %d marks held, want %d", c.name, got, k)
			}
			a[i] = growthAllocs(func() { growthOpen(t, store, c.l) })
		}
		growthCheck(t, fmt.Sprintf("Open, %s marks %d → %d (above none)", c.name, n, 2*n), growthAbove(a[0], a[1]), growthAbove(a[0], a[2]))
	}
	var a [3]uint64
	for i, k := range []int{1, n, 2 * n} {
		a[i] = ^uint64(0)
		for r := 0; r < 3; r++ {
			s := growthOpen(t, NewMemStore(), l1)
			var bulk []ContentID
			for _, it := range s.Doc().Items {
				if len(bulk) < k && strings.HasPrefix(it.Header.Title, "p/") {
					bulk = append(bulk, it.Content)
				}
			}
			a[i] = min(a[i], growthAllocs(func() {
				if _, err := s.MarkAll(bulk); err != nil {
					t.Fatal(err)
				}
			}))
		}
	}
	growthCheck(t, fmt.Sprintf("MarkAll %d → %d (above one)", n, 2*n), growthAbove(a[0], a[1]), growthAbove(a[0], a[2]))
}
