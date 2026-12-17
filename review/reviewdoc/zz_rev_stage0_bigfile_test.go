package reviewdoc

// Reviewer's attack on promise 1 (a mark's cost is proportional to the
// files whose marks changed, under 50 ms): the builder's growth tests vary
// the rest of the review; this varies the marked file itself. A bulk mark
// of one file (R55(2): "a file ... in one action") of K items, each one
// declaration of one Go file: pathMarks.near lists and sorts every mark
// at the path for each item settled (record's supersede scan, local's
// settle and its lapsed candidates), so the work is K² log K where a full
// build is K log K. Measured: 4000 items, 9.7 s here, 60 ms at 63b32ce3
// (the full rebuild before Stage 0).

import (
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
)

func revOneBigFile(t *testing.T, k int) *ledger.Ledger {
	t.Helper()
	bv, wv := make([]int, k), make([]int, k)
	for i := range bv {
		bv[i], wv[i] = i, 100000+i
	}
	cs := synth(t, "base1", tree{"p/big.go": equivGo(k, bv)}, tree{"p/big.go": equivGo(k, wv)})
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// revBulkTime is the best of two: a bulk mark of every item of the one
// file, then unmark of one item and re-mark of it (single marks in a file
// full of marks), and the full build of the same document.
func revBulkTime(t *testing.T, k int) (bulk, one, build time.Duration) {
	bulk, one, build = time.Hour, time.Hour, time.Hour
	l := revOneBigFile(t, k)
	for try := 0; try < 2; try++ {
		s, err := Open(NewMemStore(), l, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if n := len(s.Doc().Items); n < k {
			t.Fatalf("premise: %d items for %d declarations", n, k)
		}
		var all []ContentID
		for _, it := range s.Doc().Items {
			all = append(all, it.Content)
		}
		t0 := time.Now()
		if _, err := s.MarkAll(all); err != nil {
			t.Fatal(err)
		}
		bulk = min(bulk, time.Since(t0))
		c := s.Doc().Items[k/2].Content
		t0 = time.Now()
		s.Unmark(c)
		s.Mark(c)
		one = min(one, time.Since(t0))
		ms := s.Doc().Marks
		t0 = time.Now()
		if _, err := Build(l, ms, Options{}); err != nil {
			t.Fatal(err)
		}
		build = min(build, time.Since(t0))
	}
	return
}

func TestZZRevStage0BulkMarkOfOneBigFileIsNotQuadratic(t *testing.T) {
	if testing.Short() {
		t.Skip("wall-clock growth: scripts/check full (manager, 2026-11-26); counted in TestZZLocalOneBigFileIsLinear and TestZZSpans*")
	}
	small, big := 2000, 8000 // 500 against 2000 put the small side near 1.5 ms, inside the noise (front 2026-12-16, Machinery)
	bs, os, fs := revBulkTime(t, small)
	bb, ob, fb := revBulkTime(t, big)
	t.Logf("one file of %d items: bulk mark %v, unmark+mark one %v, full build %v", small, bs, os, fs)
	t.Logf("one file of %d items: bulk mark %v, unmark+mark one %v, full build %v", big, bb, ob, fb)
	ratio := float64(bb) / float64(bs)
	var errs []string
	if ratio > 10 {
		errs = append(errs, fmt.Sprintf("bulk mark grows %.0f× for %d× the file's items (quadratic: %d×)", ratio, big/small, (big/small)*(big/small)))
	}
	// relative, not the 50 ms itself (load-sensitive): never dearer than
	// twice the full build it replaces
	if bb > 2*fb {
		errs = append(errs, fmt.Sprintf("bulk mark of one %d-item file took %v on the UI thread, a full build of the same document %v (promise: under 50 ms)", big, bb, fb))
	}
	for _, e := range errs {
		t.Error(e)
	}
}
