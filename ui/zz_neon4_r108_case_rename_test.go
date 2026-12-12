package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// On a case-insensitive volume, renaming an open file a.go -> A.go and then
// opening A.go resolves A.go to "A.go", misses w.names["a.go"], and opens a
// second tab and Document for the same file.
func TestZZNeon4R108CaseOnlyRenameWhileOpenCreatesTwoDocuments(t *testing.T) {
	t.Skip("front ruling 2026-11-26: outside A/B (R108 known limit)")
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "a.go")
	if !zzR102CaseInsensitive(t, top) {
		t.Skip("case-sensitive volume")
	}
	if err := os.WriteFile(filepath.Join(top, "a.go"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.open("a.go")
	if err := os.Rename(filepath.Join(top, "a.go"), filepath.Join(top, "A.go")); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(s.h, "A.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs["a.go"] != nil && w.tabs["A.go"] != nil {
		t.Fatalf("case-only rename a.go -> A.go while open created two documents for one file: tabs=%q", stripNames(w))
	}
}
