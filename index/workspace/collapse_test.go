package workspace

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// gitRepo makes a real repository in a temp dir, with HOME and
// XDG_CONFIG_HOME at temp dirs (no user configuration), and returns its
// realpath.
func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q")
	return dir
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := testgit.Command(dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func put(t *testing.T, p, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// many writes n small files in dir, spread over sub-folders of 500.
func many(t *testing.T, dir string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		put(t, filepath.Join(dir, fmt.Sprintf("d%d", i/500), fmt.Sprintf("f%d.txt", i)), "x\n")
	}
}

// oldIndex dates git's index back, so its stat is no longer racy and a
// refresh may keep the tracked list it had.
func oldIndex(t *testing.T, dir string) {
	t.Helper()
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(filepath.Join(dir, ".git", "index"), old, old); err != nil {
		t.Fatal(err)
	}
}

func refreshed(t *testing.T, w *Workspace) *Snapshot {
	t.Helper()
	s, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func openWS(t *testing.T, dir string) *Workspace {
	t.Helper()
	w, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// touches records every walk call below (or at) the slash path under.
func touches(t *testing.T, under ...string) *[]string {
	var mu sync.Mutex
	var got []string
	testTouch = func(op, rel string) {
		for _, u := range under {
			if rel == u || strings.HasPrefix(rel, u+"/") {
				mu.Lock()
				got = append(got, op+" "+rel)
				mu.Unlock()
			}
		}
	}
	t.Cleanup(func() { testTouch = nil })
	return &got
}

func countUnder(s *Snapshot, dir string) int {
	n := 0
	for p := range s.Files {
		if strings.HasPrefix(p, dir+"/") {
			n++
		}
	}
	return n
}

// Promise 1: a folder git ignores costs nothing: no listing, open or stat
// at or below it, whichever source ignores it (a .gitignore, info/exclude,
// core.excludesFile), even with a negation that git cannot honour below
// an excluded folder, and even when the rest of the tree has a folder
// over CollapseOver (git is then asked).
func TestZZIgnoredFolderCostsNothing(t *testing.T) {
	for _, src := range []string{"gitignore", "negated", "info/exclude", "excludesFile", "case"} {
		t.Run(src, func(t *testing.T) {
			dir := gitRepo(t)
			name := "dist"
			switch src {
			case "gitignore":
				put(t, filepath.Join(dir, ".gitignore"), "dist/\n")
			case "negated": // git: "It is not possible to re-include a file if a parent directory of that file is excluded."
				put(t, filepath.Join(dir, ".gitignore"), "dist/\n!dist/keep.go\n!dist/sub/\n")
			case "info/exclude":
				put(t, filepath.Join(dir, ".git", "info", "exclude"), "/dist\n")
			case "excludesFile":
				x := filepath.Join(t.TempDir(), "ignore")
				put(t, x, "dist\n")
				git(t, dir, "config", "core.excludesFile", x)
			case "case": // core.ignorecase (set by git init on a case-insensitive disk): DIST/ matches dist/
				git(t, dir, "config", "core.ignorecase", "true")
				put(t, filepath.Join(dir, ".gitignore"), "dist/\n")
				name = "DIST"
			}
			put(t, filepath.Join(dir, "a.go"), "package a\n")
			put(t, filepath.Join(dir, name, "keep.go"), "package d\n")
			many(t, filepath.Join(dir, name, "sub"), 500)
			many(t, filepath.Join(dir, "gen"), 2100) // makes the walk ask git
			git(t, dir, "add", "a.go")
			got := touches(t, name)
			s := refreshed(t, openWS(t, dir))
			if len(*got) != 0 {
				t.Fatalf("%d walk calls at or below the ignored %s, first %q", len(*got), name, (*got)[0])
			}
			if _, ok := s.Files["a.go"]; !ok || countUnder(s, name) != 0 || !s.Ignored(name+"/keep.go") {
				t.Fatalf("files %d under %s; a.go listed %v", countUnder(s, name), name, ok)
			}
			if len(s.Skipped.Collapsed) != 1 || s.Skipped.Collapsed[0].Dir != "gen" {
				t.Fatalf("Collapsed = %+v, want gen", s.Skipped.Collapsed)
			}
		})
	}
}

// Promise 2 at its edge: CollapseOver files is listed, one more is one
// entry; the Short line says so; nothing is asked of git below it.
func TestZZCollapseThreshold(t *testing.T) {
	for _, n := range []int{1999, CollapseOver, CollapseOver + 1} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			dir := gitRepo(t)
			put(t, filepath.Join(dir, "a.go"), "package a\n")
			git(t, dir, "add", "a.go")
			many(t, filepath.Join(dir, "gen"), n)
			w := openWS(t, dir)
			s := refreshed(t, w)
			collapsed := n > CollapseOver
			if got := len(s.Skipped.Collapsed) == 1; got != collapsed {
				t.Fatalf("%d files: collapsed %v, want %v (%+v)", n, got, collapsed, s.Skipped.Collapsed)
			}
			want := n
			if collapsed {
				want = 0
				if f := s.Skipped.Collapsed[0]; f.Dir != "gen" || f.Files != n || f.Tracked != 0 {
					t.Fatalf("Collapsed = %+v", f)
				}
				if want := fmt.Sprintf("untracked gen/ (%d files) not listed or searched until opened", n); !strings.Contains(s.Skipped.Short(), want) {
					t.Fatalf("Short = %q", s.Skipped.Short())
				}
			} else if s.Skipped.Short() != "" || w.col.git != nil {
				t.Fatalf("not over: Short %q, git asked %v", s.Skipped.Short(), w.col.git != nil)
			}
			if got := countUnder(s, "gen"); got != want {
				t.Fatalf("listed under gen: %d, want %d", got, want)
			}
		})
	}
}

