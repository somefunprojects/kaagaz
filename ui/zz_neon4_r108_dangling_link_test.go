package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Opening a dangling symlink link.go -> target.go keeps the tab keyed as
// "link.go". Saving creates target.go through the link, and opening target.go
// then resolves to "target.go" and creates a second Document for the same file.
func TestZZNeon4R108DanglingLinkSaveCreatesTwoDocuments(t *testing.T) {
	t.Skip("front ruling 2026-11-26: outside A/B (R108 known limit)")
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt")
	if err := os.Symlink("target.go", filepath.Join(top, "link.go")); err != nil {
		t.Skip(err)
	}
	if err := w.Open(s.h, "link.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	tab := w.cur
	w.Event(s.h, port.PasteEvent{Text: "first\n"})
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()
	w.Event(s.h, port.PasteEvent{Text: "second\n"})
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()

	if err := w.Open(s.h, "target.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs["link.go"] != nil && w.tabs["target.go"] != nil {
		t.Fatalf("dangling link saved then target opened created two documents for one file: tabs=%q", stripNames(w))
	}
}
