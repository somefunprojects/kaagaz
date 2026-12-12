package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Restated from TestZZRWFCleanTabThatTookThePathsFileIsRefusedOnItsFirstSave
// (view/zz_rwf_false_question_test.go), whose second half's premise is gone
// by the front's ruling amending R39 (1), 2026-12-10: after save all, the
// tab holds nothing unsaved, so the rewind on disk is an outside write a
// clean cmd-S never writes over. The first half is the original's, byte
// for byte. The promise the second half guarded stays: after a refused
// first save, a later save can still go through (the person types after
// the rewind, so there is something of theirs to save).
func TestRWFCleanTabThatTookThePathsFileRestated(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	p := filepath.Join(dir, "a.go")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "base\n")
	d, _ := slOpen(t, p)
	if err := os.Rename(dir, filepath.Join(top, "dirOld")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "other\n")
	for end := time.Now().Add(5 * time.Second); ; {
		d.CheckDisk()
		d.MergeDisk(Agent)
		d.WaitSave()
		if d.Buf.Snapshot().Text().String() == "other\n" && !d.Modified() {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("premise: the path's file never came in: %q", d.Buf.Snapshot().Text().String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if sv, why := d.Status(); d.DiskConflict() {
		t.Fatalf("premise: nothing is asked of a clean tab: %v %q", sv, why)
	}
	r39Type(t, d, "other", "mine ")

	d.SaveNoConflict() // save all
	d.WaitSave()
	if got := readFile(t, p); got != "mine other\n" {
		sv, why := d.Status()
		t.Errorf("save all did not write the file the tab shows: %q (%v %q)", got, sv, why)
	}
	writeAside(t, p, "other\n")
	d.CheckDisk()
	d.WaitSave()
	// the ruled behaviour: the clean tab's cmd-S does not write over the
	// outside write, and says so
	if ok, why := d.saveSaying(false); ok || why != nothingOfYours || readFile(t, p) != "other\n" {
		t.Errorf("clean cmd-S over the rewind: %v %q, disk %q", ok, why, readFile(t, p))
	}
	d.WaitSave()
	r39Type(t, d, "other", "mine ")
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "mine other\n" {
		sv, why := d.Status()
		t.Errorf("the first cmd-S did not write the file the tab shows: %q (%v %q)", got, sv, why)
	}
}
