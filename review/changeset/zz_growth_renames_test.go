package changeset_test

// Doubling test (growth audit, 2026-11-26): loading a change set grows
// linearly with the number of renamed files when the renames are exact.
// It compares heap allocations (fewest of three loads, which load on the
// machine does not change) at n and 2n renames. Inexact renames (edited
// files) are paired by comparing every deleted file with every added one,
// as git does under diff.renameLimit (maxRenamePairs): quadratic by design
// up to that bound, and logged here, not asserted.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

func growthRenameRepo(t *testing.T, n int, edited bool) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	text := func(i int) string {
		var b strings.Builder
		fmt.Fprintf(&b, "package r\n\nfunc F%05d() int {\n", i)
		for l := 0; l < 24; l++ {
			fmt.Fprintf(&b, "\tv%d := %d // file %d\n", l, l, i)
		}
		b.WriteString("\treturn 0\n}\n")
		return b.String()
	}
	write := func(rel, s string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < n; i++ {
		write(fmt.Sprintf("old/r%05d.go", i), text(i))
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "base")
	for i := 0; i < n; i++ {
		if err := os.Remove(filepath.Join(dir, "old", fmt.Sprintf("r%05d.go", i))); err != nil {
			t.Fatal(err)
		}
		s := text(i)
		if edited {
			s = strings.Replace(s, " := 0 //", " := 7 //", 1)
		}
		write(fmt.Sprintf("new/r%05d.go", i), s)
	}
	return dir
}

func growthLoad(t *testing.T, dir string, n int) (allocs uint64, d time.Duration) {
	t.Helper()
	allocs, d = ^uint64(0), time.Hour
	for r := 0; r < 3; r++ {
		runtime.GC()
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		t0 := time.Now()
		cs, err := changeset.Load(context.Background(), dir, "HEAD", "", changeset.Options{Git: gitsource.Git, Deadline: time.Second})
		d = min(d, time.Since(t0))
		runtime.ReadMemStats(&b)
		if err != nil {
			t.Fatal(err)
		}
		renamed := 0
		for _, f := range cs.Files {
			if f.Status == changeset.Renamed {
				renamed++
			}
		}
		if renamed != n {
			t.Fatalf("%d renames found, %d made", renamed, n)
		}
		allocs = min(allocs, b.Mallocs-a.Mallocs)
	}
	return allocs, d
}

func TestGrowthRenames(t *testing.T) {
	needGit(t)
	for _, edited := range []bool{false, true} {
		var a [2]uint64
		var d [2]time.Duration
		for i, n := range []int{60, 120} {
			a[i], d[i] = growthLoad(t, growthRenameRepo(t, n, edited), n)
		}
		r := float64(a[1]) / float64(a[0])
		t.Logf("edited=%v: Load, 60 → 120 renames: %d → %d allocations (ratio %.2f), %v → %v (ratio %.2f)",
			edited, a[0], a[1], r, d[0], d[1], float64(d[1])/float64(d[0]))
		if !edited && r > 2.3 {
			t.Errorf("Load: allocations grow %.2f× when exact renames double (%d → %d), want at most 2.3×: superlinear", r, a[0], a[1])
		}
	}
}
