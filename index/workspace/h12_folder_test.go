package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// h12: a folder outside any git worktree (a notes folder) is walked as a
// worktree is, with no git: names starting with "." and node_modules
// directories skipped, no .gitignore read, capped.

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, s := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestH12FolderWalk(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"a.md":                "alpha\n",
		"sub/b.txt":           "beta\n",
		"ünï/çödé ☃.md":       "gamma\n",
		".hidden.md":          "no\n",
		".obsidian/x.json":    "no\n",
		"node_modules/m.js":   "no\n",
		"deep/node_modules/n": "no\n",
		"nested/.git/HEAD":    "ref: refs/heads/main\n",
		"nested/n.md":         "another repo\n",
		".gitignore":          "a.md\nsub/\n", // not read: everything stays listed
		"node_modules.md":     "a file of that name is listed\n",
	})
	os.Symlink(".", filepath.Join(root, "loop"))       // a symlink loop: never followed
	os.Symlink("a.md", filepath.Join(root, "link.md")) // a link to a file: not followed either
	big, err := os.Create(filepath.Join(root, "big.log"))
	if err != nil {
		t.Fatal(err)
	}
	big.Truncate(MaxFile + 1)
	big.Close()
	locked := filepath.Join(root, "locked")
	writeFiles(t, root, map[string]string{"locked/secret.md": "x\n"})
	os.Chmod(locked, 0)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })

	if _, err := Open(context.Background(), root); !errors.Is(err, ErrNotWorktree) {
		t.Fatalf("Open on a folder: %v", err)
	}
	w, err := OpenFolder(root, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if id := w.ID(); !id.Folder || id.GitDir != "" || id.Common != "" {
		t.Fatalf("id %+v", id)
	}
	snap, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a.md", "node_modules.md", "sub/b.txt", "ünï/çödé ☃.md"}
	if got := snap.Paths(); !slices.Equal(got, want) {
		t.Fatalf("paths %q, want %q", got, want)
	}
	sk := snap.Skipped
	unreadable := 1
	if os.Geteuid() == 0 {
		unreadable = 0 // root reads it anyway
	}
	if sk.Hidden != 5 || len(sk.Symlinks) != 2 || !slices.Equal(sk.NestedRoots, []string{"nested"}) ||
		sk.Unreadable != unreadable || len(sk.TooLarge) != 1 || sk.Ignored != 0 || sk.Cut != "" || sk.Short() != "" {
		t.Fatalf("skipped %+v", sk)
	}
	if c, ok := snap.Content("ünï/çödé ☃.md"); !ok || string(c) != "gamma\n" {
		t.Fatalf("content %q %v", c, ok)
	}
	// A file deleted after the walk: its recheck says gone, nothing fails.
	os.Remove(filepath.Join(root, "a.md"))
	if ch, _ := snap.Recheck("a.md", 1, "alpha"); ch != CheckGone {
		t.Fatalf("recheck of a deleted file: %v", ch)
	}
	if snap, err = w.Refresh(context.Background()); err != nil || slices.Contains(snap.Paths(), "a.md") {
		t.Fatalf("after the delete: %v %v", snap.Paths(), err)
	}
}

// A git worktree's walk is as before: hidden names and node_modules are
// listed (only its .gitignore files skip anything).
func TestH12WorktreeWalkUnchanged(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{".git/HEAD": "ref: refs/heads/main\n", ".env": "x\n", "node_modules/m.js": "x\n", "a.go": "x\n"})
	w, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Paths(); !slices.Equal(got, []string{".env", "a.go", "node_modules/m.js"}) || w.ID().Folder || snap.Skipped.Hidden != 0 {
		t.Fatalf("worktree paths %q %+v", got, snap.Skipped)
	}
}

