package view

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Question (b): can "new, nothing read" be entered with text in the buffer
// that came from disk? Yes: a reload.
//
// A bound tab holds dir/a.go's text. The folder goes (a branch switch); the
// look asks "deleted". The person answers with a reload (cmd-alt-R, "the
// file's"): reloadFn reads by path, finds no folder, loads the empty text
// and calls commitBaseLocked(At{}, Entry{}): the document is unbound again
// (the note's state New, which the table says only an open enters). One
// undo brings the text of dir/a.go back: the buffer holds text read from a
// file, and the document has no identity for it.
//
// Another folder is then at the path. cmd-S: placeForSave says "no folder
// held", the entry sent is zero, the store's check is skipped, and R39's
// retry overwrites a file this tab never read. A bound tab in the same
// position (no reload and undo between) is asked the away question.
func TestZZSLF2ReloadOfAMissingFolderUnbindsAndUndoBringsDiskTextBack(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	p := filepath.Join(dir, "a.go")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "theirs\n")

	d, _ := slOpen(t, p)
	if !d.HeldAt().Valid() {
		t.Fatal("premise: the tab is bound at open")
	}

	dirOld := filepath.Join(top, "dirOld")
	if err := os.Rename(dir, dirOld); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	d.WaitSave()
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("premise: the look asks about the missing file: (%v, %q)", sv, why)
	}
	if err := d.TryReload(); err != nil {
		t.Fatalf("premise: the reload starts: %v", err)
	}
	d.WaitSave()
	if got := d.Buf.Snapshot().Text().String(); got != "" {
		t.Fatalf("premise: the reload loaded the absence: %q", got)
	}
	unbound := !d.HeldAt().Valid()
	if _, err := d.Hist.Undo(Human); err != nil {
		t.Fatal(err)
	}
	if got := d.Buf.Snapshot().Text().String(); got != "theirs\n" {
		t.Fatalf("premise: one undo brings the file's text back: %q", got)
	}
	r39Type(t, d, "theirs", "mine ")

	// Another folder is at the path now.
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "PRECIOUS\n")

	d.Save(false)
	d.WaitSave()

	if got := readFile(t, p); got != "PRECIOUS\n" {
		sv, why := d.Status()
		t.Fatalf("cmd-S wrote a file this tab never read: %s holds %q (the buffer's text was read from %s; unbound after the reload=%v); Status=(%v, %q) note=%q DiskConflict=%v",
			p, got, filepath.Join(dirOld, "a.go"), unbound, sv, why, d.SavedNote(), d.DiskConflict())
	}
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("the person is not asked: (%v, %q)", sv, why)
	}
}

// slf2FillDirs holds folders until the store refuses to hold one more
// (filestore.ErrTooManyDirs: the budget is half the open-file limit, 4096
// at most), and returns the release of all it took.
func slf2FillDirs(t *testing.T, top string) (release func()) {
	t.Helper()
	var held []filestore.At
	release = func() {
		for _, a := range held {
			a.Release()
		}
		held = nil
	}
	l := filestore.Local{}
	for i := range 5000 {
		dir := filepath.Join(top, fmt.Sprintf("fill%04d", i))
		if err := os.Mkdir(dir, 0o755); err != nil {
			release()
			t.Skipf("could not make folder %d: %v", i, err)
		}
		ctx, b := filestore.Bind(context.Background())
		if _, _, err := l.Read(ctx, filepath.Join(dir, "x")); err != nil {
			release()
			t.Skipf("could not read in folder %d: %v", i, err)
		}
		a, err := b.Take()
		if errors.Is(err, filestore.ErrTooManyDirs) {
			return release
		}
		if err != nil || !a.Valid() {
			release()
			t.Skipf("folder %d was not held: %v", i, err)
		}
		held = append(held, a)
	}
	release()
	t.Skip("the folder budget was not reached with 5000 folders")
	return nil
}

// Question (a): is there another way a document holds text with no base?
// Yes, one: bindLocked binds only when the read held a folder. When the
// store cannot hold one more (ErrTooManyDirs: readBound drops Take's error),
// the merge of an unbound tab still takes the file's text in by path, and
// records nothing of where it came from, though the read did say which
// directory entry it was (id.Entry, which is all the store's check under
// its lock needs; a reload in the same position does commit it). The save
// then goes by path with a zero entry, as before the fix.
//
// Not parallel: it fills the process's folder budget while it runs.
func TestZZSLF2UnboundTabMergedWhileNoFolderCanBeHeldWritesAnotherFolder(t *testing.T) {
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

	release := slf2FillDirs(t, top)
	defer release()
	slfBringIn(t, d, "theirs\n")
	if d.HeldAt().Valid() {
		t.Fatal("premise: the merge could not hold the folder")
	}
	r39Type(t, d, "theirs", "mine ")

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
	release()

	if got := readFile(t, p); got != "PRECIOUS\n" {
		sv, why := d.Status()
		t.Fatalf("cmd-S wrote a file this tab never read: %s holds %q (the tab read %s); Status=(%v, %q) note=%q DiskConflict=%v",
			p, got, filepath.Join(dirOld, "a.go"), sv, why, d.SavedNote(), d.DiskConflict())
	}
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("the person is not asked: (%v, %q)", sv, why)
	}
}
