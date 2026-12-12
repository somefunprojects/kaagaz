// Promise A (R108): when a save is refused because the path no longer lands in
// the document's entry, the text stays in the buffer, unsaved, and retrying
// after fixing the path writes the user's text cleanly to the original entry.
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// After entryStore.Replace refuses a save because dir was swapped to other,
// Document.write calls d.look(afterOther) and d.end runs d.merge, which reads
// other/a.go through entryStore (unguarded Read) and merges other/a.go's text
// into the unsaved buffer. Retrying after restoring dir then writes other/a.go's
// text into dir/a.go.
func TestZZNeon5R108RefusedSaveMustNotMergeOtherFileIntoBuffer(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "dir/a.go", "other/a.go")
	orig := "line1\nline2\nline3\nline4\n"
	other := "line1\nline2\nline3\nFROM_OTHER_FILE\n"
	if err := os.WriteFile(filepath.Join(top, "dir", "a.go"), []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "other", "a.go"), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}

	s.open("dir/a.go")
	tab := w.tabs["dir/a.go"]
	w.Event(s.h, port.PasteEvent{Text: "MY_EDIT_"})
	wantBuf := "MY_EDIT_" + orig
	if got := tab.doc.Buf.Snapshot().Text().String(); got != wantBuf {
		t.Fatalf("buffer before save = %q, want %q", got, wantBuf)
	}

	// Swap dir -> other.
	if err := os.Rename(filepath.Join(top, "dir"), filepath.Join(top, "dir_orig")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Skip(err)
	}

	// Refused save.
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()

	if why := tab.doc.SaveFailure(); !strings.Contains(why, "not saved") {
		t.Fatalf("expected refusal, got SaveFailure=%q", why)
	}
	if got := tab.doc.Buf.Snapshot().Text().String(); got != wantBuf {
		t.Fatalf("refused save mutated buffer with swapped file's content: got %q, want %q", got, wantBuf)
	}

	// Restore original dir and retry save.
	if err := os.Remove(filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(top, "dir_orig"), filepath.Join(top, "dir")); err != nil {
		t.Fatal(err)
	}
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()

	gotDisk, err := os.ReadFile(filepath.Join(top, "dir", "a.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotDisk) != wantBuf {
		t.Fatalf("retry after fixing path wrote %q, want %q", gotDisk, wantBuf)
	}
}

// When the swapped target other/a.go happens to hold text matching the user's
// unsaved buffer, the refused save's post-save look+merge reads other/a.go and
// calls markSavedIfSame, clearing tab.doc.Modified() even though the save was
// refused and the original entry was never written.
func TestZZNeon5R108RefusedSaveToMatchingOtherFileClearsModified(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "dir/a.go", "other/a.go")
	if err := os.WriteFile(filepath.Join(top, "dir", "a.go"), []byte("orig\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "other", "a.go"), []byte("EDITEDorig\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	s.open("dir/a.go")
	tab := w.tabs["dir/a.go"]
	w.Event(s.h, port.PasteEvent{Text: "EDITED"})

	if err := os.Rename(filepath.Join(top, "dir"), filepath.Join(top, "dir_orig")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(top, "dir")); err != nil {
		t.Skip(err)
	}

	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()

	if why := tab.doc.SaveFailure(); !strings.Contains(why, "not saved") {
		t.Fatalf("refused save wiped SaveFailure by reading swapped other/a.go: SaveFailure=%q Modified=%v CloseState=%+v", why, tab.doc.Modified(), tab.doc.CloseState())
	}
	if !tab.doc.Modified() {
		t.Fatalf("refused save cleared Modified() by reading swapped other/a.go; original dir_orig/a.go was never saved")
	}
}

// After a save is refused because a.go was replaced by a dangling symlink,
// Document.write's post-save look reads through the dangling symlink, sees
// !id.Exists, and sets DiskConflict ("deleted on disk"). Fixing the path back
// to the original entry and retrying SaveDocs (SaveAll) then still fails with
// FileRefused ("deleted on disk") instead of saving.
func TestZZNeon5R108RefusedSaveDanglingLinkBlocksSaveAllRetryAfterFix(t *testing.T) {
	w, s, top := newCrumbs(t, true, "", "zz.txt", "zz.txt", "dir/a.go")
	aPath := filepath.Join(top, "dir", "a.go")
	backup := filepath.Join(top, "dir", "a.go.bak")
	if err := os.WriteFile(aPath, []byte("orig\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	s.open("dir/a.go")
	tab := w.tabs["dir/a.go"]
	w.Event(s.h, port.PasteEvent{Text: "edited\n"})

	// Replace a.go with a dangling symlink.
	if err := os.Rename(aPath, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("does-not-exist.go", aPath); err != nil {
		t.Skip(err)
	}

	// Refused save.
	tab.doc.Save(false)
	tab.doc.WaitSave()
	s.settle()
	if why := tab.doc.SaveFailure(); !strings.Contains(why, "not saved") {
		t.Fatalf("expected refusal, got %q", why)
	}

	// Fix the path back to the original entry and immediately retry SaveDocs.
	if err := os.Remove(aPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup, aPath); err != nil {
		t.Fatal(err)
	}
	res := w.SaveDocs(t.Context(), []*view.Document{tab.doc})
	if len(res) != 1 || res[0].Outcome != FileSaved {
		t.Fatalf("SaveDocs retry after fixing path failed: %+v", res)
	}
}
