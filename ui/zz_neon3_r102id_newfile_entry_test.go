package ui

import (
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/fileid"
	"github.com/somefunprojects/kaagaz/port"
)

// Opening a file that does not exist yet leaves Document.Entry empty. After
// the user saves it (landing of ours), the document's Entry is never refreshed
// from disk, so Entry() stays empty.
func TestZZNeon3R102IDNewFileSaveRefreshesEntry(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt")

	if err := w.Open(s.h, "new.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()

	tab := w.tabs["new.go"]
	if tab == nil {
		t.Fatalf("new.go did not open: %q", stripNames(w))
	}
	w.Event(s.h, port.PasteEvent{Text: "package main\n"})
	if !tab.doc.Modified() {
		t.Fatal("paste did not modify new.go")
	}
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()

	want, ok := fileid.EntryOf(filepath.Join(top, "new.go"))
	if !ok {
		t.Fatal("EntryOf(new.go) failed after save")
	}
	got, ok := tab.doc.Entry()
	if !ok || got != want {
		t.Fatalf("Document.Entry() after saving new file = %+v (%v), want %+v (true)", got, ok, want)
	}
}
