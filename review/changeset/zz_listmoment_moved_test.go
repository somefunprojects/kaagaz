package changeset_test

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Test agent (Opus 5.5), 2026-12-12, on whether the four list-moment loads
// of zz_fable_listmoment_test.go correct themselves: a load that ended clean
// on rows no one moment of the tree held; with the tree at rest after it,
// does the look the review runs (ChangeSet.Moved: the rows' stats, then git's
// list again, relist) name a path? A path named is "changed since loaded" in
// the review's head (ui: rv.moved).
//
// Each test makes the reviewer's own load through the reviewer's wrapper
// (fableGitBetween) and requires the reviewer's premise: the load ended
// clean (not torn) with the wrong rows. If the load is torn or right, the
// case did not happen, and the test fails as "premise".

func listMomentMoved(t *testing.T, top string, arm func(), done func() bool, wrong func(old, new map[string]bool) string) {
	t.Helper()
	arm()
	cs := fableLoad(t, top)
	if !done() {
		t.Fatal("premise: the wrapper did not make its change between the list's calls")
	}
	rows, old, new := fableRows(cs)
	if cs.Torn {
		t.Fatalf("premise: the load is torn (changed during scan), not clean on wrong rows: %v", rows)
	}
	miss := wrong(old, new)
	if miss == "" {
		t.Fatalf("premise: the load's rows are right, not wrong: %v", rows)
	}
	t.Logf("the load ended clean and %s; rows:\n  %s", miss, strings.Join(rows, "\n  "))
	// the tree is at rest: the wrapper made its change once and is disarmed
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	restat, err := cs.Restat(ctx)
	if err != nil {
		t.Fatalf("Restat: %v", err)
	}
	start := time.Now()
	moved, err := cs.Moved(ctx)
	took := time.Since(start)
	if err != nil {
		t.Fatalf("Moved: %v", err)
	}
	if moved == "" {
		t.Errorf("Moved, with the tree at rest after a load clean on wrong rows, names no path: the review never says changed since loaded of its own. Rows:\n  %s",
			strings.Join(rows, "\n  "))
		return
	}
	by := "relist (git's list again)"
	if restat != "" {
		by = "Restat (the rows' stats)"
	}
	t.Logf("Moved named %q in %v, by %s", moved, took.Round(time.Millisecond), by)
}

func TestListMomentMovedFolderRenamedBetweenListCalls(t *testing.T) {
	top := fableRepo(t, map[string]string{
		"dir1/x.go": "package d\n\nvar X = 1\n",
		"dir1/y.go": "package d\n\nvar Y = 2\n",
		"keep.go":   "package keep\n",
	})
	arm, done := fableGitBetween(t, top, `[ "$sub" = diff ]`, `[ "$sub" = ls-files ] && [ $others = 1 ]`, 2, `mv dir1 dir2`)
	listMomentMoved(t, top, arm, done, func(old, new map[string]bool) string {
		for _, p := range []string{"dir1/x.go", "dir1/y.go"} {
			if !old[p] {
				return "shows " + p + " as unchanged though it is gone"
			}
		}
		return ""
	})
}

func TestListMomentMovedFileRenamedBetweenListCalls(t *testing.T) {
	top := fableRepo(t, map[string]string{
		"a.go":    "package a\n\nvar A = 1\n",
		"keep.go": "package keep\n",
	})
	need := 2
	if runtime.GOOS == "darwin" {
		need = 3
	}
	arm, done := fableGitBetween(t, top, `[ "$sub" = ls-files ] && [ $others = 1 ] && [ $ignored = 0 ]`, `[ "$sub" = diff ]`, need, `mv a.go b.go`)
	listMomentMoved(t, top, arm, done, func(old, new map[string]bool) string {
		if !new["b.go"] {
			return "shows nothing of b.go"
		}
		return ""
	})
}

func TestListMomentMovedNewFileThenRemovalBetweenListCalls(t *testing.T) {
	top := fableRepo(t, map[string]string{
		"a.go":    "package a\n\nvar A = 1\n",
		"keep.go": "package keep\n",
	})
	need := 2
	if runtime.GOOS == "darwin" {
		need = 3
	}
	arm, done := fableGitBetween(t, top, `[ "$sub" = ls-files ] && [ $others = 1 ] && [ $ignored = 0 ]`, `[ "$sub" = diff ]`, need,
		`printf 'package n\n' > new.go && rm a.go`)
	listMomentMoved(t, top, arm, done, func(old, new map[string]bool) string {
		if !new["new.go"] {
			return "shows nothing of new.go"
		}
		return ""
	})
}

func TestListMomentMovedEditThenRemovalBetweenDiffHalves(t *testing.T) {
	top := fableRepo(t, map[string]string{
		"lib.go":  "package lib\n\nvar L = 1\n",
		"z.go":    "package z\n",
		"keep.go": "package keep\n",
	})
	arm, done := fableGitBetween(t, top, `[ "$sub" = diff ] && [ $onlyD = 0 ]`, `[ "$sub" = diff ] && [ $onlyD = 1 ]`, 1,
		`printf 'var M = 2\n' >> lib.go && rm z.go`)
	listMomentMoved(t, top, arm, done, func(old, new map[string]bool) string {
		if !new["lib.go"] {
			return "shows nothing of lib.go"
		}
		return ""
	})
}
