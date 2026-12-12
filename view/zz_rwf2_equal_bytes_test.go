package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Review re-check of rule W's last fix round (10d504c4e),
// open question (a).
//
// Fix 3 moves base only when a merge brings a DIFFERENT content in and
// leaves the buffer the file's whole text. Equal bytes never move it: the
// look finds the content it saw (lookLanded's SameContent) or the buffer's
// own bytes (cleanAsFileLocked), and neither touches base. That is the
// safe side of (a) (no file becomes base on a hash alone), and it leaves
// the false question of the last review standing wherever the path's new
// file holds the same bytes, which is what a branch switch away and back
// makes. SMALL each (nothing is written, the second cmd-S writes), but
// SaveAll and the close modal refuse such a tab for good (R109: they never
// answer), where editor saves on the first press.

func rwf2Looks(t *testing.T, d *Document) {
	t.Helper()
	for range 3 {
		d.CheckDisk()
		d.MergeDisk(Agent)
		d.WaitSave()
		time.Sleep(10 * time.Millisecond)
	}
}

// A clean tab; its folder goes and comes back holding the same bytes (git
// switch to a branch without the folder, and back). The tab follows the
// path (R109: silently), shows the path's file, unmodified, nothing asked.
// The first cmd-S after typing is refused: "this tab's text was read from
// P, and P now leads to another file".
func TestZZRWF2BranchSwitchAndBackThenFirstSaveIsRefused(t *testing.T) {
	for _, c := range []struct {
		name string
		look bool // a look while the folder is away (the watcher's)
	}{
		{"folder replaced by a copy between two looks", false},
		{"folder gone at one look, back at the next", true},
	} {
		t.Run(c.name, func(t *testing.T) {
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
			if c.look {
				rwf2Looks(t, d)
			}
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			writeAside(t, p, "base\n")
			rwf2Looks(t, d)
			if sv, why := d.Status(); d.DiskConflict() || d.Modified() {
				t.Fatalf("premise: a clean tab on the same bytes is asked nothing: %v %q modified=%v", sv, why, d.Modified())
			}
			r39Type(t, d, "base", "mine ")
			d.Save(false)
			d.WaitSave()
			if got := readFile(t, p); got != "mine base\n" {
				sv, why := d.Status()
				t.Errorf("the first cmd-S after a branch switch and back did not write: %q (%v, %q)", got, sv, why)
			}
			if got := readFile(t, filepath.Join(top, "dirOld", "a.go")); got != "base\n" {
				t.Fatalf("the save wrote the folder that was moved away: %q", got)
			}
		})
	}
}

// The same through SaveAll (what the close modal's save runs): it never
// answers a question, so the tab cannot be saved by it at all.
func TestZZRWF2BranchSwitchAndBackThenSaveAllNeverWrites(t *testing.T) {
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
	writeAside(t, p, "base\n")
	rwf2Looks(t, d)
	if d.DiskConflict() || d.Modified() {
		t.Fatal("premise: a clean tab on the same bytes is asked nothing")
	}
	r39Type(t, d, "base", "mine ")
	for range 3 {
		d.SaveNoConflict()
		d.WaitSave()
		d.CheckDisk()
		d.WaitSave()
	}
	if got := readFile(t, p); got != "mine base\n" {
		sv, why := d.Status()
		t.Fatalf("three SaveAll never wrote a tab nobody was asked about before: %q (%v, %q)", got, sv, why)
	}
}

// A new file's tab, empty and clean. An empty file appears at its name (a
// touch, an agent's create). The look marks the tab clean as the file
// (the buffer's own bytes), with no base (fix 2), so the first cmd-S
// after typing finds "something at the name" and asks, where a file that
// appears holding any OTHER text is merged in and saves on the first press
// (fix 3).
func TestZZRWF2EmptyFileAppearsAtANewTabsNameThenFirstSaveIsRefused(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(top, "new.go")
	d, _ := slOpen(t, p)
	writeAside(t, p, "")
	rwf2Looks(t, d)
	if d.DiskConflict() || d.Modified() {
		sv, why := d.Status()
		t.Fatalf("premise: an empty tab on an empty file is asked nothing: %v %q", sv, why)
	}
	r39Type(t, d, "", "mine\n")
	d.Save(false)
	d.WaitSave()
	if got := readFile(t, p); got != "mine\n" {
		sv, why := d.Status()
		t.Fatalf("the first cmd-S did not write: %q (%v, %q)", got, sv, why)
	}
}
