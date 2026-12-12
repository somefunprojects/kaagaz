package diffcore

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/bytetext"
)

// TestDiffShapes measures Diff (and, if git is installed, git diff
// --no-index) on big file pairs of several shapes. It is a measurement, not a
// check: it asserts nothing but exactness of ours (Diff verifies itself) and
// prints one row per shape and size.
//
// Gated: KAAGAZ_DIFFSHAPES=1 go test -run TestDiffShapes -v -timeout 3h ./review/diffcore
//
// KAAGAZ_DIFFSHAPES_N   comma list of line counts (default 25000,50000,100000,200000)
// KAAGAZ_DIFFSHAPES_SHAPES comma list of shape names (default all)
// KAAGAZ_DIFFSHAPES_GIT=0 skips git; KAAGAZ_DIFFSHAPES_OURS=0 skips ours
// KAAGAZ_DIFFSHAPES_CAP seconds one run may take before it is abandoned
// KAAGAZ_DIFFSHAPES_MYERS=1 runs ours with the Myers path forced instead
// (Algorithm Myers, InnerMaxBytes -1: the loader's path for files over a
// megabyte), without and with a 1 s deadline
//
// Ours runs three ways: zero Options (no deadline, what a caller gets by
// default), Deadline 2s, and MaxCost 50M. Each is the best of three; the
// columns also give allocations, the internal events seen (which path ran:
// align.myers, align.out-of-budget, myers.cutoff), the work steps refine
// counted, and whether the result was Coarse.
func TestDiffShapes(t *testing.T) {
	if os.Getenv("KAAGAZ_DIFFSHAPES") != "1" {
		t.Skip("set KAAGAZ_DIFFSHAPES=1 to run the big-file shape measurements")
	}
	sizes := []int{25_000, 50_000, 100_000, 200_000}
	if s := os.Getenv("KAAGAZ_DIFFSHAPES_N"); s != "" {
		sizes = nil
		for _, f := range strings.Split(s, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(f))
			if err != nil {
				t.Fatalf("KAAGAZ_DIFFSHAPES_N: %v", err)
			}
			sizes = append(sizes, n)
		}
	}
	want := map[string]bool{}
	if s := os.Getenv("KAAGAZ_DIFFSHAPES_SHAPES"); s != "" {
		for _, f := range strings.Split(s, ",") {
			want[strings.TrimSpace(f)] = true
		}
	}
	capRun := 300 * time.Second
	if s := os.Getenv("KAAGAZ_DIFFSHAPES_CAP"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatalf("KAAGAZ_DIFFSHAPES_CAP: %v", err)
		}
		capRun = time.Duration(n) * time.Second
	}
	git, gitErr := exec.LookPath("git")
	if os.Getenv("KAAGAZ_DIFFSHAPES_GIT") == "0" {
		gitErr = fmt.Errorf("disabled")
	}
	runOurs := os.Getenv("KAAGAZ_DIFFSHAPES_OURS") != "0"
	dir := t.TempDir()

	for _, sh := range diffShapes {
		if len(want) > 0 && !want[sh.name] {
			continue
		}
		for _, n := range sizes {
			a, b := sh.gen(n)
			if runOurs {
				opts := []struct {
					name string
					o    Options
				}{
					{"default", Options{}},
					{"deadline2s", Options{Deadline: 2 * time.Second}},
					{"maxcost50M", Options{MaxCost: 50_000_000}},
				}
				if os.Getenv("KAAGAZ_DIFFSHAPES_MYERS") == "1" {
					// Stage 2 L0: the Myers path forced, as the loader takes
					// it for a file over a megabyte (changeset diffText:
					// Algorithm Myers, no inner edits), with no deadline
					// and with the first load's 1 s
					opts = opts[:0]
					opts = append(opts, struct {
						name string
						o    Options
					}{"myers", Options{Algorithm: Myers, InnerMaxBytes: -1}}, struct {
						name string
						o    Options
					}{"myers-1s", Options{Algorithm: Myers, InnerMaxBytes: -1, Deadline: time.Second}})
				}
				for _, o := range opts {
					t.Logf("%s", measureOurs(sh.name, n, o.name, a, b, o.o, capRun))
				}
			}
			if gitErr == nil {
				pa, pb := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
				if err := os.WriteFile(pa, a, 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(pb, b, 0o644); err != nil {
					t.Fatal(err)
				}
				for _, alg := range []string{"--histogram", "--patience", "--minimal", "--diff-algorithm=myers"} {
					t.Logf("%s", measureGit(git, sh.name, n, alg, pa, pb, capRun))
				}
			}
		}
	}
}