// Promise 3: tracked files are listed inside a collapsed folder, at any
// depth, spelled as the disk lists them or as the index does (a case-
// insensitive disk), non-ASCII too; a folder of mostly tracked files is
// never collapsed; a nested untracked folder collapses, its tracked
// parent does not.
func TestZZTrackedListedInCollapsed(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "gen", "keep.txt"), "keep\n")
	put(t, filepath.Join(dir, "gen", "deep", "er", "ünï.txt"), "u\n")
	put(t, filepath.Join(dir, "gen", "Case.txt"), "c\n")
	put(t, filepath.Join(dir, "src", "a.go"), "package a\n")
	for i := 0; i < 2500; i++ { // a mostly tracked folder with many untracked files: not collapsed
		put(t, filepath.Join(dir, "lib", fmt.Sprintf("t%d.go", i)), "package lib\n")
	}
	git(t, dir, "add", ".")
	many(t, filepath.Join(dir, "gen"), 2500)
	many(t, filepath.Join(dir, "src", "out"), 2100)
	many(t, filepath.Join(dir, "lib", "new"), 2100)
	caseFold := false
	if err := os.Rename(filepath.Join(dir, "gen", "Case.txt"), filepath.Join(dir, "gen", "case.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "gen", "CASE.TXT")); err == nil {
		caseFold = true
	}
	w := openWS(t, dir)
	first := refreshed(t, w) // reads everything once, then drops the collapsed files
	got := touches(t, "gen", "src/out", "lib/new")
	s := refreshed(t, w) // git's list known first: collapsed files are never stat'ed
	if !maps.Equal(first.Files, s.Files) || !slices.Equal(first.Skipped.Collapsed, s.Skipped.Collapsed) {
		t.Fatalf("second refresh differs: %d files, %+v; first %d, %+v", len(s.Files), s.Skipped.Collapsed, len(first.Files), first.Skipped.Collapsed)
	}
	for _, c := range *got {
		if op, p, _ := strings.Cut(c, " "); op == "stat" && !strings.HasPrefix(p, "gen/keep") && !strings.HasPrefix(p, "gen/deep/") && !strings.HasPrefix(p, "gen/case") {
			t.Fatalf("second refresh stat'ed an untracked file of a collapsed folder: %s", p)
		}
	}
	var dirs []string
	for _, f := range s.Skipped.Collapsed {
		dirs = append(dirs, f.Dir)
	}
	if !slices.Equal(dirs, []string{"gen", "lib/new", "src/out"}) {
		t.Fatalf("collapsed %v, want gen, lib/new, src/out", dirs)
	}
	for _, p := range []string{"gen/keep.txt", "gen/deep/er/ünï.txt", "src/a.go", "lib/t0.go", "lib/t2499.go"} {
		if _, ok := s.Files[p]; !ok {
			t.Errorf("tracked %s not listed", p)
		}
	}
	if caseFold {
		if _, ok := s.Files["gen/case.txt"]; !ok {
			t.Errorf("tracked gen/Case.txt, on disk gen/case.txt, not listed")
		}
	}
	if n := countUnder(s, "gen"); n != 2+boolInt(caseFold) {
		t.Errorf("listed under gen: %d", n)
	}
	if n := countUnder(s, "src/out") + countUnder(s, "lib/new"); n != 0 {
		t.Errorf("listed under src/out and lib/new: %d", n)
	}
	// on a disk that keeps case, case.txt is untracked (gen/Case.txt is missing)
	if f := s.Skipped.Collapsed[0]; f.Tracked != 2+boolInt(caseFold) || f.Files != 2500+boolInt(!caseFold) {
		t.Errorf("gen: %+v", f)
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Opening a collapsed folder lists it from the next refresh on, and
// keeps it open while it stays over; once it shrinks to CollapseOver or
// below the choice is spent, and growing again collapses it again. The
// tracked list is asked of git once while the index is unchanged.
func TestZZOpenCollapsedAndThreshold(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a.go"), "package a\n")
	git(t, dir, "add", "a.go")
	oldIndex(t, dir)
	many(t, filepath.Join(dir, "gen"), 1500)
	w := openWS(t, dir)
	if s := refreshed(t, w); len(s.Skipped.Collapsed) != 0 || countUnder(s, "gen") != 1500 {
		t.Fatalf("1500: %+v %d", s.Skipped.Collapsed, countUnder(s, "gen"))
	}
	if w.OpenCollapsed("gen") {
		t.Fatal("opened a folder that is not collapsed")
	}
	for i := 1500; i < 2600; i++ {
		put(t, filepath.Join(dir, "gen", "e", fmt.Sprintf("g%d.txt", i)), "x\n")
	}
	s := refreshed(t, w)
	if len(s.Skipped.Collapsed) != 1 || countUnder(s, "gen") != 0 {
		t.Fatalf("2600: %+v %d", s.Skipped.Collapsed, countUnder(s, "gen"))
	}
	tracked := w.col.tracked
	if !w.OpenCollapsed("gen") {
		t.Fatal("OpenCollapsed(gen) = false")
	}
	for range 2 {
		s = refreshed(t, w)
		if len(s.Skipped.Collapsed) != 0 || countUnder(s, "gen") != 2600 || s.Skipped.Short() != "" {
			t.Fatalf("opened: %+v %d %q", s.Skipped.Collapsed, countUnder(s, "gen"), s.Skipped.Short())
		}
	}
	if fmt.Sprintf("%p", w.col.tracked) != fmt.Sprintf("%p", tracked) {
		t.Error("git asked again with the index unchanged")
	}
	if err := os.RemoveAll(filepath.Join(dir, "gen", "e")); err != nil {
		t.Fatal(err)
	}
	if s = refreshed(t, w); countUnder(s, "gen") != 1500 || len(w.col.opened) != 0 {
		t.Fatalf("shrunk: %d listed, opened %v", countUnder(s, "gen"), w.col.opened)
	}
	many(t, filepath.Join(dir, "gen", "e"), 1000)
	if s = refreshed(t, w); len(s.Skipped.Collapsed) != 1 || countUnder(s, "gen") != 0 {
		t.Fatalf("grown again: %+v %d", s.Skipped.Collapsed, countUnder(s, "gen"))
	}
}

// A symlinked folder is not followed (as before); a folder removed
// between the listing and the reads is gone, not an error; old snapshots
// stay whole while refreshes open and collapse folders.
func TestZZCollapseEvents(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a.go"), "package a\n")
	git(t, dir, "add", "a.go")
	many(t, filepath.Join(dir, "gen"), 2100)
	many(t, filepath.Join(dir, "tmp"), 600)
	if err := os.Symlink(filepath.Join(dir, "gen"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	w := openWS(t, dir)
	var once sync.Once
	testTouch = func(op, rel string) {
		if op == "stat" {
			once.Do(func() { os.RemoveAll(filepath.Join(dir, "tmp")) })
		}
	}
	s := refreshed(t, w)
	testTouch = nil
	if !slices.Contains(s.Skipped.Symlinks, "link") || countUnder(s, "link") != 0 || countUnder(s, "tmp") != 0 {
		t.Fatalf("symlinks %v, under link %d, under tmp %d", s.Skipped.Symlinks, countUnder(s, "link"), countUnder(s, "tmp"))
	}
	old := s
	n := len(old.Files)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 4; i++ {
			w.OpenCollapsed("gen")
			refreshed(t, w)
		}
	}()
	for {
		select {
		case <-done:
			if len(old.Files) != n || len(old.Skipped.Collapsed) != 1 {
				t.Fatalf("old snapshot changed: %d files, %+v", len(old.Files), old.Skipped.Collapsed)
			}
			return
		default:
			_ = old.Paths()
		}
	}
}
