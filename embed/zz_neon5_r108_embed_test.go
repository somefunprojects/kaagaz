// Promise A (R108): when a save is refused because the path no longer lands in
// the document's entry, the text stays in the buffer, unsaved.
package embed

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// When SaveAll refuses a save because dir was swapped to other (whose a.go
// happens to contain the same text as the edited buffer), Document.write's
// post-save look+merge reads other/a.go through entryStore (unguarded Read)
// and marks the document clean (clearing SaveFailure and Modified). A
// subsequent Editor.Close() then succeeds without ErrUnsaved, silently
// dropping the unsaved edit that never reached the original entry.
func TestZZNeon5R108EmbedSaveAllRefusalThenCloseLosesEdit(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dir", "a.go"), []byte("orig\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other", "a.go"), []byte("Xorig\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := newRig(t, Options{Root: dir})
	r.open("dir/a.go", Lines{})
	r.typeOK("X")

	// Swap dir -> other.
	if err := os.Rename(filepath.Join(dir, "dir"), filepath.Join(dir, "dir_orig")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(dir, "dir")); err != nil {
		t.Skip(err)
	}

	res, err := r.ed.SaveAll(context.Background())
	if err != nil {
		t.Fatalf("SaveAll error: %v", err)
	}
	if len(res) != 1 || res[0].Outcome != FileRefused {
		t.Fatalf("SaveAll outcome = %+v, want FileRefused", res)
	}
	// Close MUST refuse with ErrUnsaved because the save was refused!
	if err := r.ed.Close(); err == nil {
		t.Fatalf("Editor.Close() succeeded after refused SaveAll; unsaved edit to dir_orig/a.go was silently lost")
	}
}
