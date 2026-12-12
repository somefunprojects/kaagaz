package diffcore

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// cascade builds n blocks "v<i>\n}\n" whose v lines gain a trailing space in
// the target, followed by six changed lines. Every v line becomes a one-line
// modification separated from the next by a "}" line: the input that made
// an earlier gap merge fold the whole file into one hunk, in quadratic time.
func cascade(n int) (a, b []byte) {
	var x, y bytes.Buffer
	for i := range n {
		fmt.Fprintf(&x, "v%d\n}\n", i)
		fmt.Fprintf(&y, "v%d \n}\n", i)
	}
	for i := range 6 {
		fmt.Fprintf(&x, "old%d\n", i)
		fmt.Fprintf(&y, "new%d\n", i)
	}
	return x.Bytes(), y.Bytes()
}

func TestCascadeStaysSmall(t *testing.T) {
	a, b := cascade(1000)
	r := checkDiff(t, a, b, Options{})
	if len(r.Hunks) < 999 {
		t.Fatalf("got %d hunks; the gap merge cascaded", len(r.Hunks))
	}
}

// TestGapMergeAbsorbsLittle checks the bound promised by mergeTrivialGaps:
// the unchanged lines it pulls into hunks never exceed the changed lines,
// and each is short.
func TestGapMergeAbsorbsLittle(t *testing.T) {
	g := newGen(21)
	check := func(a, b []byte) {
		ta, tb := bytetext.New(a), bytetext.New(b)
		bud := newBudget(context.Background(), Options{})
		es, _ := alignLines(ta, tb, Histogram, bud)
		es = slide(ta, tb, restoreExact(ta, tb, es, bud), bud)
		changed, lines, nbytes := 0, 0, 0
		for _, e := range es {
			changed += e.size()
			lines -= e.a1 - e.a0
			nbytes -= ta.Span(bytetext.LineRange{Start: e.a0, End: e.a1}).Len()
		}
		for _, e := range mergeTrivialGaps(ta, append([]edit(nil), es...), bud) {
			lines += e.a1 - e.a0
			nbytes += ta.Span(bytetext.LineRange{Start: e.a0, End: e.a1}).Len()
		}
		if lines > changed || nbytes > maxTrivialLine*lines {
			t.Fatalf("absorbed %d unchanged lines (%d bytes) into hunks with %d changed lines", lines, nbytes, changed)
		}
	}
	for range 3000 {
		check(g.pair(60))
	}
	check(cascade(500))
}

// cost is the work one Diff call does, counted rather than timed so that
// machine load cannot change it: the steps the pipeline reports through
// testHookWork (every metered step plus the line comparisons of the
// mandatory passes), and the heap allocations and bytes it makes, which
// catch quadratic copying in any stage, metered or not.
type cost struct {
	steps, allocs, bytes float64
}

func measureCost(t *testing.T, a, b []byte) cost {
	t.Helper()
	ta, tb := bytetext.New(a), bytetext.New(b)
	var steps int64
	testHookWork = func(n int64) { steps = n }
	defer func() { testHookWork = nil }()
	run := func() {
		if _, err := Diff(context.Background(), ta, tb, Options{}); err != nil {
			t.Fatal(err)
		}
	}
	var c cost
	c.allocs = testing.AllocsPerRun(1, run)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	c.bytes = float64(after.TotalAlloc - before.TotalAlloc)
	c.steps = float64(steps)
	if steps <= 0 {
		t.Fatal("testHookWork reported no work")
	}
	return c
}

// TestLinearScaling checks that doubling the input at most about doubles
// the work, on inputs that once took quadratic time. It counts steps,
// allocations and allocated bytes instead of timing, so it gives the same
// answer on an idle and a loaded machine; a quadratic stage shows as a
// ratio near 4.
func TestLinearScaling(t *testing.T) {
	if testing.Short() {
		t.Skip("large inputs")
	}
	inputs := map[string]func(n int) ([]byte, []byte){
		"cascade":   cascade,
		"scattered": func(n int) ([]byte, []byte) { return scattered(2*n, n/5) },
		"frequent":  frequentOnly,
	}
	for name, mk := range inputs {
		t.Run(name, func(t *testing.T) {
			cost := func(n int) cost { a, b := mk(n); return measureCost(t, a, b) }
			small, large := cost(20000), cost(40000)
			for _, m := range []struct {
				what       string
				s, l, most float64
			}{
				{"steps", small.steps, large.steps, 2.5},
				{"allocations", small.allocs, large.allocs, 2.5},
				{"allocated bytes", small.bytes, large.bytes, 2.5},
			} {
				ratio := m.l / m.s
				t.Logf("%s: %.0f -> %.0f (%.2fx)", m.what, m.s, m.l, ratio)
				if ratio > m.most {
					t.Errorf("2x input took %.2fx the %s (%.0f -> %.0f), want at most %.1fx", ratio, m.what, m.s, m.l, m.most)
				}
			}
		})
	}
}

// TestDeadlineCoversAllStages checks that every stage after the deadline
// stops refining. It counts clock reads instead of timing, so it does not
// depend on machine load: once the clock has passed the deadline, the number
// of further reads must not grow with the number of hunks.
func TestDeadlineCoversAllStages(t *testing.T) {
	a, b := cascade(64000)
	ta, tb := bytetext.New(a), bytetext.New(b)
	base := time.Unix(1000, 0)
	defer func() { now = time.Now }()
	for _, expire := range []int{1, 2, 3, 5, 8} {
		calls := 0
		now = func() time.Time {
			calls++
			if calls > expire {
				return base.Add(time.Hour)
			}
			return base
		}
		r, err := Diff(context.Background(), ta, tb, Options{Deadline: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		if err := Verify(ta, tb, r); err != nil {
			t.Fatal(err)
		}
		if r.Precision == Exact {
			t.Errorf("expire after %d reads: result claims to be exact", expire)
		}
		if after := calls - expire; after > 8 {
			t.Errorf("expire after %d reads: %d more clock reads, want a constant few", expire, after)
		}
	}
}
