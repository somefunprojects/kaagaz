package changeset

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type rev1WriteAfterListGit struct {
	GitList
	path  string
	lists int
}

func (g *rev1WriteAfterListGit) List(ctx context.Context, dir, base string, ignored bool) (*WorkList, error) {
	wl, err := g.GitList.List(ctx, dir, base, ignored)
	g.lists++
	if g.lists >= 2 {
		os.WriteFile(g.path, fmt.Appendf(nil, "relist-write-%d\n", g.lists), 0o644)
	}
	return wl, err
}

// R117 B 3c review (round 1): R16 / Options.MaxScans pass and pause bound
// (TestRepeatBound was deleted in 3c). Options.MaxScans==0 promises at most
// maxScans (8) passes and 6.35 s of pauses (load.go:32, readpath.go:62-68).
// Because readListed and gitTree's late-write loop each take a full maxScans
// pass budget without sharing it, a load can run 15 opens and 14 pauses
// totalling 12.7 s.
func TestZZRev1_3c_RepeatBoundExceeded(t *testing.T) {
	r := newRepoT(t)
	r.write("f.txt", "0\n")
	base := r.commit()
	r.write("f.txt", "changed\n")
	target := filepath.Join(r.dir, "f.txt")
	opens := 0
	testHookAfterOpen = func(full string) {
		if full == target {
			opens++
			if opens < maxScans {
				os.WriteFile(target, fmt.Appendf(nil, "open-write-%d\n", opens), 0o644)
			}
		}
	}
	var pauses []time.Duration
	old := scanWait
	scanWait = func(_ context.Context, d time.Duration) { pauses = append(pauses, d) }
	defer func() {
		scanWait = old
		testHookAfterOpen = nil
	}()
	g := &rev1WriteAfterListGit{GitList: testGit, path: target}
	cs, err := Load(context.Background(), r.dir, base, "", Options{Git: g})
	if err != nil {
		t.Fatal(err)
	}
	var total time.Duration
	for _, d := range pauses {
		total += d
	}
	if len(pauses) > maxScans-1 || total > 6350*time.Millisecond {
		t.Fatalf("exceeded maxScans (%d) / 6.35s bound: opens=%d lists=%d pauses=%d total=%v (%v) torn=%v",
			maxScans, opens, g.lists, len(pauses), total, pauses, cs.Torn)
	}
}