type diffShape struct {
	name string
	gen  func(n int) (a, b []byte)
}

var diffShapes = []diffShape{
	{"a-every3rd", func(n int) ([]byte, []byte) {
		return shapeLines(n, func(i int) (string, string) {
			s := uniqLine(i)
			if i%3 == 0 {
				return s, s[:len(s)-1] + " // changed\n"
			}
			return s, s
		})
	}},
	{"b-every-line", func(n int) ([]byte, []byte) {
		return shapeLines(n, func(i int) (string, string) {
			s := uniqLine(i)
			return s, s[:len(s)-1] + " // changed\n"
		})
	}},
	{"c-1pct-random", func(n int) ([]byte, []byte) {
		r := rand.New(rand.NewPCG(7, uint64(n)))
		return shapeLines(n, func(i int) (string, string) {
			s := uniqLine(i)
			if r.IntN(100) == 0 {
				return s, s[:len(s)-1] + " // changed\n"
			}
			return s, s
		})
	}},
	// d: protobuf-descriptor-like rows: 8 bytes drawn from 2 values, so there
	// are 256 distinct lines and each occurs hundreds of times. Every third
	// row changes to another row of the same alphabet.
	{"d-genbytes-3rd", func(n int) ([]byte, []byte) {
		r := rand.New(rand.NewPCG(9, uint64(n)))
		return shapeLines(n, func(i int) (string, string) {
			s := byteRow(r)
			if i%3 == 0 {
				return s, byteRow(r)
			}
			return s, s
		})
	}},
	// d2: the extreme: one repeated line, every third replaced by another.
	{"d2-repeat-3rd", func(n int) ([]byte, []byte) {
		return shapeLines(n, func(i int) (string, string) {
			const s = "0x12, 0x34,\n"
			if i%3 == 0 {
				return s, "0x56, 0x78,\n"
			}
			return s, s
		})
	}},
	// d3: rows from 2^24 possible values, so nearly every line is unique but
	// they look alike; every third row changes.
	{"d3-genbytes-uniq-3rd", func(n int) ([]byte, []byte) {
		r := rand.New(rand.NewPCG(11, uint64(n)))
		row := func() string {
			var sb strings.Builder
			for range 12 {
				fmt.Fprintf(&sb, "0x%02x, ", r.IntN(256))
			}
			return strings.TrimSuffix(sb.String(), " ") + "\n"
		}
		return shapeLines(n, func(i int) (string, string) {
			s := row()
			if i%3 == 0 {
				return s, row()
			}
			return s, s
		})
	}},
	{"e-move10k", func(n int) ([]byte, []byte) {
		const blk = 10_000
		lines := make([]string, n)
		for i := range lines {
			lines[i] = uniqLine(i)
		}
		from, to := n/4, 3*n/4
		moved := lines[from : from+blk]
		var out []string
		out = append(out, lines[:from]...)
		out = append(out, lines[from+blk:to]...)
		out = append(out, moved...)
		out = append(out, lines[to:]...)
		return []byte(strings.Join(lines, "")), []byte(strings.Join(out, ""))
	}},
}

func uniqLine(i int) string {
	return fmt.Sprintf("\tvalue%d := compute(%d, %d)\n", i, i*7919%100003, i)
}

