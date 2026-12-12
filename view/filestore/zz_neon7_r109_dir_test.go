//go:build darwin || linux

// R109: a document's write identity is (handle on the parent directory taken at
// open, base name); handles are shared per directory and ref-counted; Where
// compares the held directory and entry (case-folded where the volume folds)
// against what the path names now.
package filestore

import (
	"os"
	"path/filepath"
	"testing"
)

// Two Local stores with different Root values share the process-wide dirs table
// keyed only by (sys, dev, ino), not Root. When a narrower-Root Local holds a
// directory first, a wider-Root (or unconfined) Local opening a file in that
// same directory via a symlink inherits the narrower Root on DirHandle.l, and
// Where then fails with ErrOutside and refuses valid saves.
func TestZZNeon7R109SharedDirHandleCrossRootRefusesValidPath(t *testing.T) {
	t.Skip("manager ruling 2026-11-27: known-open in R109 (Neon round 7, race window / follower) — two stores with different roots share one folder handle and its root")
	top := r109Tree(t, map[string]string{
		"sub/a.go": "one\n",
		"sub/b.go": "two\n",
	})
	link := filepath.Join(top, "linkfile.go")
	if err := os.Symlink(filepath.Join("sub", "b.go"), link); err != nil {
		t.Skip(err)
	}

	narrow := Local{Root: filepath.Join(top, "sub")}
	wide := Local{Root: top}

	a1 := r109Bind(t, narrow, filepath.Join(top, "sub", "a.go"))
	defer a1.Release()

	// Wide store opens sub/b.go via top/linkfile.go (entirely inside top).
	bPath := link
	a2 := r109Bind(t, wide, bPath)
	defer a2.Release()

	if p, err := a2.Where(bPath); p != Same {
		t.Fatalf("Where(%q) on wider-Root store sharing DirHandle with narrower-Root store = %v (%v), want same", bPath, p, err)
	}
}

// On a case-insensitive APFS volume, a document opened via a different-case
// spelling (dir/A.go when disk holds dir/a.go) records Base="a.go" (Spelling).
// If the file is deleted inside the same directory, resolve sees ENOENT and
// returns Base="A.go", and sameName("a.go", "A.go") returns false because both
// Fstatat calls return ENOENT. Where then reports Moved even though the parent
// directory never moved or changed.
func TestZZNeon7R109CaseFoldedDeletedFileInSameDirReportsMoved(t *testing.T) {
	t.Skip("manager ruling 2026-11-27: known-open in R109 (Neon round 7, race window / follower) — a file opened by another case spelling and then deleted reads as moved")
	top := r109Tree(t, map[string]string{"dir/a.go": "one\n"})
	lower := filepath.Join(top, "dir", "a.go")
	upper := filepath.Join(top, "dir", "A.go")
	// Verify volume is case-insensitive.
	fi1, err1 := os.Stat(lower)
	fi2, err2 := os.Stat(upper)
	if err1 != nil || err2 != nil || !os.SameFile(fi1, fi2) {
		t.Skip("volume is case-sensitive")
	}

	l := Local{}
	a := r109Bind(t, l, upper)
	defer a.Release()
	if a.Base != "a.go" {
		t.Fatalf("premise: expected Spelling to bind Base=%q, got %q", "a.go", a.Base)
	}

	if err := os.Remove(lower); err != nil {
		t.Fatal(err)
	}
	if p, err := a.Where(upper); p != Same {
		t.Fatalf("Where(%q) after deleting file in same dir = %v (%v), want same", upper, p, err)
	}
}