func TestH12FolderEmpty(t *testing.T) {
	w, err := OpenFolder(t.TempDir(), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := w.Refresh(context.Background())
	if err != nil || len(snap.Paths()) != 0 || snap.Skipped.Short() != "" {
		t.Fatalf("%v %v %+v", snap.Paths(), err, snap.Skipped)
	}
}

func TestH12FolderCaps(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{}
	for i := range 5 {
		files[fmt.Sprintf("f%d.md", i)] = "12345678"
	}
	writeFiles(t, root, files)
	cases := []struct {
		lim  Limits
		n    int
		says string
	}{
		{Limits{Files: 3}, 3, "only the first 3 files are listed and searched (file cap)"},
		{Limits{Bytes: 10}, 1, "only the first 1 files are listed and searched (0 MiB cap)"},
		{Limits{Time: time.Nanosecond}, 0, "the walk stopped at the 1ns cap with 0 files listed and searched; the next walk goes further"},
	}
	for _, c := range cases {
		w, err := OpenFolder(root, c.lim)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := w.Refresh(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got := snap.Paths(); len(got) != c.n || !slices.Equal(got, []string{"f0.md", "f1.md", "f2.md"}[:c.n]) ||
			!strings.Contains(snap.Skipped.Cut, c.says) || snap.Skipped.Short() != snap.Skipped.Cut {
			t.Errorf("%+v: %q, cut %q", c.lim, got, snap.Skipped.Cut)
		}
	}
	// under the caps: no line
	w, _ := OpenFolder(root, Limits{Files: 5})
	if snap, err := w.Refresh(context.Background()); err != nil || len(snap.Paths()) != 5 || snap.Skipped.Short() != "" {
		t.Fatalf("at the cap: %v %v %q", snap.Paths(), err, snap.Skipped.Short())
	}
}

// Deep nesting: directories below the depth cap are not entered (no
// descriptor chain), counted and said.
func TestH12FolderDeep(t *testing.T) {
	root := t.TempDir()
	d := root
	for range 200 {
		d = filepath.Join(d, "d")
	}
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(d, "bottom.md"), []byte("x\n"), 0o644)
	os.WriteFile(filepath.Join(root, "d", "d", "shallow.md"), []byte("x\n"), 0o644)
	w, _ := OpenFolder(root, Limits{Depth: 3})
	snap, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Paths(); !slices.Equal(got, []string{"d/d/shallow.md"}) || snap.Skipped.TooDeep != 1 ||
		!strings.Contains(snap.Skipped.Short(), "1 directories deeper than") {
		t.Fatalf("%q %+v %q", got, snap.Skipped, snap.Skipped.Short())
	}
	w, _ = OpenFolder(root, Limits{}) // the default cap: 64 levels
	if snap, err = w.Refresh(context.Background()); err != nil || len(snap.Paths()) != 1 || snap.Skipped.TooDeep != 1 {
		t.Fatalf("default depth: %q %v %+v", snap.Paths(), err, snap.Skipped)
	}
}

// The folder removed, or replaced, while open: the refresh says so and
// reads nothing through the new one.
func TestH12FolderRemoved(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "notes")
	writeFiles(t, root, map[string]string{"a.md": "x\n"})
	w, err := OpenFolder(root, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(root)
	_, err = w.Refresh(context.Background())
	if !errors.Is(err, ErrWorkspaceChanged) || !strings.Contains(err.Error(), "folder was moved, removed or replaced") {
		t.Fatalf("removed: %v", err)
	}
	writeFiles(t, root, map[string]string{"other.md": "x\n"})
	if _, err = w.Refresh(context.Background()); !errors.Is(err, ErrWorkspaceChanged) {
		t.Fatalf("replaced: %v", err)
	}
}

// 100k files (not -short: it writes them): the walk stops at the file cap
// with its line, within the time cap.
func TestH12FolderHundredThousand(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("writes 100k files")
	}
	root := t.TempDir()
	for i := range 100 {
		dir := filepath.Join(root, fmt.Sprintf("d%03d", i))
		os.Mkdir(dir, 0o755)
		for j := range 1000 {
			os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%04d.md", j)), []byte("note\n"), 0o644)
		}
	}
	w, _ := OpenFolder(root, Limits{})
	for i := range 2 {
		start := time.Now()
		snap, err := w.Refresh(context.Background())
		took := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		n := len(snap.Paths())
		t.Logf("walk %d: %d files in %s; %q", i, n, took, snap.Skipped.Short())
		if took > FolderLimits.Time+loadbudget.Budget(time.Second) || snap.Skipped.Cut == "" || n > FolderLimits.Files {
			t.Fatalf("walk %d: %d files in %s, cut %q", i, n, took, snap.Skipped.Cut)
		}
	}
}
