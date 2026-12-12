package workspace

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// Reviewer (walks obey ignore rules). Promise 3: a tracked file is
// always listed, even inside a collapsed folder. On macOS git init sets
// core.precomposeunicode, so a name created in NFD on disk (as unzip,
// rsync from HFS+ or a Linux tool may write it) is stored in NFC in the
// index, while APFS keeps the NFD bytes ReadDir returns. git calls the
// file tracked; the walk must list it.
func TestZZRevNFDTrackedInCollapsed(t *testing.T) {
	dir := gitRepo(t)
	nfd := "über.txt" // ü as u + combining diaeresis
	put(t, filepath.Join(dir, "gen", "deep", nfd), "tracked\n")
	put(t, filepath.Join(dir, "a.go"), "package a\n")
	git(t, dir, "add", ".")
	out, _ := testgit.Command(dir, "ls-files", "-z", "gen").Output()
	st, _ := testgit.Command(dir, "status", "--porcelain", "--untracked-files=all", "gen/deep").Output()
	t.Logf("index holds %q (precompose: %s); git status of gen/deep: %q", out, gitConfig(dir, "core.precomposeunicode"), st)
	ents, _ := os.ReadDir(filepath.Join(dir, "gen", "deep"))
	if len(ents) != 1 || ents[0].Name() != nfd {
		t.Skip("disk does not keep the NFD spelling")
	}
	many(t, filepath.Join(dir, "gen"), 2100)
	w := openWS(t, dir)
	for i := range 2 { // the first refresh drops, the second never reads
		s := refreshed(t, w)
		if len(s.Skipped.Collapsed) != 1 {
			t.Fatalf("refresh %d: Collapsed %+v", i, s.Skipped.Collapsed)
		}
		_, a := s.Files["gen/deep/"+nfd]
		_, b := s.Files["gen/deep/über.txt"]
		if !a && !b {
			t.Errorf("refresh %d: tracked gen/deep/über.txt (NFD on disk, NFC in the index) not listed; %d files under gen, Collapsed %+v", i, countUnder(s, "gen"), s.Skipped.Collapsed)
		}
	}
}

func gitConfig(dir, key string) string {
	out, _ := testgit.Command(dir, "config", key).Output()
	return strings.TrimSpace(string(out))
}

// Promise 2's second rule at its edge: more untracked than tracked
// collapses; as many untracked as tracked does not.
func TestZZRevMoreUntrackedThanTracked(t *testing.T) {
	for _, c := range []struct {
		tracked  int
		collapse bool
	}{{CollapseOver + 1, false}, {CollapseOver, true}} {
		t.Run(fmt.Sprint(c.tracked), func(t *testing.T) {
			dir := gitRepo(t)
			for i := 0; i < c.tracked; i++ {
				put(t, filepath.Join(dir, "gen", "t", fmt.Sprintf("t%d.txt", i)), "t\n")
			}
			git(t, dir, "add", ".")
			many(t, filepath.Join(dir, "gen", "u"), CollapseOver+1)
			w := openWS(t, dir)
			for i := range 2 {
				s := refreshed(t, w)
				var dirs []string
				for _, f := range s.Skipped.Collapsed {
					dirs = append(dirs, f.Dir)
				}
				// gen/u alone is over (2001 untracked, 0 tracked): it collapses
				// either way; gen must then not count its files again.
				if len(dirs) != 1 || dirs[0] != "gen/u" {
					t.Fatalf("refresh %d: collapsed %v, want [gen/u]", i, dirs)
				}
				if n := countUnder(s, "gen/t"); n != c.tracked {
					t.Fatalf("refresh %d: tracked listed %d of %d", i, n, c.tracked)
				}
			}
		})
	}
	// The rule on one folder: 2001 untracked beside N tracked in the same folder.
	for _, c := range []struct {
		tracked  int
		collapse bool
	}{{CollapseOver + 1, false}, {CollapseOver, true}} {
		t.Run(fmt.Sprint("flat", c.tracked), func(t *testing.T) {
			dir := gitRepo(t)
			for i := 0; i < c.tracked; i++ {
				put(t, filepath.Join(dir, "gen", fmt.Sprintf("t%d.txt", i)), "t\n")
			}
			git(t, dir, "add", ".")
			for i := 0; i <= CollapseOver; i++ {
				put(t, filepath.Join(dir, "gen", fmt.Sprintf("u%d.txt", i)), "u\n")
			}
			w := openWS(t, dir)
			for i := range 2 {
				s := refreshed(t, w)
				if got := len(s.Skipped.Collapsed) == 1; got != c.collapse {
					t.Fatalf("refresh %d: %d tracked, 2001 untracked: collapsed %v, want %v", i, c.tracked, s.Skipped.Collapsed, c.collapse)
				}
				want := c.tracked
				if !c.collapse {
					want += CollapseOver + 1
				}
				if n := countUnder(s, "gen"); n != want {
					t.Fatalf("refresh %d: listed %d, want %d", i, n, want)
				}
			}
		})
	}
}

