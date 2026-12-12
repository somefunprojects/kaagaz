package workspace_test

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

func refresh(t *testing.T, dir string) (*workspace.Workspace, *workspace.Snapshot) {
	t.Helper()
	w, err := workspace.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return w, s
}

func real(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestBoundary: nested worktrees, a nested clone (wrong-case .git), a
// directory holding a .git of another type, and a symlink to a sibling are
// not entered; ignored files are out and counted.
func TestBoundary(t *testing.T) {
	tmp := t.TempDir()
	main := filepath.Join(tmp, "main")
	fixture.MainRepo(t, main)
	fixture.Write(t, main, map[string]string{
		"a.go":              "package a\n",
		"sub/b.go":          "package sub\n",
		".gitignore":        "*.log\nbuild/\n",
		"x.log":             "ignored\n",
		"build/out.go":      "package out\n",
		"sub/.gitignore":    "!keep.log\n",
		"sub/keep.log":      "kept\n",
		"nested/.Git/HEAD":  "ref: refs/heads/main\n",
		"nested/n.go":       "package n\n",
		"odd/.git":          "not a gitdir file\n",
		"odd/o.go":          "package o\n",
		"deep/er/.GIT/HEAD": "x\n",
		"deep/er/e.go":      "package e\n",
		"deep/d.go":         "package d\n",
	})
	fixture.LinkedWorktree(t, main, filepath.Join(main, ".claude", "worktrees", "x"), "x")
	fixture.Write(t, main, map[string]string{".claude/worktrees/x/x.go": "package x\n", ".claude/settings.json": "{}\n"})
	sib := filepath.Join(tmp, "sib")
	fixture.LinkedWorktree(t, main, sib, "sib")
	fixture.Write(t, sib, map[string]string{"s.go": "package s\n"})
	if err := os.Symlink(sib, filepath.Join(main, "link")); err != nil {
		t.Fatal(err)
	}

	_, s := refresh(t, main)
	got := s.Paths()
	want := []string{".claude/settings.json", ".gitignore", "a.go", "deep/d.go", "sub/.gitignore", "sub/b.go", "sub/keep.log"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paths\n got %q\nwant %q", got, want)
	}
	if want := []string{".claude/worktrees/x", "deep/er", "nested", "odd"}; !reflect.DeepEqual(s.Skipped.NestedRoots, want) {
		t.Errorf("nested roots %q, want %q", s.Skipped.NestedRoots, want)
	}
	if want := []string{"link"}; !reflect.DeepEqual(s.Skipped.Symlinks, want) {
		t.Errorf("symlinks %q, want %q", s.Skipped.Symlinks, want)
	}
	if s.Skipped.Ignored != 2 {
		t.Errorf("ignored %d, want 2 (x.log, build/)", s.Skipped.Ignored)
	}
	if s.ID.Root != real(t, main) || s.ID.GitDir != real(t, filepath.Join(main, ".git")) || s.ID.Common != s.ID.GitDir {
		t.Errorf("main id %+v", s.ID)
	}

	// The nested worktree, opened from a directory inside it, is its own
	// workspace of the same repository.
	_, xs := refresh(t, filepath.Join(main, ".claude", "worktrees", "x"))
	if !reflect.DeepEqual(xs.Paths(), []string{"x.go"}) {
		t.Errorf("x paths %q", xs.Paths())
	}
	if xs.ID.Common != s.ID.Common || xs.ID.GitDir != real(t, filepath.Join(main, ".git", "worktrees", "x")) {
		t.Errorf("x id %+v", xs.ID)
	}
}

// TestIdentity: two spellings of a root that differ in case are one ID; a
// moved worktree is a new ID.
func TestIdentity(t *testing.T) {
	tmp := t.TempDir()
	main := filepath.Join(tmp, "Main")
	fixture.MainRepo(t, main)
	fixture.Write(t, main, map[string]string{"a.go": "package a\n", "sub/b.go": "package sub\n"})
	w1, err := workspace.Open(context.Background(), main)
	if err != nil {
		t.Fatal(err)
	}
	lower := filepath.Join(tmp, "main", "SUB")
	if _, err := os.Stat(lower); err == nil {
		w2, err := workspace.Open(context.Background(), lower)
		if err != nil {
			t.Fatal(err)
		}
		if w1.ID() != w2.ID() {
			t.Errorf("case spellings differ:\n%+v\n%+v", w1.ID(), w2.ID())
		}
	} else {
		t.Log("case-sensitive file system: the case half is not exercised")
	}
	moved := filepath.Join(tmp, "Moved")
	if err := os.Rename(main, moved); err != nil {
		t.Fatal(err)
	}
	w3, err := workspace.Open(context.Background(), moved)
	if err != nil {
		t.Fatal(err)
	}
	if w3.ID() == w1.ID() {
		t.Errorf("a moved worktree kept its ID %+v", w3.ID())
	}
	if _, err := workspace.Open(context.Background(), t.TempDir()); err == nil {
		t.Errorf("a directory outside any worktree opened")
	}
}

// TestRefreshStatHint: unchanged files are not read again; a same-size
// rewrite with the old mtime is caught by ctime; a new file appears and a
// removed one goes.
func TestRefreshStatHint(t *testing.T) {
	main := t.TempDir()
	fixture.MainRepo(t, main)
	fixture.Write(t, main, map[string]string{"a.txt": "alpha\n", "b.txt": "bravo\n", "c.txt": "charl\n"})
	fixture.Age(t, main)
	w, s1 := refresh(t, main)
	if h := w.Stats().Hashed; h != 3 {
		t.Fatalf("first refresh hashed %d, want 3", h)
	}
	s2, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if h := w.Stats().Hashed; h != 3 {
		t.Fatalf("an unchanged tree was re-hashed: %d", h)
	}
	if !reflect.DeepEqual(s1.Files, s2.Files) {
		t.Fatal("manifest changed with no change on disk")
	}
	// Same size, mtime put back: only ctime (and the bytes) moved.
	p := filepath.Join(main, "b.txt")
	fi, _ := os.Stat(p)
	if err := os.WriteFile(p, []byte("BRAVO\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(main, "c.txt"))
	fixture.Write(t, main, map[string]string{"d.txt": "delta\n"})
	s3, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := s3.Content("b.txt"); string(c) != "BRAVO\n" {
		t.Errorf("same-size rewrite not seen: %q", c)
	}
	if want := []string{"a.txt", "b.txt", "d.txt"}; !reflect.DeepEqual(s3.Paths(), want) {
		t.Errorf("paths %q", s3.Paths())
	}
	if h := w.Stats().Hashed; h != 5 {
		t.Errorf("hashed %d after the change, want 5 (b and d again)", h)
	}
	// The older snapshot is immutable.
	if c, _ := s2.Content("b.txt"); string(c) != "bravo\n" {
		t.Errorf("old snapshot changed: %q", c)
	}
}

// TestBoundaryProperty: random trees with nested .git entries of every kind
// and case; every path of the snapshot has no .git-holding directory
// between it and the root, and every file outside such directories (and not
// behind a symlink) is in the snapshot.
func TestBoundaryProperty(t *testing.T) {
	gitNames := []string{".git", ".GIT", ".Git", ".gIt"}
	for seed := int64(1); seed <= 25; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := rand.New(rand.NewSource(seed))
			root := t.TempDir()
			fixture.MainRepo(t, root)
			var dirs = []string{""}
			files := map[string]string{}
			for i := 0; i < 40; i++ {
				parent := dirs[r.Intn(len(dirs))]
				name := fmt.Sprintf("d%d", i)
				p := strings.TrimPrefix(parent+"/"+name, "/")
				switch r.Intn(5) {
				case 0, 1:
					dirs = append(dirs, p)
					if err := os.MkdirAll(filepath.Join(root, p), 0o755); err != nil {
						t.Fatal(err)
					}
				case 2:
					files[p+".go"] = "package p\n"
				case 3:
					if parent == "" {
						continue
					}
					g := gitNames[r.Intn(len(gitNames))]
					gp := filepath.Join(root, parent, g)
					if _, err := os.Lstat(gp); err == nil {
						continue
					}
					if r.Intn(2) == 0 {
						os.MkdirAll(gp, 0o755)
					} else {
						os.WriteFile(gp, []byte("gitdir: nowhere\n"), 0o644)
					}
				case 4:
					target := filepath.Join(root, dirs[r.Intn(len(dirs))])
					os.MkdirAll(filepath.Join(root, parent), 0o755)
					os.Symlink(target, filepath.Join(root, p+"-link"))
				}
			}
			fixture.Write(t, root, files)
			_, s := refresh(t, root)
			blocked := func(p string) bool {
				parts := strings.Split(p, "/")
				for i := 1; i < len(parts); i++ {
					ents, _ := os.ReadDir(filepath.Join(root, filepath.Join(parts[:i]...)))
					for _, e := range ents {
						if strings.EqualFold(e.Name(), ".git") {
							return true
						}
					}
				}
				return false
			}
			var want []string
			for p := range files {
				if !blocked(p) {
					want = append(want, p)
				}
			}
			sort.Strings(want)
			var got []string
			for _, p := range s.Paths() {
				if blocked(p) {
					t.Errorf("%s is behind a nested .git", p)
				}
				full := filepath.Join(root, p)
				if rp, err := filepath.EvalSymlinks(full); err != nil || rp != filepath.Join(real(t, root), p) {
					t.Errorf("%s resolves outside its own place: %s", p, rp)
				}
				got = append(got, p)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("paths\n got %q\nwant %q", got, want)
			}
		})
	}
}

// TestRecheck: a hit's line is checked against the file's bytes now.
func TestRecheck(t *testing.T) {
	main := t.TempDir()
	fixture.MainRepo(t, main)
	fixture.Write(t, main, map[string]string{"a.txt": "one\ntwo\r\nthree\n"})
	_, s := refresh(t, main)
	if c, n := s.Recheck("a.txt", 2, "two"); c != workspace.CheckSame || n != 2 {
		t.Errorf("same: %v %d", c, n)
	}
	fixture.Write(t, main, map[string]string{"a.txt": "zero\none\ntwo\nthree\n"})
	if c, n := s.Recheck("a.txt", 2, "two"); c != workspace.CheckMoved || n != 3 {
		t.Errorf("moved: %v %d", c, n)
	}
	fixture.Write(t, main, map[string]string{"a.txt": "one\n"})
	if c, _ := s.Recheck("a.txt", 2, "two"); c != workspace.CheckGone {
		t.Errorf("gone: %v", c)
	}
	if c, _ := s.Recheck("../escape", 1, "x"); c != workspace.CheckGone {
		t.Errorf("escape: %v", c)
	}
}
