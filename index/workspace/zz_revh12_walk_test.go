package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Reviewer (rev-h12): attacks on a folder's walk (OpenFolder).

// The cut line is said only when files were left out. A walk that listed
// every file and then met an entry with nothing in it (an empty directory,
// a directory of hidden files) did not stop early.
func TestZZRevH12CapNotSaidWhenAllListed(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"a.md":            "a\n",
		"b.md":            "b\n",
		"c/.DS_Store":     "x", // hidden: nothing to list in c
		"d/.obsidian/x.j": "x",
	})
	os.Mkdir(filepath.Join(root, "e"), 0o755) // empty
	w, err := OpenFolder(root, Limits{Files: 2})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Paths(); !slices.Equal(got, []string{"a.md", "b.md"}) || snap.Skipped.Cut != "" {
		t.Fatalf("all %q listed, yet the line says %q", got, snap.Skipped.Cut)
	}
}

// The byte cap is a cap: what is listed and read into memory for search
// stays within it (README: "A walk stops at ... 256 MiB of files").
func TestZZRevH12BytesCapHeld(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"a.md": "12345678", "b.md": "12345678", "c.md": "12345678"})
	w, err := OpenFolder(root, Limits{Bytes: 10})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var n int
	for _, p := range snap.Paths() {
		b, _ := snap.Content(p)
		n += len(b)
	}
	if n > 10 {
		t.Fatalf("%d bytes listed under a 10-byte cap: %q (cut %q)", n, snap.Paths(), snap.Skipped.Cut)
	}
}

// A symlinked root is walked as its target; the symlinks inside are not
// followed; a folder that gains a .git while open stays a folder (no git
// read), and a nested one is not entered.
func TestZZRevH12SymlinkRootAndGitInit(t *testing.T) {
	real := t.TempDir()
	writeFiles(t, real, map[string]string{"a.md": "a\n", "sub/b.md": "b\n"})
	outside := t.TempDir()
	writeFiles(t, outside, map[string]string{"secret.md": "s\n"})
	os.Symlink(outside, filepath.Join(real, "link"))
	link := filepath.Join(t.TempDir(), "notes link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	w, err := OpenFolder(link, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Paths(); !slices.Equal(got, []string{"a.md", "sub/b.md"}) {
		t.Fatalf("symlinked root lists %q", got)
	}
	// git init in the root, and in sub
	os.MkdirAll(filepath.Join(real, ".git", "objects"), 0o755)
	os.MkdirAll(filepath.Join(real, "sub", ".git"), 0o755)
	snap, err = w.Refresh(context.Background())
	if err != nil {
		t.Fatalf("after git init: %v", err)
	}
	if got := snap.Paths(); !slices.Equal(got, []string{"a.md"}) {
		t.Fatalf("after git init lists %q", got)
	}
}
