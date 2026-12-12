//go:build unix

package comments

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// BenchmarkCanonical measures Canonical on a StateDir-like path whose
// worktree parent is crowded (21,122 entries, as $TMPDIR was in the swap
// measurement) or normal (300). KGZ_CANON_BENCH_BASE picks where the
// fixture is built (default: a test temp dir, which sits in $TMPDIR).
// Reports wall ns/op and cpu-ns/op (user+system, whole process).
func BenchmarkCanonical(b *testing.B) { benchCanonical(b, nil) }

// BenchmarkCanonicalCold is BenchmarkCanonical with nothing remembered
// between calls: the first New on a path.
func BenchmarkCanonicalCold(b *testing.B) { benchCanonical(b, forgetSpellings) }

func benchCanonical(b *testing.B, before func()) {
	base := os.Getenv("KGZ_CANON_BENCH_BASE")
	if base == "" {
		base = b.TempDir()
	} else {
		var err error
		base, err = os.MkdirTemp(base, "canonbench")
		ok(b, err)
		b.Cleanup(func() { os.RemoveAll(base) })
	}
	for _, c := range []struct {
		name string
		n    int
	}{{"normal", 300}, {"crowded", 21122}} {
		parent := filepath.Join(base, c.name)
		ok(b, os.MkdirAll(filepath.Join(parent, "Wt", "state"), 0o700))
		for i := 0; i < c.n; i++ {
			f, err := os.Create(filepath.Join(parent, fmt.Sprintf("entry-%05d.tmp", i)))
			ok(b, err)
			f.Close()
		}
		// Spelled as a host would hand it in: through the worktree's own spelling.
		target := filepath.Join(parent, "Wt", "state")
		b.Run(c.name, func(b *testing.B) {
			var ru0, ru1 syscall.Rusage
			syscall.Getrusage(syscall.RUSAGE_SELF, &ru0)
			start := time.Now()
			for i := 0; i < b.N; i++ {
				if before != nil {
					before()
				}
				if _, err := Canonical(target); err != nil {
					b.Fatal(err)
				}
			}
			wall := time.Since(start)
			syscall.Getrusage(syscall.RUSAGE_SELF, &ru1)
			cpu := time.Duration(syscall.TimevalToNsec(ru1.Utime) - syscall.TimevalToNsec(ru0.Utime) +
				syscall.TimevalToNsec(ru1.Stime) - syscall.TimevalToNsec(ru0.Stime))
			b.ReportMetric(float64(cpu.Nanoseconds())/float64(b.N), "cpu-ns/op")
			b.ReportMetric(float64(wall.Nanoseconds())/float64(b.N), "wall-ns/op")
		})
	}
}
