package index_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// TestZZReviewSearchLongLineMemory: a minified or binary file is one long
// line with many matches. Every hit copies the whole line into Hit.Text,
// and all hits are built before the cut, so memory is hits x line length
// (a 16 MB file with 100k matches asks for terabytes). Measured in bytes
// allocated: a 1 MB line with 1000 matches must not allocate ~1 GB.
func TestZZReviewSearchLongLineMemory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	fixture.MainRepo(t, root)
	line := strings.Repeat("MARK"+strings.Repeat("x", 1020), 1000) // ~1 MB, no newline
	fixture.Write(t, root, map[string]string{"min.js": line, "bin.dat": "\x00\x01" + line})
	s := snap(t, root)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	r, err := index.Text(context.Background(), s, index.Query{Pattern: "MARK", Limit: 10})
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if r.Counts[index.GroupCode] != 2000 {
		t.Fatalf("counts %v", r.Counts)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 128<<20 {
		t.Errorf("searching 2 MB allocated %d MB: each hit copies its whole line", alloc>>20)
	}
}

// TestZZReviewSearchNonUTF8Literal: a literal search is for bytes. A Latin-1
// file holding "caf\xe9" is found by a literal search for those bytes, not
// refused because the pattern is not UTF-8.
func TestZZReviewSearchNonUTF8Literal(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	fixture.MainRepo(t, root)
	fixture.Write(t, root, map[string]string{"latin1.txt": "le caf\xe9 noir\n", "a.go": "package a // \xff\xfe\n"})
	s := snap(t, root)
	r, err := index.Text(context.Background(), s, index.Query{Pattern: "caf\xe9"})
	if err != nil {
		t.Fatalf("literal non-UTF-8 search: %v", err)
	}
	if len(r.Hits) != 1 || r.Hits[0].Path != "latin1.txt" {
		t.Errorf("hits %v", paths(r))
	}
}

// Guards below: these hold at f268cf4 and pin behaviour the attack tried.

// TestZZReviewSearchGuardIsolationShapes: a submodule (.git file into the
// parent's modules), a nested plain clone, a nested linked worktree under
// .claude/worktrees with a .git FILE, a symlink out of the root, and a
// case-variant spelling of the root: no hit from any of them, and the
// case-variant root gives the same ID.
func TestZZReviewSearchGuardIsolationShapes(t *testing.T) {
	tmp := t.TempDir()
	main := filepath.Join(tmp, "main")
	fixture.MainRepo(t, main)
	fixture.LinkedWorktree(t, main, filepath.Join(main, ".claude", "worktrees", "w"), "w")
	fixture.MainRepo(t, filepath.Join(main, "third", "clone"))
	fixture.Write(t, main, map[string]string{
		"own.go":                         "package own // ZZMARK own\n",
		".claude/worktrees/w/w.go":       "package w // ZZMARK w\n",
		"third/clone/c.go":               "package c // ZZMARK clone\n",
		".git/modules/sm/HEAD":           "ref: refs/heads/main\n",
		"sm/.git":                        "gitdir: ../.git/modules/sm\n",
		"sm/s.go":                        "package s // ZZMARK sub\n",
		"../outside/o.go":                "package o // ZZMARK outside\n",
		"testdata/deep/nested/x_test.go": "package x // ZZMARK td\n",
	})
	if err := os.Symlink(filepath.Join(tmp, "outside"), filepath.Join(main, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(tmp, "outside", "o.go"), filepath.Join(main, "o.go")); err != nil {
		t.Fatal(err)
	}
	for _, open := range []string{main, filepath.Join(tmp, "MAIN")} {
		if _, err := os.Stat(open); err != nil {
			continue // a disk that keeps case has no MAIN
		}
		s := snap(t, open)
		r, err := index.Text(context.Background(), s, index.Query{Pattern: "ZZMARK"})
		if err != nil {
			t.Fatal(err)
		}
		got := paths(r)
		want := []string{"own.go:1", "testdata/deep/nested/x_test.go:1"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("open %s: hits %v, want %v", open, got, want)
		}
		if r.Layer != index.LayerIndex {
			t.Errorf("layer %q", r.Layer)
		}
		if s.ID.Root != snap(t, main).ID.Root {
			t.Errorf("case-variant root %q", s.ID.Root)
		}
	}
}

// TestZZReviewSearchGuardSameSizeSameMtime: a write that keeps size and
// mtime (stat hint only) is still seen by the next refresh (ctime/inode),
// and a hit shown from the old snapshot rechecks as gone.
func TestZZReviewSearchGuardSameSizeSameMtime(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	fixture.MainRepo(t, root)
	fixture.Write(t, root, map[string]string{"a.go": "package a\n\nvar AAAA = 1\n"})
	fixture.Age(t, root)
	w, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	s1, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "a.go")
	fi, _ := os.Stat(p)
	if err := os.WriteFile(p, []byte("package a\n\nvar BBBB = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	r1, _ := index.Text(context.Background(), s1, index.Query{Pattern: "AAAA"})
	if len(r1.Hits) != 1 {
		t.Fatalf("old snapshot hits %v", paths(r1))
	}
	if c, _ := index.Recheck(s1, r1.Hits[0]); c != workspace.CheckGone {
		t.Errorf("recheck of a stale hit = %q", c)
	}
	s2, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := index.Text(context.Background(), s2, index.Query{Pattern: "BBBB"})
	if len(r2.Hits) != 1 {
		t.Errorf("same size and mtime write missed: %v", paths(r2))
	}
}
