package workspace

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestZZHydCollapseEdges(t *testing.T) {
	t.Run("2000_untracked_not_collapsed", func(t *testing.T) {
		dir := gitRepo(t)
		put(t, filepath.Join(dir, "a.go"), "package a\n")
		git(t, dir, "add", "a.go")
		many(t, filepath.Join(dir, "gen"), 2000)
		s := refreshed(t, openWS(t, dir))
		if len(s.Skipped.Collapsed) != 0 || countUnder(s, "gen") != 2000 {
			t.Fatalf("2000 untracked: collapsed=%+v, count=%d", s.Skipped.Collapsed, countUnder(s, "gen"))
		}
	})

	t.Run("2001_untracked_collapsed", func(t *testing.T) {
		dir := gitRepo(t)
		put(t, filepath.Join(dir, "a.go"), "package a\n")
		git(t, dir, "add", "a.go")
		many(t, filepath.Join(dir, "gen"), 2001)
		s := refreshed(t, openWS(t, dir))
		if len(s.Skipped.Collapsed) != 1 || s.Skipped.Collapsed[0].Dir != "gen" || s.Skipped.Collapsed[0].Files != 2001 || countUnder(s, "gen") != 0 {
			t.Fatalf("2001 untracked: collapsed=%+v, count=%d", s.Skipped.Collapsed, countUnder(s, "gen"))
		}
	})

	t.Run("2001_untracked_and_2001_tracked_not_collapsed", func(t *testing.T) {
		dir := gitRepo(t)
		for i := 0; i < 2001; i++ {
			put(t, filepath.Join(dir, "gen", fmt.Sprintf("td%d", i/500), fmt.Sprintf("t%d.txt", i)), "t\n")
		}
		git(t, dir, "add", "gen")
		many(t, filepath.Join(dir, "gen"), 2001)
		s := refreshed(t, openWS(t, dir))
		if len(s.Skipped.Collapsed) != 0 || countUnder(s, "gen") != 4002 {
			t.Fatalf("2001 vs 2001: collapsed=%+v, count=%d", s.Skipped.Collapsed, countUnder(s, "gen"))
		}
	})

	t.Run("2001_untracked_and_2000_tracked_collapsed", func(t *testing.T) {
		dir := gitRepo(t)
		for i := 0; i < 2000; i++ {
			put(t, filepath.Join(dir, "gen", fmt.Sprintf("td%d", i/500), fmt.Sprintf("t%d.txt", i)), "t\n")
		}
		git(t, dir, "add", "gen")
		many(t, filepath.Join(dir, "gen"), 2001)
		s := refreshed(t, openWS(t, dir))
		if len(s.Skipped.Collapsed) != 1 || s.Skipped.Collapsed[0].Dir != "gen" || countUnder(s, "gen") != 2000 {
			t.Fatalf("2001 vs 2000: collapsed=%+v, count=%d", s.Skipped.Collapsed, countUnder(s, "gen"))
		}
	})
}

func TestZZHydNestedCollapsed(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a.go"), "package a\n")
	git(t, dir, "add", "a.go")
	many(t, filepath.Join(dir, "outer"), 2001)
	many(t, filepath.Join(dir, "outer", "inner"), 2001)

	w := openWS(t, dir)
	s := refreshed(t, w)
	if len(s.Skipped.Collapsed) != 2 || s.Skipped.Collapsed[0].Dir != "outer" || s.Skipped.Collapsed[1].Dir != "outer/inner" {
		t.Fatalf("nested collapsed = %+v", s.Skipped.Collapsed)
	}
	if countUnder(s, "outer") != 0 {
		t.Fatalf("listed under outer = %d, want 0", countUnder(s, "outer"))
	}

	if !w.OpenCollapsed("outer") {
		t.Fatal("OpenCollapsed(outer) = false")
	}
	s = refreshed(t, w)
	if len(s.Skipped.Collapsed) != 1 || s.Skipped.Collapsed[0].Dir != "outer/inner" {
		t.Fatalf("after opening outer: collapsed = %+v", s.Skipped.Collapsed)
	}
	if countUnder(s, "outer") != 2001 || countUnder(s, "outer/inner") != 0 {
		t.Fatalf("after opening outer: outer=%d inner=%d", countUnder(s, "outer"), countUnder(s, "outer/inner"))
	}

	if !w.OpenCollapsed("outer/inner") {
		t.Fatal("OpenCollapsed(outer/inner) = false")
	}
	s = refreshed(t, w)
	if len(s.Skipped.Collapsed) != 0 || countUnder(s, "outer") != 4002 {
		t.Fatalf("after opening outer/inner: collapsed=%+v count=%d", s.Skipped.Collapsed, countUnder(s, "outer"))
	}
}

