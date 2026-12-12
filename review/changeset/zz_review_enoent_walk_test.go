package changeset

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Review of 238d62c (a path gone or replaced mid-walk is changed during
// scan; at most maxScans passes with pauses), restated at R117 B 3c on
// git's list: the tree is changed at the read's seams; no assertion is on
// elapsed time.

// TestZZEnoentDeadlineInPauseIsBudgetNotError: the pauses spend the load's
// time budget (Options.MaxTime), and scanWait does not end at the budget's
// deadline. When the deadline passes during a pause, the next pass must not
// make Load return an error: the load's contract (Options.MaxTime) is a change set that says
// the budget was used up (BudgetPath), with what still changed shown as
// changed during scan. The pause here is made longer than the budget (a
// stand-in for 3.2 s against a short MaxTime); nothing is asserted on time.
func TestZZEnoentDeadlineInPauseIsBudgetNotError(t *testing.T) {
	dir := vanishTree(t)
	target := filepath.Join(dir, "sub", "b.txt")
	// changed from the base, so git lists it; then written inside every
	// read of it (after the open's stat): it churns every pass
	if err := os.WriteFile(target, []byte("b changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	n := 0
	testHookAfterOpen = func(full string) {
		if full == target {
			n++
			os.WriteFile(target, []byte(strings.Repeat("b", n)+"\n"), 0o644)
		}
	}
	defer func() { testHookAfterOpen = nil }()
	const budget = 500 * time.Millisecond
	old := scanWait
	scanWait = func(ctx context.Context, d time.Duration) { time.Sleep(budget + 300*time.Millisecond) }
	defer func() { scanWait = old }()
	cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: testGit, MaxTime: budget})
	if err != nil {
		t.Fatalf("Load: %v; want a change set naming the used-up budget (BudgetPath) and the changed path", err)
	}
	found := false
	for _, f := range cs.Files {
		if f.Path() == BudgetPath {
			found = true
		}
	}
	if !found {
		t.Errorf("no BudgetPath change though the time budget ran out")
	}
}

// TestZZEnoentConcurrentWriterEnds: a writer that never pauses (files
// created, removed and replaced under the tree and its nested .git, from another
// goroutine, under -race) ends in a visible outcome: clean or torn,
// never unreadable, never a hang.
func TestZZEnoentConcurrentWriterEnds(t *testing.T) {
	dir := vanishTree(t)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ctx.Err() == nil; i++ {
			p := filepath.Join(dir, "nested", ".git", "objects", "x", "y")
			q := filepath.Join(dir, "sub", "deeper")
			switch i % 4 {
			case 0:
				os.Remove(p)
			case 1:
				os.WriteFile(p, []byte("loose object\n"), 0o644)
			case 2:
				os.RemoveAll(q)
			case 3:
				os.MkdirAll(q, 0o755)
				os.WriteFile(filepath.Join(q, "c.txt"), []byte("c\n"), 0o644)
			}
		}
	}()
	cs, err := Load(context.Background(), dir, "HEAD", "", Options{Git: testGit})
	cancel()
	wg.Wait()
	if err != nil {
		t.Errorf("Load under a churning writer: %v", err)
	}
	if cs != nil {
		_, tm := cs.Manifests()
		for p, e := range tm.Entries {
			if e.Type == TypeUnreadable {
				t.Errorf("Load under a churning writer produced unreadable entry %s: %q", p, e.Detail)
			}
		}
	}
}
