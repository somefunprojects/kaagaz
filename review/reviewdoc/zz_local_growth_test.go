package reviewdoc

// Stage 0, promise 1: the work of one mark is in the items of the file
// marked, not in the rest of the review. One mark and its unmark (and a
// bulk mark of the file) of the one item of q/q.go, in reviews whose other
// files are 1× and 8× as many, and 1× and 8× as long: the allocations stay
// flat (copies of the slices of pointers are one allocation each, whatever
// their length).

import (
	"fmt"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestZZLocalOneMarkIsFlatInTheRestOfTheReview(t *testing.T) {
	type size struct{ files, lines int }
	sizes := []size{{12, 4}, {96, 4}, {12, 32}}
	for _, kind := range []string{"memory", "file"} {
		var marks, bulks [3]uint64
		for i, z := range sizes {
			l := growthLedger(t, z.files, 2, z.lines, 1)
			var store Store = NewMemStore()
			flush := func() {}
			if kind == "file" {
				// the writer's work is measured too (a small file: its
				// marks, not the review)
				fs := NewFileStore(filepath.Join(t.TempDir(), "marks.json"))
				flush = func() {
					if err := fs.Flush(10 * time.Second); err != nil {
						t.Fatal(err)
					}
				}
				store = fs
			}
			s := growthOpen(t, store, l)
			var q *Item
			for _, it := range s.Doc().Items {
				if it.Header.Title == "q/q.go" {
					q = it
				}
			}
			if q == nil {
				t.Fatal("no item of q/q.go")
			}
			marks[i] = growthAllocs(func() {
				if err := s.Mark(q.Content); err != nil {
					t.Fatal(err)
				}
				flush() // one write per change: coalescing does not vary the count
				if err := s.Unmark(q.Content); err != nil {
					t.Fatal(err)
				}
				flush()
			})
			bulks[i] = growthAllocs(func() {
				if _, err := s.MarkAll([]ContentID{q.Content}); err != nil {
					t.Fatal(err)
				}
				flush()
				if err := s.Unmark(q.Content); err != nil {
					t.Fatal(err)
				}
				flush()
			})
		}
		for i, z := range sizes[1:] {
			for _, c := range []struct {
				what string
				a    [3]uint64
			}{{"mark and unmark", marks}, {"bulk mark and unmark", bulks}} {
				r := float64(c.a[i+1]) / float64(c.a[0])
				t.Logf("%s (%s store), other files %d×%d lines → %d×%d: %d → %d allocations (%.2f×)",
					c.what, kind, sizes[0].files, sizes[0].lines, z.files, z.lines, c.a[0], c.a[i+1], r)
				if r > 1.25 {
					t.Errorf("%s: allocations grow %.2f× with 8× the rest of the review (%d → %d): not flat", c.what, r, c.a[0], c.a[i+1])
				}
			}
		}
	}
}

// The time of one mark against the rest of the review: the cost of 2000
// other files is not paid at each mark (logged; the bench is
// scripts/bigrepo-bench).
func TestZZLocalOneMarkTime(t *testing.T) {
	if testing.Short() {
		t.Skip("timing, not in -short")
	}
	l := growthLedger(t, 2000, 2, 8, 1)
	s := growthOpen(t, NewMemStore(), l)
	it := s.Doc().Items[0]
	t0 := time.Now()
	for i := 0; i < 50; i++ {
		s.Mark(it.Content)
		s.Unmark(it.Content)
	}
	el := time.Since(t0) / 100
	t.Log(fmt.Sprintf("%d items: one mark %v", len(s.Doc().Items), el))
	if el > 20*time.Millisecond {
		t.Errorf("one mark took %v with %d items", el, len(s.Doc().Items))
	}
}

// One file of K items (one declaration each), K at 1× and 8×: a bulk mark
// of the whole file grows linearly (about 8×, not 64×), and one mark (an
// unmark and a mark) among the K marks of that file grows no faster than
// the file (its marks are sorted once per change: K log K).
func TestZZLocalOneBigFileIsLinear(t *testing.T) {
	type cost struct{ bulk, one uint64 }
	var c [2]cost
	for i, k := range []int{250, 2000} {
		l := revOneBigFile(t, k)
		c[i].bulk = ^uint64(0)
		for try := 0; try < 2; try++ {
			s := growthOpen(t, NewMemStore(), l)
			var all []ContentID
			for _, it := range s.Doc().Items {
				all = append(all, it.Content)
			}
			c[i].bulk = min(c[i].bulk, growthAllocs1(func() {
				if _, err := s.MarkAll(all); err != nil {
					t.Fatal(err)
				}
			}))
			x := s.Doc().Items[k/2].Content
			c[i].one = growthAllocs(func() {
				s.Unmark(x)
				s.Mark(x)
			})
		}
	}
	for _, x := range []struct {
		what       string
		small, big uint64
		limit      float64
	}{{"bulk mark of the file", c[0].bulk, c[1].bulk, 12}, {"one mark among the file's marks", c[0].one, c[1].one, 12}} {
		r := float64(x.big) / float64(x.small)
		t.Logf("%s, 250 → 2000 items: %d → %d allocations (%.2f×)", x.what, x.small, x.big, r)
		if r > x.limit {
			t.Errorf("%s: %.1f× the allocations for 8× the items (quadratic is 64×)", x.what, r)
		}
	}
}

// growthAllocs1 is the heap allocations of one run of f (f changes state).
func growthAllocs1(f func()) uint64 {
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.Mallocs - a.Mallocs
}
