package gitlist

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestFixtures times List on the big fixtures under ~/.cache/kaagaz/fixtures (warm,
// best of 3). It runs only when KAAGAZ_GITLIST_FIXTURES names that
// folder (or "1" for the default), and never with -short: it reads the
// owner's real configuration (lfs filters included), as the editor would.
func TestFixtures(t *testing.T) {
	dir := os.Getenv("KAAGAZ_GITLIST_FIXTURES")
	if dir == "" || testing.Short() {
		t.Skip("set KAAGAZ_GITLIST_FIXTURES=1 (and no -short) to time the fixtures")
	}
	if dir == "1" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".cache", "kaagaz", "fixtures")
	}
	for _, name := range []string{"bun-restructure", "bun-zig2rust", "genproto-regen", "genproto-apiv2"} {
		root := filepath.Join(dir, name)
		if _, err := os.Stat(root); err != nil {
			t.Logf("%s: missing", name)
			continue
		}
		l, err := New(context.Background(), root, Options{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		best := time.Hour
		var res, bestRes *Result
		for range 4 { // the first warms
			res, err = l.List(context.Background(), "")
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if res.Took < best {
				best, bestRes = res.Took, res
			}
		}
		counts := map[Status]int{}
		lines := 0
		for _, r := range res.Rows {
			counts[r.Status]++
			lines += r.Added + r.Deleted
		}
		t.Logf("%s: best %v; rows %d (%v), lines %d, more %d, filters %v used %d, notes %q",
			name, best.Round(time.Millisecond), len(res.Rows), counts, lines, res.More, res.Filters.Drivers, res.Filters.Used, res.Notes)
		for _, c := range bestRes.Calls {
			t.Logf("    %-20s %v", c.Name, c.Took.Round(time.Millisecond))
		}
		l.Close()
	}
}