func byteRow(r *rand.Rand) string {
	var sb strings.Builder
	for range 8 {
		if r.IntN(2) == 0 {
			sb.WriteString("0x12, ")
		} else {
			sb.WriteString("0x34, ")
		}
	}
	return strings.TrimSuffix(sb.String(), " ") + "\n"
}

func shapeLines(n int, f func(i int) (string, string)) (a, b []byte) {
	var ba, bb bytes.Buffer
	for i := range n {
		x, y := f(i)
		ba.WriteString(x)
		bb.WriteString(y)
	}
	return ba.Bytes(), bb.Bytes()
}

func measureOurs(shape string, n int, opt string, a, b []byte, o Options, capRun time.Duration) string {
	ta, tb := bytetext.New(a), bytetext.New(b)
	best := time.Duration(1<<63 - 1)
	var allocs, bytesAlloc uint64
	var res Result
	var events map[string]int
	var work int64
	timedOut := false
	runs := 3
	for range 3 {
		ev := map[string]int{}
		var steps atomic.Int64
		testHookEvent = func(name string) { ev[name]++ }
		testHookWork = func(s int64) { steps.Store(s) }
		ctx, cancel := context.WithTimeout(context.Background(), capRun)
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		t0 := time.Now()
		r, err := Diff(ctx, ta, tb, o)
		d := time.Since(t0)
		runtime.ReadMemStats(&m1)
		cancel()
		testHookEvent, testHookWork = nil, nil
		if err != nil {
			timedOut = true
			best = d
			break
		}
		if d < best {
			best = d
			allocs, bytesAlloc = m1.Mallocs-m0.Mallocs, m1.TotalAlloc-m0.TotalAlloc
			res, events, work = r, ev, steps.Load()
		}
		if d > 20*time.Second {
			runs = 1 // best of 1 for slow runs
			break
		}
	}
	if timedOut {
		return fmt.Sprintf("OURS shape=%s n=%d opts=%s ABANDONED after %.1fs (cap)", shape, n, opt, best.Seconds())
	}
	return fmt.Sprintf("OURS shape=%s n=%d opts=%s runs=%d ms=%.1f allocs=%d allocMB=%.1f hunks=%d precision=%s work=%d events=%v",
		shape, n, opt, runs, float64(best.Microseconds())/1000, allocs, float64(bytesAlloc)/(1<<20), len(res.Hunks), res.Precision, work, events)
}

type countWriter struct{ n int64 }

func (c *countWriter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

func measureGit(git, shape string, n int, alg, pa, pb string, capRun time.Duration) string {
	best := time.Duration(1<<63 - 1)
	var out int64
	runs := 0
	for range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), capRun)
		// Output goes to a pipe, not /dev/null: git skips the content diff
		// when stdout is /dev/null.
		cmd := testgit.CommandPathContext(ctx, git, "", "diff", "--no-index", "--no-color", "--no-ext-diff", alg, "--", pa, pb)
		cmd.Env = testgit.Env("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		cw := &countWriter{}
		cmd.Stdout = cw
		t0 := time.Now()
		err := cmd.Run() // exit status 1 means "differences found"
		d := time.Since(t0)
		expired := ctx.Err() != nil
		cancel()
		if expired {
			return fmt.Sprintf("GIT  shape=%s n=%d alg=%s ABANDONED after %.1fs (cap)", shape, n, alg, d.Seconds())
		}
		if ee, ok := err.(*exec.ExitError); err != nil && (!ok || ee.ExitCode() != 1) {
			return fmt.Sprintf("GIT  shape=%s n=%d alg=%s error: %v", shape, n, alg, err)
		}
		runs++
		if d < best {
			best, out = d, cw.n
		}
		if d > 10*time.Second {
			break // best of 1 for slow runs
		}
	}
	return fmt.Sprintf("GIT  shape=%s n=%d alg=%s ms=%.1f runs=%d outKB=%d", shape, n, alg, float64(best.Microseconds())/1000, runs, out>>10)
}
