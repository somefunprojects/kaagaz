package main

// Reviewer tests (rev-mech). Shapes of "a test asserts on wall-clock time" that the scan
// misses. The first three are the shapes of tests already in scripts/check.serial that the
// scan does not find (ui TestTFWSMarkCostPerKeystroke, ui TestZZRevFindPerfSlowPathQueries,
// view TestZZReview4HugeClusterInViewCostsEveryKeystroke, text/buffer
// TestZZDeadE4RFirstQueryCost): 11 of the 58 serial entries. A new test written like them
// passes the scan and runs in the parallel part of check fast.

import (
	"strings"
	"testing"
)

var zzRevMechMissed = map[string]string{
	// a closure that returns the elapsed time; the Test compares its result
	"a/a_test.go": `package a

import (
	"testing"
	"time"
)

func TestClosureCost(t *testing.T) {
	cost := func() time.Duration {
		start := time.Now()
		work()
		return time.Since(start)
	}
	if d := cost(); d > 5*time.Millisecond {
		t.Fatalf("a keystroke took %v (budget 5 ms)", d)
	}
}

func work() {}
`,
	// a helper function that returns a median duration (view's zzr3LongMedian)
	"b/b_test.go": `package b

import (
	"testing"
	"time"
)

func median(n int, f func()) time.Duration {
	var best time.Duration = time.Hour
	for range n {
		t0 := time.Now()
		f()
		best = min(best, time.Since(t0))
	}
	return best
}

func TestHelperReturnsDuration(t *testing.T) {
	d := median(9, func() {})
	if d > time.Millisecond {
		t.Errorf("frame %v (budget 1 ms)", d)
	}
}
`,
	// a clock helper (text/buffer's nowNanos)
	"c/c_test.go": `package c

import (
	"testing"
	"time"
)

func nowNanos() int64 { return time.Now().UnixNano() }

func TestNanosHelper(t *testing.T) {
	t0 := nowNanos()
	work()
	if ms := float64(nowNanos()-t0) / 1e6; ms > 4 {
		t.Fatalf("query %.2f ms (budget 4)", ms)
	}
}

func work() {}
`,
	// testing.Benchmark inside a Test
	"d/d_test.go": `package d

import "testing"

func TestBenchmarkBudget(t *testing.T) {
	r := testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
		}
	})
	if r.NsPerOp() > 1000 {
		t.Fatalf("%d ns/op (budget 1000)", r.NsPerOp())
	}
}
`,
	// a short deadline channel as the budget
	"e/e_test.go": `package e

import (
	"testing"
	"time"
)

func TestDeadlineChannel(t *testing.T) {
	done := make(chan struct{})
	go func() { close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Millisecond):
		t.Fatal("not done within 20 ms")
	}
}
`,
	// the asserting helper is in a non-test file (another package's test helper)
	"internal/perf/perf.go": `package perf

import (
	"testing"
	"time"
)

func Under(t *testing.T, start time.Time, budget time.Duration) {
	if d := time.Since(start); d > budget {
		t.Fatalf("took %v (budget %v)", d, budget)
	}
}
`,
	"f/f_test.go": `package f

import (
	"testing"
	"time"

	"example.com/x/internal/perf"
)

func TestHelperInOtherPackage(t *testing.T) {
	start := time.Now()
	perf.Under(t, start, 5*time.Millisecond)
}
`,
	// time imported under another name
	"g/g_test.go": `package g

import (
	"testing"
	tm "time"
)

func TestAliasedTime(t *testing.T) {
	start := tm.Now()
	if tm.Since(start) > tm.Millisecond {
		t.Fatal("slow")
	}
}
`,
}

func TestZZRevMechMissedShapes(t *testing.T) {
	files := map[string]string{"scripts/check.serial": "# nothing serial\n"}
	for k, v := range zzRevMechMissed {
		files[k] = v
	}
	dir := tree(t, files)
	out, _ := scan(t, dir)
	for _, want := range []string{
		"TestClosureCost in a ", "TestHelperReturnsDuration in b ", "TestNanosHelper in c ",
		"TestBenchmarkBudget in d ", "TestDeadlineChannel in e ", "TestHelperInOtherPackage in f ",
		"TestAliasedTime in g ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("not reported: %sasserts on wall-clock time", want)
		}
	}
	if t.Failed() {
		t.Logf("scan output:\n%s", out)
	}
}

// Helpers are followed by bare name across the package, so a helper METHOD Close that
// asserts makes every new test that closes a file "assert on wall-clock time": a test with
// no timing at all fails the check until it is put in check.serial.
func TestZZRevMechHelperNameCollisionIsNotAnAssertion(t *testing.T) {
	dir := tree(t, map[string]string{
		"scripts/check.serial": "w TestRigCloses\n",
		"w/rig_test.go": `package w

import (
	"testing"
	"time"
)

type rig struct{ t *testing.T; start time.Time }

func (r *rig) Close() {
	if time.Since(r.start) > time.Second {
		r.t.Fatal("close was slow")
	}
}

func TestRigCloses(t *testing.T) { r := &rig{t: t, start: time.Now()}; r.Close() }
`,
		"w/parse_test.go": `package w

import (
	"os"
	"testing"
)

func TestParseFile(t *testing.T) {
	f, err := os.Open("parse_test.go")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}
`,
	})
	out, rc := scan(t, dir)
	if rc != 0 || strings.Contains(out, "TestParseFile") {
		t.Fatalf("a test with no timing (it calls os.File.Close) is flagged: exit %d\n%s", rc, out)
	}
}
