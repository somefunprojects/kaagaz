// Promise A (R108): reopen after a refused save when the parent directory was
// replaced with a new real directory of the same name.
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// When dir is renamed to dir_old and a brand-new directory dir with dir/a.go is
// created, saving the old tab is refused (different parent inode) and lookEntry
// tells the user "open it again to edit that file". Yet calling Open("dir/a.go")
// triggers recheck("dir/a.go"), which sees resolved relative name r == "dir/a.go"
// == name and returns without opening the new file.
func TestZZNeon5R108ReopenAfterParentDirReplacedWithNewDir(t *testing.T) {
	t.Skip("manager ruling 2026-11-26: known-open in R109 — reopening after the parent dir is replaced needs the old tab to give up its path key")
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "dir/a.go")
	if err := os.WriteFile(filepath.Join(top, "dir", "a.go"), []byte("old content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.open("dir/a.go")
	oldTab := w.tabs["dir/a.go"]
	w.Event(s.h, port.PasteEvent{Text: "unsaved\n"})

	// Replace dir with a new real directory of the same name.
	if err := os.Rename(filepath.Join(top, "dir"), filepath.Join(top, "dir_old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(top, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "dir", "a.go"), []byte("new content\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Save is refused (good).
	oldTab.doc.Save(false)
	oldTab.doc.WaitSave()
	s.settle()
	if why := oldTab.doc.SaveFailure(); !strings.Contains(why, "not saved") {
		t.Fatalf("expected refused save, got %q", why)
	}

	// Reopen dir/a.go as instructed.
	if err := w.Open(s.h, "dir/a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()

	foundNew := false
	for _, tab := range w.tabs {
		if tab != oldTab && tab.doc.Buf.Snapshot().Text().String() == "new content\n" {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatalf("reopening dir/a.go after parent dir replacement did not open the new file; tabs=%q msg=%q", stripNames(w), w.Message())
	}
}
