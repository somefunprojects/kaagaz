package ui

// Second review of R102 round 1 (8c2ebcb7, b1874bf0): identity.
// On the UI goroutine a path is named by fileid.Names.Lookup, which answers
// from the memo unchecked, and nothing calls Names.Forget. A spelling named
// once keeps that name for the life of the workspace, whatever the disk
// does after: a linked directory retargeted, a link retargeted.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// lib -> pkgA; lib/a.go opened (it is pkgA/a.go). Then lib is pointed at
// pkgB and lib/a.go opened again: the file on disk at lib/a.go is now
// pkgB/a.go, and that is the one that must show. Wrong file opened.
func TestZZRev2R102RetargetedLinkedDirOpensTheNewTarget(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "pkgA/a.go", "pkgB/a.go")
	if err := os.WriteFile(filepath.Join(top, "pkgB/a.go"), []byte("bee\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(top, "lib")
	if err := os.Symlink("pkgA", link); err != nil {
		t.Skip(err)
	}
	if err := w.Open(s.h, "lib/a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if got := w.cur.path; got != "pkgA/a.go" {
		t.Fatalf("lib/a.go (lib -> pkgA) shown as %q, want pkgA/a.go", got)
	}
	s.open("zz.txt")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("pkgB", link); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.Open(s.h, "lib/a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if got, text := w.cur.path, w.Text(); got != "pkgB/a.go" || !strings.HasPrefix(text, "bee") {
		t.Fatalf("lib now -> pkgB, lib/a.go opened: shown %q with %q; want pkgB/a.go (\"bee\"): the UI goroutine's Lookup kept the name lib/a.go had before the link moved (Names.Forget is never called)", got, text)
	}
}

// A link to a file, retargeted: current.go -> one.go, then -> two.go.
func TestZZRev2R102RetargetedFileLinkOpensTheNewTarget(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "one.go", "two.go")
	if err := os.WriteFile(filepath.Join(top, "two.go"), []byte("second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(top, "current.go")
	if err := os.Symlink("one.go", link); err != nil {
		t.Skip(err)
	}
	if err := w.Open(s.h, "current.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if got := w.cur.path; got != "one.go" {
		t.Fatalf("current.go (-> one.go) shown as %q", got)
	}
	s.open("zz.txt")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("two.go", link); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.Open(s.h, "current.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if got, text := w.cur.path, w.Text(); got != "two.go" || !strings.HasPrefix(text, "second") {
		t.Fatalf("current.go now -> two.go, opened: shown %q with %q; want two.go: a stale Lookup name", got, text)
	}
}

// CloseFile and DocumentOf by another spelling of an open file (another
// case on a case-insensitive volume, a link): one file is one tab whatever
// the spelling, so the host's close closes it and DocumentOf finds it. By
// text alone the UI goroutine says "not open": the host is told an open
// file is not open.
func TestZZRev2R102CloseFileAndDocumentOfOtherSpelling(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "real.go")
	if err := os.Symlink("real.go", filepath.Join(top, "link.go")); err != nil {
		t.Skip(err)
	}
	s.open("real.go")
	s.open("zz.txt")
	spellings := []string{"link.go"}
	if zzR102CaseInsensitive(t, top) {
		spellings = append(spellings, "REAL.GO")
	}
	for _, sp := range spellings {
		if d := w.DocumentOf(sp); d == nil || d != w.tabs["real.go"].doc {
			t.Errorf("DocumentOf(%q) = %v, want real.go's open document", sp, d)
		}
	}
	for _, sp := range spellings {
		if _, open := w.tabs["real.go"]; !open {
			break
		}
		if err := w.CloseFile(s.h, sp); err != nil {
			t.Errorf("CloseFile(%q) of open real.go: %v", sp, err)
		}
		s.settle()
	}
	if _, open := w.tabs["real.go"]; open {
		t.Errorf("real.go still open after CloseFile by %q", spellings)
	}
}
