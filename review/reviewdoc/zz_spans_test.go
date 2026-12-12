package reviewdoc

// spans (the interval index of places, items' and marks'): a query looks
// at O((k+1) log n) nodes for k answers whatever the ranges, counted, not
// timed. Adversarial shapes: one wide range over everything, many nested
// ranges, all ranges identical, beside n small disjoint ones; each small
// range is queried (the bulk mark of one file asks for every item's).

import (
	"fmt"
	"math/bits"
	"slices"
	"testing"
)

type span struct{ s, e int }

func spansOf(rs []span) *spans {
	slices.SortStableFunc(rs, func(a, b span) int { return a.s - b.s })
	st, en := make([]int, len(rs)), make([]int, len(rs))
	for i, r := range rs {
		st[i], en[i] = r.s, r.e
	}
	return newSpans(st, en)
}

func TestZZSpansQueryIsBoundedByTheAnswer(t *testing.T) {
	shapes := map[string]func(n int) []span{
		"one wide": func(n int) []span { return []span{{0, 1 << 30}} },
		"nested": func(n int) []span {
			var out []span
			for i := 0; i < 8; i++ { // a few nested ranges over everything
				out = append(out, span{i, 20*n - i})
			}
			return out
		},
		"identical": func(n int) []span {
			var out []span
			for i := 0; i < 8; i++ {
				out = append(out, span{0, 20 * n})
			}
			return out
		},
		"none": func(n int) []span { return nil },
	}
	for name, shape := range shapes {
		var perQuery [2]float64
		for k, n := range []int{1000, 8000} {
			rs := shape(n)
			for i := 0; i < n; i++ {
				rs = append(rs, span{20 * i, 20*i + 10})
			}
			sp := spansOf(slices.Clone(rs))
			examined, answers := 0, 0
			for i := 0; i < n; i++ {
				examined += sp.overlap(20*i, 20*i+10, func(int) { answers++ })
			}
			// brute force agrees
			want := 0
			for i := 0; i < n; i++ {
				for _, r := range rs {
					if r.s <= 20*i+10 && r.e >= 20*i {
						want++
					}
				}
			}
			if answers != want {
				t.Fatalf("%s n=%d: %d answers, want %d", name, n, answers, want)
			}
			logn := bits.Len(uint(len(rs)))
			bound := 4 * (answers + n) * logn
			t.Logf("%s n=%d: %d nodes for %d queries and %d answers (bound %d)", name, n, examined, n, answers, bound)
			if examined > bound {
				t.Errorf("%s n=%d: %d nodes examined, more than 4·(answers+queries)·log n = %d", name, n, examined, bound)
			}
			perQuery[k] = float64(examined) / float64(answers+n)
		}
		if r := perQuery[1] / perQuery[0]; r > 1.6 {
			t.Errorf("%s: work per answer grows %.2f× for 8× the ranges (log is about 1.3×)", name, r)
		}
	}
}

// The bulk mark of one file of K items with an adversarial lapsed mark (one
// wide range) and K nested ones: allocations linear in K (counted).
func TestZZSpansBulkMarkWithAdversarialMarksIsLinear(t *testing.T) {
	var a [2]uint64
	for k, n := range []int{250, 2000} {
		l := revOneBigFile(t, n)
		st := NewMemStore()
		s := growthOpen(t, st, l)
		d := s.Doc()
		first := d.Items[0]
		for j := 0; j < 16; j++ { // one wide and nested lapsed marks
			p := first.place()
			p.Hunks, p.Start, p.End = true, j, (1<<30)-j
			st.Put(Mark{Scope: d.Scope, Content: ContentID{0xfa, byte(j)}, Place: p, Title: fmt.Sprint(j)})
		}
		if err := s.Reload(l); err != nil {
			t.Fatal(err)
		}
		var all []ContentID
		for _, it := range s.Doc().Items {
			all = append(all, it.Content)
		}
		a[k] = growthAllocs1(func() {
			if _, err := s.MarkAll(all); err != nil {
				t.Fatal(err)
			}
		})
	}
	r := float64(a[1]) / float64(a[0])
	t.Logf("bulk mark with 16 wide lapsed marks, 250 → 2000 items: %d → %d allocations (%.2f×)", a[0], a[1], r)
	if r > 12 {
		t.Errorf("%.1f× the allocations for 8× the items: not linear", r)
	}
}
