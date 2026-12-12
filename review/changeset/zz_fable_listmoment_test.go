package changeset_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitguard"
	"github.com/somefunprojects/kaagaz/review/gitsource"
)

// Reviewer (Fable), 2026-12-12, on "a clean load never hides a change".
//
// Git's list is not one look at the tree: it is several git processes run
// side by side (review/gitlist: two `git diff` halves, changes and
// deletions, and two `git ls-files --others`), each of which looks at its
// own moment. The load lists again only when a file it READ carries a time
// at or after the list began (gitTree: `late`). A change that falls between
// two of the list's calls and leaves no such time on a file the load reads
// is never looked for: the load ends clean on rows that no one moment of
// the tree held.
//
// Three such changes, each made for real between two of the list's own
// calls (a wrapper around git, first on PATH, holds one call back until the
// other has ended, makes the change, and lets it go; every git call is
// still git's own):
//
//   - a folder renamed after the diff looked and before ls-files did: its
//     files keep their times (only the folder's own change), so the load
//     shows the new folder added and the old one, gone from disk, unchanged;
//   - a file renamed after ls-files looked and before the diff did: the
//     load shows the old name deleted and nothing of the new one, which is
//     on disk (a deleted row is not read: it has no time at all);
//   - a file edited and then another removed, after the diff's changes half
//     looked and before its deletions half did: the load shows the removal
//     alone, though the edit came first.
//
// The promise holds if the load is torn (changed during scan), or lists
// again and shows what is on disk. It must not end clean on these rows.

