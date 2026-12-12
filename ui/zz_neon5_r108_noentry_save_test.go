// Promise A (R108): the editor never writes a file other than the entry as it
// resolved when the document was opened.
package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Opening a new file (not yet on disk) leaves doc.Entry unset because readFile
// only calls EntryOf when doc.OnDisk() is true. If the parent directory is
// swapped for a symlink to another directory (or the path is replaced by a
// symlink to another file) before save, entryStore.Replace skips the entry
// check and writes into the other directory/file.
func TestZZNeon5R108NewFileParentSwappedWritesOtherDir(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "dir/keep.go", "other/keep.go")
	if err := w.Open(s.h, "dir/new.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	tab := w.tabs["dir/new.go"]
	if tab == nil {
		t.Fatal("dir/new.go not open")
	}

	// Swap parent dir -> symlink to other.
	if err := os.Rename(filepath.Join(top, "dir"), filepath.Join(top, "dir_orig")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Skip(err)
	}

	w.Event(s.h, port.PasteEvent{Text: "brand new\n"})
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()

	if data, err := os.ReadFile(filepath.Join(top, "other", "new.go")); err == nil {
		t.Fatalf("save of new file after parent swap wrote into other/new.go: %q", data)
	}
	if tab.doc.SaveFailure() == "" {
		t.Fatalf("save of new file after parent swap succeeded instead of refusing")
	}
	if !tab.doc.Modified() {
		t.Fatalf("refused save did not keep text unsaved in buffer")
	}
}

// When an ancestor directory inside the workspace is execute-only (mode 0111,
// traversable but not listable), OpenDocument reads secret/sub/a.go cleanly,
// but fileid.EntryOf fails on ReadDir(secret) with EACCES, leaving doc.Entry
// empty. A subsequent symlink swap of secret/sub/a.go -> victim.go bypasses
// entryStore.Replace completely and overwrites victim.go.
func TestZZNeon5R108UnlistableAncestorBypassesEntryCheck(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores 0111 directory permissions")
	}
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "secret/sub/a.go", "victim.go")
	secretDir := filepath.Join(top, "secret")
	aPath := filepath.Join(top, "secret", "sub", "a.go")
	victimPath := filepath.Join(top, "victim.go")
	if err := os.WriteFile(aPath, []byte("from a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victimPath, []byte("victim\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secretDir, 0o111); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.Chmod(secretDir, 0o755) })

	s.open("secret/sub/a.go")
	tab := w.tabs["secret/sub/a.go"]
	if tab == nil {
		t.Fatal("secret/sub/a.go not open")
	}

	if err := os.Remove(aPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victimPath, aPath); err != nil {
		t.Skip(err)
	}

	w.Event(s.h, port.PasteEvent{Text: "OVERWRITTEN\n"})
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()

	gotVictim, err := os.ReadFile(victimPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotVictim) != "victim\n" {
		t.Fatalf("save with 0111 ancestor bypassed entry check and overwrote victim.go: got %q, want %q", gotVictim, "victim\n")
	}
	if tab.doc.SaveFailure() == "" {
		t.Fatalf("save after symlink swap succeeded instead of failing")
	}
}