// Promise 3 in a linked worktree: its index is .git/worktrees/<name>/index.
// A file git add'ed there inside a collapsed folder is listed at the next
// refresh, and the index changing while a refresh walks is seen by the one
// after.
func TestZZRevLinkedWorktreeIndexChanges(t *testing.T) {
	main := gitRepo(t)
	put(t, filepath.Join(main, "a.go"), "package a\n")
	git(t, main, "add", ".")
	git(t, main, "commit", "-q", "-m", "a")
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	dir = filepath.Join(dir, "wt")
	git(t, main, "worktree", "add", "-q", "-b", "x", dir)
	many(t, filepath.Join(dir, "gen"), 2100)
	w := openWS(t, dir)
	refreshed(t, w)
	s := refreshed(t, w)
	if len(s.Skipped.Collapsed) != 1 || countUnder(s, "gen") != 0 {
		t.Fatalf("Collapsed %+v, %d under gen", s.Skipped.Collapsed, countUnder(s, "gen"))
	}
	idx := filepath.Join(main, ".git", "worktrees", "wt", "index")
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(idx, old, old); err != nil {
		t.Fatal(err)
	}
	refreshed(t, w) // tracked list kept (index not racy)
	git(t, dir, "add", "gen/d0/f0.txt")
	if err := os.Chtimes(idx, old.Add(time.Second), old.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if s = refreshed(t, w); !has(s, "gen/d0/f0.txt") {
		t.Errorf("git add'ed gen/d0/f0.txt in the linked worktree: not listed (%d under gen)", countUnder(s, "gen"))
	}
	// The index changes while a refresh walks.
	added := false
	testTouch = func(op, rel string) {
		if op == "readdir" && rel == "gen" && !added {
			added = true
			git(t, dir, "add", "gen/d1/f600.txt")
			os.Chtimes(idx, old.Add(2*time.Second), old.Add(2*time.Second))
		}
	}
	refreshed(t, w)
	testTouch = nil
	if !added {
		t.Fatal("hook did not run")
	}
	if s = refreshed(t, w); !has(s, "gen/d1/f600.txt") || !has(s, "gen/d0/f0.txt") {
		t.Errorf("added during a refresh: f600 %v, f0 %v", has(s, "gen/d1/f600.txt"), has(s, "gen/d0/f0.txt"))
	}
}

func has(s *Snapshot, p string) bool { _, ok := s.Files[p]; return ok }

// Promise 3 when git is slow: nothing collapses and one line says why;
// and a refresh does not wait on the same slow git again at once (the
// lookups refresh at each query, under the index's lock: cmd-click and
// go-to-file wait behind it). gitlist.New's failure backs off for
// gitRetry; a Tracked call that timed out must too.
func TestZZRevSlowGitBacksOff(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a.go"), "package a\n")
	git(t, dir, "add", "a.go")
	many(t, filepath.Join(dir, "gen"), 2100)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	bin := t.TempDir()
	put(t, filepath.Join(bin, "git"), "#!/bin/sh\nfor a; do [ \"$a\" = ls-files ] && exec sleep 15; done\nexec "+real+" \"$@\"\n")
	os.Chmod(filepath.Join(bin, "git"), 0o755)
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	w := openWS(t, dir)
	for i := range 2 {
		start := time.Now()
		s := refreshed(t, w)
		took := time.Since(start)
		t.Logf("refresh %d: %v, Collapsed %d, note %q", i, took.Round(time.Millisecond), len(s.Skipped.Collapsed), s.Skipped.CollapseNote)
		if len(s.Skipped.Collapsed) != 0 || countUnder(s, "gen") != 2100 {
			t.Fatalf("refresh %d: git hung, yet Collapsed %+v, %d listed", i, s.Skipped.Collapsed, countUnder(s, "gen"))
		}
		if s.Skipped.CollapseNote == "" {
			t.Errorf("refresh %d: no line says why nothing collapsed", i)
		}
		if i == 1 && took > 3*time.Second {
			t.Errorf("refresh %d waited %v again on a git that just timed out (gitRetry %v)", i, took.Round(time.Millisecond), gitRetry)
		}
	}
}

// Promise 1 for the ignore sources not in the builder's list: a nested
// .gitignore, the default global file ($XDG_CONFIG_HOME/git/ignore, no
// core.excludesFile), a "**/" pattern, and a folder ignored inside a
// collapsed folder.
func TestZZRevIgnoredMoreSources(t *testing.T) {
	for _, src := range []string{"nested", "xdg", "doublestar", "inCollapsed"} {
		t.Run(src, func(t *testing.T) {
			dir := gitRepo(t)
			ign := "pkg/dist"
			switch src {
			case "nested":
				put(t, filepath.Join(dir, "pkg", ".gitignore"), "/dist/\n")
			case "xdg":
				put(t, filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "git", "ignore"), "dist/\n")
			case "doublestar":
				put(t, filepath.Join(dir, ".gitignore"), "**/dist\n")
			case "inCollapsed":
				ign = "gen/dist"
				put(t, filepath.Join(dir, "gen", ".gitignore"), "dist/\n")
			}
			put(t, filepath.Join(dir, "a.go"), "package a\n")
			put(t, filepath.Join(dir, "pkg", "p.go"), "package p\n")
			git(t, dir, "add", ".")
			many(t, filepath.Join(dir, ign), 600)
			many(t, filepath.Join(dir, "gen"), 2100)
			if out, _ := testgit.Command(dir, "check-ignore", "-q", ign+"/d0/f0.txt").CombinedOutput(); len(out) != 0 {
				t.Logf("check-ignore: %s", out)
			}
			if err := testgit.Command(dir, "check-ignore", "-q", ign+"/d0/f0.txt").Run(); err != nil {
				t.Fatalf("git does not ignore %s: %v", ign, err)
			}
			w := openWS(t, dir)
			for i := range 2 {
				got := touches(t, ign)
				s := refreshed(t, w)
				if len(*got) != 0 {
					t.Fatalf("refresh %d: %d walk calls at or below the ignored %s, first %q", i, len(*got), ign, (*got)[0])
				}
				if countUnder(s, ign) != 0 || !has(s, "a.go") {
					t.Fatalf("refresh %d: %d listed under %s", i, countUnder(s, ign), ign)
				}
			}
		})
	}
}

