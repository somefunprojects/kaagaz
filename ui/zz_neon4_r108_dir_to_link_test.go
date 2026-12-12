package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// Opening dir/a.go, replacing folder dir with symlink dir -> other, and then
// calling Open("dir/a.go") hits fetchAt's w.names["dir/a.go"] != nil fast path
// without resolving on disk, so it reuses the stale dir/a.go document instead
// of opening other/a.go (one document for two different files).
func TestZZNeon4R108FolderReplacedByLinkReopenSamePath(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "dir/a.go", "other/a.go")
	if err := os.WriteFile(filepath.Join(top, "dir/a.go"), []byte("from dir\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "other/a.go"), []byte("from other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.open("dir/a.go")
	if got := w.cur.doc.Buf.Snapshot().Text().String(); got != "from dir\n" {
		t.Fatalf("initial dir/a.go = %q", got)
	}

	if err := os.RemoveAll(filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Skip(err)
	}

	if err := w.Open(s.h, "dir/a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs["other/a.go"] == nil {
		t.Fatalf("after dir replaced by link -> other, Open(dir/a.go) reused stale dir/a.go instead of opening other/a.go: tabs=%q cur=%q", stripNames(w), w.cur.path)
	}
}
