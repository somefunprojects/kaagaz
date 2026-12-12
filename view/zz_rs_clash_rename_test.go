package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// BIG: awayLocked in 41e01c738 treats any unarmed look with d.away == p and
// d.awayAnswerLocked() as the same standing question. When a clashing reopen
// fails to save (placeForSave returns clashText, which does NOT offer "Save
// again: create..."), write calls awayLocked(awayPlace(), clashText, true),
// setting d.away = Moved and arming d.awayArmed. If that clashing folder is
// then renamed away (Moved) and replaced by an empty folder, the next
// CheckDisk matches d.away == Moved, leaves clashText displayed, keeps
// d.awayArmed armed, and the next cmd-S creates the file in the new folder
// without ever asking to create it.
func TestZZRSClashArmedKeptAcrossFolderRenameAndCreatesWithoutAsking(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "line1\nline2\n")

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	// Person edits line 1.
	r39Type(t, d, "line1", "mine ")

	// Checkout 1 removes dir and recreates it with a clashing line 1.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "theirs\nline2\n")

	d.CheckDisk()
	d.MergeDisk(Agent)
	d.WaitSave()

	// cmd-S #1 hits p == Same && reopened -> refuses with clashText (Reload / Save As only).
	d.Save(false)
	d.WaitSave()
	sv, why := d.Status()
	if sv != SaveDiskChanged || !strings.Contains(why, "clash with your edits") {
		t.Fatalf("premise: expected clashText, got (%v, %q)", sv, why)
	}

	// Checkout 2 renames the clashing folder away (Moved, not Removed) and puts
	// an empty folder at dir.
	if err := os.Rename(dir, filepath.Join(top, "dir_clash")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Unarmed look sees p == Moved for the new empty folder: must disarm the
	// clashText arm and replace the stale clashText prompt.
	d.CheckDisk()
	sv, why = d.Status()
	if strings.Contains(why, "clash with your edits") {
		t.Errorf("CheckDisk after folder rename kept stale clashText (%v, %q) instead of asking about the new folder", sv, why)
	}

	// Because the person was never shown "Save again: create ...", cmd-S #2
	// must refuse and ask first, NOT silently create a.go in the new folder.
	d.Save(false)
	d.WaitSave()
	if _, err := os.Stat(p); err == nil {
		t.Fatalf("cmd-S #2 created %s under an armed clashText question that never offered Save again", p)
	}
}