// fableGitBetween puts a wrapper named git first on PATH. While armed, the
// calls matching first run to their end; the calls matching second wait for
// need of them to have ended, then change (a shell line, run once in the
// repository) is run, then they go. first and second are sh tests over
// $sub (the subcommand), $others, $ignored, $onlyD (--diff-filter=D).
// It returns arm, and done which reports whether the change was made
// between the calls.
func fableGitBetween(t *testing.T, repo, first, second string, need int, change string) (arm func(), done func() bool) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the wrapper is a shell script")
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	state := t.TempDir()
	bin := t.TempDir()
	script := `#!/bin/sh
real='` + real + `'
state='` + state + `'
if [ ! -e "$state/armed" ]; then exec "$real" "$@"; fi
sub=''; skip=0; others=0; ignored=0; onlyD=0
for a in "$@"; do
  if [ $skip = 1 ]; then skip=0; continue; fi
  case "$a" in
    -c|-C) [ -z "$sub" ] && skip=1;;
    --others) others=1;;
    --ignored) ignored=1;;
    --diff-filter=D) onlyD=1;;
    -*) ;;
    *) [ -z "$sub" ] && sub="$a";;
  esac
done
if ` + first + `; then
  "$real" "$@"; rc=$?
  : > "$state/first.$$"
  exit $rc
fi
if ` + second + `; then
  n=0
  while [ "$(ls "$state" | grep -c '^first\.')" -lt ` + fmt.Sprint(need) + ` ]; do
    n=$((n+1))
    if [ $n -gt 2000 ]; then : > "$state/timeout"; break; fi
    sleep 0.01
  done
  if mkdir "$state/lock" 2>/dev/null; then
    if [ ! -e "$state/timeout" ]; then
      ( cd '` + repo + `' && ` + change + ` ) && : > "$state/changed"
    fi
    rm -f "$state/armed"
    : > "$state/released"
  else
    n=0
    while [ ! -e "$state/released" ] && [ $n -lt 2000 ]; do n=$((n+1)); sleep 0.01; done
  fi
fi
exec "$real" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	arm = func() {
		if err := os.WriteFile(filepath.Join(state, "armed"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	done = func() bool {
		_, err := os.Stat(filepath.Join(state, "changed"))
		return err == nil
	}
	return arm, done
}

// fableRepo makes a repository holding files (path: content), committed.
func fableRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	needGit(t)
	top := filepath.Join(t.TempDir(), "top")
	if err := os.MkdirAll(top, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, top, "init", "-q", "-b", "main", ".")
	git(t, top, "config", "gc.auto", "0")
	for p, s := range files {
		full := filepath.Join(top, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(t, top, "add", "-A")
	git(t, top, "commit", "-q", "-m", "base")
	// every file's times are before any list begins (the load's racy-time
	// rule is not what is under test; on a disk with whole-second stamps
	// the load lists again by that rule, and these tests pass)
	time.Sleep(100 * time.Millisecond)
	return top
}

func fableLoad(t *testing.T, top string) *changeset.ChangeSet {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cs, err := changeset.Load(ctx, top, "HEAD", "", changeset.Options{Git: gitsource.Git, BaseBlobs: gitguard.Blobs})
	if err != nil {
		t.Fatalf("load: %v", err) // an error is not a clean load, but none is expected here
	}
	return cs
}

// fableRows is what a load shows: "old -> new" of each file.
func fableRows(cs *changeset.ChangeSet) (rows []string, old, new map[string]bool) {
	old, new = map[string]bool{}, map[string]bool{}
	for _, fc := range cs.Files {
		rows = append(rows, fmt.Sprintf("%v %q -> %q", fc.Status, fc.OldPath, fc.NewPath))
		// a row with both names the same is a change in place; with one
		// name, or two that differ, the old name is gone and the new one new
		if fc.OldPath != fc.NewPath {
			if fc.OldPath != "" {
				old[fc.OldPath] = true
			}
		}
		if fc.NewPath != "" {
			new[fc.NewPath] = true
		}
	}
	return rows, old, new
}

func fableCheck(t *testing.T, top string, arm func(), done func() bool, want func(old, new map[string]bool) string) {
	t.Helper()
	arm()
	cs := fableLoad(t, top)
	if !done() {
		t.Fatal("the test's wrapper did not make its change between the list's calls: nothing was tested")
	}
	rows, old, new := fableRows(cs)
	// the same tree, loaded again with nothing changing under it, is what a
	// load that saw the change shows: the test asks nothing a load cannot do
	again := fableLoad(t, top)
	againRows, aOld, aNew := fableRows(again)
	if again.Torn {
		t.Fatalf("the second load, of a tree at rest, is torn: %v", againRows)
	}
	if miss := want(aOld, aNew); miss != "" {
		t.Fatalf("the test is wrong: a load of the tree at rest does not show it either (%s): %v", miss, againRows)
	}
	if cs.Torn {
		return // it said changed during scan: the promise holds
	}
	if miss := want(old, new); miss != "" {
		t.Errorf("the load ended clean (no changed during scan, no error) and %s.\nIt shows:\n  %s\nA load of the same tree a moment later shows:\n  %s",
			miss, strings.Join(rows, "\n  "), strings.Join(againRows, "\n  "))
	}
}

// A folder of tracked files renamed between the diff and ls-files.
func TestZZFableFolderRenamedBetweenListCalls(t *testing.T) {
	top := fableRepo(t, map[string]string{
		"dir1/x.go": "package d\n\nvar X = 1\n",
		"dir1/y.go": "package d\n\nvar Y = 2\n",
		"keep.go":   "package keep\n",
	})
	arm, done := fableGitBetween(t, top, `[ "$sub" = diff ]`, `[ "$sub" = ls-files ] && [ $others = 1 ]`, 2, `mv dir1 dir2`)
	fableCheck(t, top, arm, done, func(old, new map[string]bool) string {
		for _, p := range []string{"dir1/x.go", "dir1/y.go"} {
			if !old[p] {
				return "shows " + p + " as unchanged: it is gone from disk (its folder was renamed dir2 while git listed; dir2's files are shown added)"
			}
		}
		return ""
	})
}

// A tracked file renamed between ls-files and the diff: shown as deleted,
// its new name not shown at all.
func TestZZFableFileRenamedBetweenListCalls(t *testing.T) {
	top := fableRepo(t, map[string]string{
		"a.go":    "package a\n\nvar A = 1\n",
		"keep.go": "package keep\n",
	})
	need := 2 // ls-files folders, ls-files untracked
	if runtime.GOOS == "darwin" {
		need = 3 // and the case-kept listing
	}
	arm, done := fableGitBetween(t, top, `[ "$sub" = ls-files ] && [ $others = 1 ] && [ $ignored = 0 ]`, `[ "$sub" = diff ]`, need, `mv a.go b.go`)
	fableCheck(t, top, arm, done, func(old, new map[string]bool) string {
		if !new["b.go"] {
			return "shows nothing of b.go: the file is on disk, untracked (a.go was renamed to it while git listed; the load shows a.go deleted and no more)"
		}
		return ""
	})
}

// The same gap without a rename: a new file written, then a tracked one
// removed. No moment had the removal without the new file.
func TestZZFableNewFileThenRemovalBetweenListCalls(t *testing.T) {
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
	fableCheck(t, top, arm, done, func(old, new map[string]bool) string {
		if !new["new.go"] {
			return "shows nothing of new.go, written before a.go was removed: it shows the removal alone, which no moment of the tree held"
		}
		return ""
	})
}

// A tracked file edited, then another removed, between the two halves of
// git's diff (changes first, deletions after).
func TestZZFableEditThenRemovalBetweenDiffHalves(t *testing.T) {
	top := fableRepo(t, map[string]string{
		"lib.go":  "package lib\n\nvar L = 1\n",
		"z.go":    "package z\n",
		"keep.go": "package keep\n",
	})
	arm, done := fableGitBetween(t, top, `[ "$sub" = diff ] && [ $onlyD = 0 ]`, `[ "$sub" = diff ] && [ $onlyD = 1 ]`, 1,
		`printf 'var M = 2\n' >> lib.go && rm z.go`)
	fableCheck(t, top, arm, done, func(old, new map[string]bool) string {
		if !new["lib.go"] {
			return "shows nothing of lib.go, edited before z.go was removed: it shows the removal alone, which no moment of the tree held"
		}
		return ""
	})
}
