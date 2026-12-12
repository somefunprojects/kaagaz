package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// slfBringIn looks and merges until the buffer holds want (the merge reads
// twice, settleRead apart, before it believes a content).
func slfBringIn(t *testing.T, d *Document, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		d.CheckDisk()
		d.MergeDisk(Agent)
		d.WaitSave()
		if d.Buf.Snapshot().Text().String() == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("premise: the buffer never took %q in: %q", want, d.Buf.Snapshot().Text().String())
}

// BIG (a wrong-file write, no race needed: every step is sequential).
//
// A tab opened before its folder exists has no identity: base.at is invalid
// and base.entry is zero (a restored tab on a branch without that folder; an
// agent naming a file before it makes it). The folder and file then appear,
// and the look and the merge bring the file's text in BY PATH. Nothing calls
// commitBaseLocked there (rule B lists an open, a reload, a landed save, the
// answer and the ghost-equal case; the merge is not one), so the document
// has read its text from a file and still has no identity for it.
//
// The folder is then replaced (a branch switch: rm -r and recreate) and the
// person presses cmd-S. placeForSave returns "no folder held: the write
// binds one"; replaceFile sends r.base.entry, which is zero, so
// Local.Replace's check under lockTarget is skipped (`!expect.Entry.IsZero()
// && ...`); the hash differs, the store answers ErrChanged, and R39's "my
// text wins" loop reads the new file by path and overwrites it.
//
// Rule W: "a save writes bytes to a path only if, at the moment of writing,
// that path is still the file this document last read its text from". Here
// it last read dirOld/a.go and wrote dir/a.go, a file it never read, with
// only the note "overwrote unmerged disk changes".
func TestZZSLFUnboundTabWritesTheFolderThatReplacedTheOneItRead(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	p := filepath.Join(dir, "a.go")

	d, _ := slOpen(t, p) // dir does not exist yet
	if d.HeldAt().Valid() {
		t.Fatal("premise: no identity when the folder does not exist at open")
	}

	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "theirs\n")
	slfBringIn(t, d, "theirs\n")
	if d.Modified() {
		t.Fatal("premise: the tab is clean with the file's text")
	}
	r39Type(t, d, "theirs", "mine ")

	// The folder the text was read from goes; another is at the path.
	dirOld := filepath.Join(top, "dirOld")
	if err := os.Rename(dir, dirOld); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "PRECIOUS\n")

	d.Save(false)
	d.WaitSave()

	if got := readFile(t, p); got != "PRECIOUS\n" {
		sv, why := d.Status()
		t.Fatalf("BIG: cmd-S wrote a file this tab never read: %s holds %q (the tab read %s); Status=(%v, %q) note=%q DiskConflict=%v",
			p, got, filepath.Join(dirOld, "a.go"), sv, why, d.SavedNote(), d.DiskConflict())
	}
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("the person is not asked: (%v, %q)", sv, why)
	}
}

// The same tab, one look later (the watch's, about a second after the
// swap): the look reads the new folder's file by path and calls it a change
// to this document's file; the merge brings a stranger's text into the
// person's buffer, and the next cmd-S writes the mixture over it. A bound
// tab in the same position is asked the away question.
func TestZZSLFUnboundTabMergesTheFolderThatReplacedTheOneItRead(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	p := filepath.Join(dir, "a.go")

	d, _ := slOpen(t, p)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "one\ntwo\nthree\n")
	slfBringIn(t, d, "one\ntwo\nthree\n")
	r39Type(t, d, "one", "mine ")

	if err := os.Rename(dir, filepath.Join(top, "dirOld")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "one\ntwo\nPRECIOUS\n")

	for range 20 {
		d.CheckDisk()
		d.MergeDisk(Agent)
		d.WaitSave()
		time.Sleep(10 * time.Millisecond)
	}
	if got := d.Buf.Snapshot().Text().String(); got != "mine one\ntwo\nthree\n" {
		sv, why := d.Status()
		t.Fatalf("BIG: another folder's file was merged into the person's text: %q; Status=(%v, %q) DiskConflict=%v",
			got, sv, why, d.DiskConflict())
	}
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("the person is not asked: (%v, %q)", sv, why)
	}
}
