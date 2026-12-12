package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// When h1.go is open and hard link h2.go is opened, then h1.go is closed.
// Front ruling R108 (expectation rewritten): hard links are two documents,
// so h2.go is its own tab with its own Document from its open on, and
// closing h1.go leaves it, under its own name.
func TestZZNeon3R102IDHardLinkReopenAfterCloseInstallsUnderWrongKey(t *testing.T) {
	w, _, s := gatedLocalWorkspace(t, map[string]string{
		"a.go":  "package a\n",
		"h1.go": "package h\n",
	})
	if err := os.Link(filepath.Join(w.cfg.Root, "h1.go"), filepath.Join(w.cfg.Root, "h2.go")); err != nil {
		t.Skip(err)
	}
	if err := w.Open(s.h, "h1.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()

	if err := w.Open(s.h, "h2.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs["h2.go"] == nil || w.tabs["h1.go"] == nil || w.tabs["h1.go"].doc == w.tabs["h2.go"].doc {
		t.Fatalf("front ruling R108: h2.go, a hard link of open h1.go, is its own document: tabs=%q", stripNames(w))
	}

	if err := w.CloseFile(s.h, "h1.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()

	if w.tabs["h2.go"] == nil || w.tabs["h1.go"] != nil || !strings.HasSuffix(w.tabs["h2.go"].doc.Path, "h2.go") {
		var docPath string
		if w.tabs["h1.go"] != nil {
			docPath = w.tabs["h1.go"].doc.Path
		}
		t.Fatalf("after h1.go closed, tabs=%q (h1.go doc.Path=%q; want tab h2.go, its own)", stripNames(w), docPath)
	}
}