func TestZZHydTrackedOddNames(t *testing.T) {
	dir := gitRepo(t)
	names := []string{
		"with space.txt",
		"with\nnewline.txt",
		"ünïcödé.txt",
	}
	for _, n := range names {
		put(t, filepath.Join(dir, "gen", n), "tracked\n")
	}
	git(t, dir, "add", "gen")
	many(t, filepath.Join(dir, "gen"), 2001)

	s := refreshed(t, openWS(t, dir))
	if len(s.Skipped.Collapsed) != 1 || s.Skipped.Collapsed[0].Dir != "gen" {
		t.Fatalf("collapsed = %+v", s.Skipped.Collapsed)
	}
	for _, n := range names {
		p := "gen/" + n
		if _, ok := s.Files[p]; !ok {
			t.Errorf("tracked file %q missing from collapsed folder", p)
		}
	}
}

func TestZZHydTrackedNFDOnMacOS(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS NFD test")
	}
	dir := gitRepo(t)
	nfd := "cafe\u0301.txt"
	put(t, filepath.Join(dir, "gen", nfd), "tracked nfd\n")
	git(t, dir, "add", "gen")
	many(t, filepath.Join(dir, "gen"), 2001)

	w := openWS(t, dir)
	// Refresh twice: first sets c.big, second uses trackedPaths before list.
	_ = refreshed(t, w)
	s := refreshed(t, w)
	if len(s.Skipped.Collapsed) != 1 || s.Skipped.Collapsed[0].Dir != "gen" {
		t.Fatalf("collapsed = %+v", s.Skipped.Collapsed)
	}
	if countUnder(s, "gen") != 1 {
		t.Fatalf("tracked NFD file %q not listed in collapsed folder (count=%d, tracked=%+v)", nfd, countUnder(s, "gen"), s.Skipped.Collapsed)
	}
}

func TestZZHydDeletedBetweenWalkAndGit(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a.go"), "package a\n")
	git(t, dir, "add", "a.go")
	many(t, filepath.Join(dir, "gen"), 2001)

	w := openWS(t, dir)
	var once sync.Once
	testTouch = func(op, rel string) {
		if rel == "gen/d0/f0.txt" {
			once.Do(func() { _ = os.RemoveAll(filepath.Join(dir, "gen")) })
		}
	}
	t.Cleanup(func() { testTouch = nil })

	s, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh failed when folder deleted mid-walk: %v", err)
	}
	if countUnder(s, "gen") != 0 {
		t.Fatalf("deleted gen files still listed: %d", countUnder(s, "gen"))
	}
}

func TestZZHydGitOutsideRoot(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := gitRepo(t)
	put(t, filepath.Join(dir, "a.go"), "package a\n")
	git(t, dir, "add", "a.go")
	many(t, filepath.Join(dir, "gen"), 2001)

	bin := t.TempDir()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	fakeGit := filepath.Join(bin, "git")
	script := fmt.Sprintf(`#!/bin/sh
for a in "$@"; do
  if [ "$a" = "ls-files" ]; then
    printf '../outside.txt\0/abs/outside.txt\0a.go\0'
    exit 0
  fi
done
exec %q "$@"
`, realGit)
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	s := refreshed(t, openWS(t, dir))
	if _, ok := s.Files["../outside.txt"]; ok {
		t.Fatal("outside relative path listed")
	}
	if _, ok := s.Files["/abs/outside.txt"]; ok {
		t.Fatal("outside abs path listed")
	}
	if _, ok := s.Files["a.go"]; !ok {
		t.Fatal("a.go missing")
	}
}

func TestZZHydIgnoredNoDiskCall(t *testing.T) {
	dir := gitRepo(t)
	put(t, filepath.Join(dir, ".gitignore"), "ignored/\n")
	put(t, filepath.Join(dir, "ignored", "a.go"), "package ignored\n")
	put(t, filepath.Join(dir, "ignored", "sub", "b.go"), "package sub\n")
	many(t, filepath.Join(dir, "gen"), 2001)
	git(t, dir, "add", ".gitignore")

	got := touches(t, "ignored")
	s := refreshed(t, openWS(t, dir))
	if len(*got) != 0 {
		t.Fatalf("disk calls below ignored folder: %v", *got)
	}
	if !strings.Contains(s.Skipped.Short(), "gen/") {
		t.Fatalf("expected gen/ in Short, got %q", s.Skipped.Short())
	}
	if !slices.Contains(s.Paths(), ".gitignore") {
		t.Fatalf("missing .gitignore in %v", s.Paths())
	}
}
