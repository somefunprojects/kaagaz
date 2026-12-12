package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// SMALL (a tab that shows another file's bytes and says nothing).
//
// A clean tab that cannot be edited (its bytes are not valid text) whose
// folder is replaced (a branch switch). lookAway finds it quiet and calls
// follow, which returns at once for a read-only buffer: no reload, no
// question, and the look returns false. TryReload refuses a read-only
// document too. So the tab shows the old folder's bytes for as long as it
// is open, Status idle, though the path names a file of ordinary text now.
// R109: "a tab with nothing unsaved follows the path silently"; the state
// table has no row for a document that can neither follow nor be asked.
func TestZZSLFReadOnlyTabNeitherFollowsNorAsksWhenFolderReplaced(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "bad \xc3\x28 bytes\n")
	d, _ := slOpen(t, p)
	if d.ReadOnlyReason() == "" {
		t.Fatal("premise: opened read-only")
	}
	if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "OTHER\n")
	for range 10 {
		d.CheckDisk()
		d.MergeDisk(Agent)
		d.WaitSave()
		time.Sleep(10 * time.Millisecond)
	}
	sv, why := d.Status()
	if got := d.Buf.Snapshot().Text().String(); got != "OTHER\n" && !d.DiskConflict() {
		t.Fatalf("SMALL: a read-only tab shows the old folder's bytes and says nothing: buf=%q Status=(%v, %q) reload: %v", got, sv, why, d.TryReload())
	}
}