// Nested untracked folders: the deepest over CollapseOver collapses; the
// parent collapses too when its own untracked files are over. Opening the
// child alone lists the child and keeps the parent collapsed; opening the
// parent leaves the child its own row.
func TestZZRevNestedOpen(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a.go"), "package a\n")
	git(t, dir, "add", ".")
	many(t, filepath.Join(dir, "gen"), 2100)          // gen/d0..d4
	many(t, filepath.Join(dir, "gen", "inner"), 2100) // gen/inner/d0..d4
	w := openWS(t, dir)
	refreshed(t, w)
	s := refreshed(t, w)
	if len(s.Skipped.Collapsed) != 2 || s.Skipped.Collapsed[0].Dir != "gen" || s.Skipped.Collapsed[1].Dir != "gen/inner" ||
		s.Skipped.Collapsed[0].Files != 2100 || s.Skipped.Collapsed[1].Files != 2100 {
		t.Fatalf("Collapsed %+v", s.Skipped.Collapsed)
	}
	if !w.OpenCollapsed("gen/inner") {
		t.Fatal("OpenCollapsed(gen/inner) false")
	}
	s = refreshed(t, w)
	if countUnder(s, "gen/inner") != 2100 || countUnder(s, "gen") != 2100 || len(s.Skipped.Collapsed) != 1 {
		t.Fatalf("inner opened: %d under gen/inner, %d under gen, %+v", countUnder(s, "gen/inner"), countUnder(s, "gen"), s.Skipped.Collapsed)
	}
	if !w.OpenCollapsed("gen") {
		t.Fatal("OpenCollapsed(gen) false")
	}
	s = refreshed(t, w)
	if countUnder(s, "gen") != 4200 || len(s.Skipped.Collapsed) != 0 {
		t.Fatalf("both opened: %d under gen, %+v", countUnder(s, "gen"), s.Skipped.Collapsed)
	}
	// Still open after more refreshes.
	s = refreshed(t, w)
	if countUnder(s, "gen") != 4200 {
		t.Fatalf("after refresh: %d under gen", countUnder(s, "gen"))
	}
}
