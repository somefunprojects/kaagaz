package view

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Restated after independent review of rule W (2026-12-03):
//
//	TestR109CloseDuringSaveNeverLandsInAnotherFolder: its hook store hides
//	Local's exclusive create, and a new file's tab now has no base (it
//	read no file), so its first cmd-S asks. Restated with the hook store
//	saying what it wraps can do; the promise is unchanged.
//	TestZZRWLookAfterBaseMismatchRefusalWipesAwayAnswer: its route to the
//	mismatch (a clean tab that took the path's file whole) now moves base
//	to that file, so no question comes. Restated with the mismatch forced;
//	the promise is unchanged: a look does not wipe the armed answer.

type rwExclHookStore struct{ *r109HookStore }

func (rwExclHookStore) CreatesExclusively() bool { return true }

func TestRuleWRestatedCloseDuringSaveNeverLandsInAnotherFolder(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"dir1", "dir2"} {
		if err := os.Mkdir(filepath.Join(top, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(top, "dir2", "x.go"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hs := &r109HookStore{Store: filestore.Local{}}
	st := rwExclHookStore{hs}
	n1 := filepath.Join(top, "dir1", "new.go")
	d, err := OpenDocument(context.Background(), st, n1, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !d.HeldAt().Valid() {
		t.Fatal("a new file in an existing folder holds no folder")
	}
	r39Type(t, d, "", "mine\n")
	var d2 *Document
	hs.onReplace = func() {
		d.releaseAt() // Close's release, under the running save
		var err error
		d2, err = OpenDocument(context.Background(), st, filepath.Join(top, "dir2", "x.go"), buffer.Options{})
		if err != nil {
			t.Error(err)
		}
	}
	d.Save(false)
	d.WaitSave()
	d.Close()
	if d2 != nil {
		d2.Close()
	}
	if _, err := os.Stat(filepath.Join(top, "dir2", "new.go")); err == nil {
		t.Fatal("the save of dir1/new.go landed in dir2")
	}
	if got, err := os.ReadFile(n1); err != nil || string(got) != "mine\n" {
		t.Fatalf("dir1/new.go = %q, %v; want the save", got, err)
	}
}

func TestRuleWRestatedLookAfterBaseMismatchKeepsTheAnswer(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "a.go")
	writeAside(t, p, "base\n")
	d, err := OpenDocument(context.Background(), filestore.Local{Poll: time.Hour}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.mu.Lock()
	d.base.entry.Name += ".moved" // the held folder's file is not base's
	d.mu.Unlock()
	r39Type(t, d, "base", "mine ")
	d.Save(false)
	d.WaitSave()
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("premise: asked after cmd-S #1: (%v, %q)", sv, why)
	}
	if readFile(t, p) != "base\n" {
		t.Fatal("premise: the refused save wrote")
	}
	d.CheckDisk()
	d.WaitSave()
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Errorf("the look wiped the away question: (%v, %q)", sv, why)
	}
	rwCutAnswerCreates(t, d, p, "mine base\n")
}

// rwCutAnswerCreates: the file at p goes, and the next cmd-S, the answer
// (an exclusive create under the cut), writes want. Were the answer's arm
// lost, that cmd-S would be an ordinary save of a tab whose folder holds
// another file than its base's: asked, nothing written.
func rwCutAnswerCreates(t *testing.T, d *Document, p, want string) {
	t.Helper()
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.Save(false)
	d.WaitSave()
	if got, err := os.ReadFile(p); err != nil || string(got) != want {
		sv, why := d.Status()
		t.Fatalf("the answer did not create: %q, %v (%v, %q)", got, err, sv, why)
	}
}

// The same promise by a real route to the mismatch (the manager's round 3,
// remade for the cut): a tab with unsaved text whose folder was replaced
// holding a file of the same name; a discard's reload follows the path to
// the new folder, and the discard is undone before it commits. The tab
// keeps its text, holds the new folder, and its base is still the old
// one's file. cmd-S asks; a look leaves the question and its answer
// standing; the answer creates once nothing is at the path.
func TestRuleWLookAfterAnUndoneDiscardKeepsTheAnswer(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "base\n")
	d, _ := slOpen(t, p)
	r39Type(t, d, "base", "mine ")
	if err := os.Rename(dir, filepath.Join(top, "dirOld")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "base\n")
	d.Discard()
	d.Undiscard()
	d.WaitSave()
	if got := d.Buf.Snapshot().Text().String(); got != "mine base\n" {
		t.Fatalf("premise: the undo of the discard kept the text: %q", got)
	}
	d.mu.Lock()
	mismatch := d.at.Valid() && !d.baseHeldLocked()
	d.mu.Unlock()
	if !mismatch {
		t.Skip("premise: the discard's reload did not follow the path (no mismatch by this route)")
	}
	d.Save(false) // asked: the text was read from the old folder
	d.WaitSave()
	if !d.DiskConflict() || readFile(t, p) != "base\n" {
		sv, why := d.Status()
		t.Fatalf("premise: cmd-S asks and writes nothing: (%v, %q)", sv, why)
	}
	d.CheckDisk()
	d.WaitSave()
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Errorf("the look wiped the away question: (%v, %q)", sv, why)
	}
	rwCutAnswerCreates(t, d, p, "mine base\n")
	if got := readFile(t, filepath.Join(top, "dirOld", "a.go")); got != "base\n" {
		t.Fatalf("the old folder's file was written: %q", got)
	}
}
