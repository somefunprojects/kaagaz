package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// Opening dir/a.go, then replacing dir with a symlink dir -> other, then
// opening other/a.go causes openAs to Stat(dir/a.go) through the new symlink,
// match other/a.go by SameFile, and hijack the open onto the old dir/a.go tab
// without ever reading other/a.go.
func TestZZNeon3R102IDFolderReplacedByLinkHijacksSecondOpen(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "dir/a.go", "other/a.go")
	if err := os.WriteFile(filepath.Join(top, "dir/a.go"), []byte("from dir\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "other/a.go"), []byte("from other\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	s.open("dir/a.go")
	if got := w.tabs["dir/a.go"].doc.Buf.Snapshot().Text().String(); got != "from dir\n" {
		t.Fatalf("initial dir/a.go = %q, want %q", got, "from dir\n")
	}

	if err := os.RemoveAll(filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Skip(err)
	}

	if err := w.Open(s.h, "other/a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()

	if w.tabs["other/a.go"] == nil {
		t.Fatalf("other/a.go was not opened (hijacked onto dir/a.go): tabs=%q cur=%q curText=%q msg=%q",
			stripNames(w), w.cur.path, w.cur.doc.Buf.Snapshot().Text().String(), w.Message())
	}
	if got := w.tabs["other/a.go"].doc.Buf.Snapshot().Text().String(); got != "from other\n" {
		t.Fatalf("other/a.go text = %q, want %q", got, "from other\n")
	}
}
