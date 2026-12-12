package view

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Last review of rule W. Two SMALLs: the safe direction (nothing
// is written), but a question that is false, on paths editor saves on the
// first press.

// A tab with nothing unsaved; its folder is replaced (a branch switch that
// drops and remakes it). The look follows the path and the new file's text
// is brought in whole: the tab shows the path's file, unmodified. Base
// stays the old folder's entry (a look or a merge never moves it), so the
// first cmd-S after typing is refused with "this tab's text was read from
// P, and P now leads to another file" (the same path twice), and SaveAll
// or the close modal can never save the tab. R109: "a tab with nothing
// unsaved follows the path silently".
func TestZZRWFCleanTabThatTookThePathsFileIsRefusedOnItsFirstSave(t *testing.T) {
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
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "mine other\n" {
		sv, why := d.Status()
		t.Errorf("the first cmd-S did not write the file the tab shows: %q (%v %q)", got, sv, why)
	}
}

// rwfUnknownStore: its first Replace lands and answers "unknown outcome".
type rwfUnknownStore struct {
	filestore.Local
	n int
}

func (s *rwfUnknownStore) Replace(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	s.n++
	res, err := s.Local.Replace(ctx, name, expect, hash, data, opt)
	if s.n == 1 && err == nil {
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	return res, err
}

// A tab with no base creates its file; the store's answer is lost (unknown
// outcome) and the look finds the save's bytes there: saved, as R106 says.
// That landing does not set base (only write's own success does), so the
// next cmd-S is an exclusive create again and is refused: "is not the file
// this tab read its text from (something is at the name)", of the file
// this tab made a moment ago.
func TestZZRWFOwnCreateOfUnknownOutcomeIsAskedAboutAtTheNextSave(t *testing.T) {
	st := &rwfUnknownStore{Local: filestore.Local{Poll: time.Hour}}
	_, p, d := nbOpen(t, st)
	d.Save(false)
	d.WaitSave()
	d.CheckDisk()
	d.WaitSave()
	if sv, why := d.Status(); sv != SaveSaved || d.Modified() || readFile(t, p) != "mine\n" {
		t.Fatalf("premise: the create landed and is known saved: %v %q", sv, why)
	}
	r39Type(t, d, "mine", "more ")
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "more mine\n" || d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("the save after the tab's own create was refused: %q (%v %q)", got, sv, why)
	}
}
