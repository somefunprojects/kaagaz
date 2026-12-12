package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Review re-check of rule W's last fix round (10d504c4e),
// open question (b): can the answer to fix 1's question write somewhere
// other than what the question showed?

// rwf2NewTabFolderGone: a new file's tab (no base) in a folder it holds,
// text typed, the folder removed, cmd-S pressed once. The question
// says the folder was removed and "Save again to write it to P".
func rwf2NewTabFolderGone(t *testing.T) (d *Document, top, dir, p string) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(top, "dir")
	p = filepath.Join(dir, "new.go")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	d, _ = slOpen(t, p)
	r39Type(t, d, "", "mine\n")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	d.Save(false)
	d.WaitSave()
	_, why := d.Status()
	if !d.DiskConflict() || !strings.Contains(why, "removed or replaced") {
		t.Fatalf("premise: cmd-S #1 asks about the removed folder: %q", why)
	}
	return d, top, dir, p
}

// The person is asked about a REMOVED folder. Before they answer, the
// folder is back with a file at the name (the branch switched back, an
// agent wrote it). No look has run, so the question on screen still says
// "removed". The second cmd-S, the answer, reads the path as it is now and
// writes over that file: a document with no base wrote a path that held
// something, not by an exclusive create and under a question that never
// said a file was there. Rule W: "with no base, the save writes only by an
// exclusive create; anything at the path asks".
func TestZZRWF2AnswerToRemovedFolderWritesOverAFileThatAppeared(t *testing.T) {
	d, _, dir, p := rwf2NewTabFolderGone(t)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "theirs, never read by this tab\n")
	_, asked := d.Status()

	d.Save(false) // the answer
	d.WaitSave()
	if got := readFile(t, p); got != "theirs, never read by this tab\n" {
		t.Fatalf("a tab with no base wrote over a file it never read (%q), answering a question that said only: %q", got, asked)
	}
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("the file at the path is not asked about: (%v, %q)", sv, why)
	}
}

// The same question; before the answer the folder's name becomes a link to
// another folder that holds a file of that name. The question shows the
// path under dir; the answer writes other/new.go over text nobody read.
func TestZZRWF2AnswerToRemovedFolderWritesThroughALinkPutThere(t *testing.T) {
	d, top, dir, _ := rwf2NewTabFolderGone(t)
	other := filepath.Join(top, "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, filepath.Join(other, "new.go"), "theirs, in another folder\n")
	if err := os.Symlink(other, dir); err != nil {
		t.Fatal(err)
	}
	_, asked := d.Status()

	d.Save(false) // the answer
	d.WaitSave()
	if got := readFile(t, filepath.Join(other, "new.go")); got != "theirs, in another folder\n" {
		t.Fatalf("the answer wrote over %s (%q) through a link put at the folder's name; the question said only: %q", filepath.Join(other, "new.go"), got, asked)
	}
}

// The control: the folder stays gone. The answer makes it and writes; and
// what it says when it cannot (a dangling link at the folder's name) names
// a reason, not "<nil>".
func TestZZRWF2AnswerToRemovedFolderMakesItOrSaysWhy(t *testing.T) {
	t.Run("gone: made and written", func(t *testing.T) {
		d, _, _, p := rwf2NewTabFolderGone(t)
		d.Save(false)
		d.WaitSave()
		if got, err := os.ReadFile(p); err != nil || string(got) != "mine\n" {
			sv, why := d.Status()
			t.Fatalf("the answer did not write: %q, %v (%v, %q)", got, err, sv, why)
		}
		d.CheckDisk()
		d.WaitSave()
		if d.DiskConflict() || d.Modified() {
			sv, why := d.Status()
			t.Fatalf("after the answer wrote: (%v, %q) modified=%v", sv, why, d.Modified())
		}
	})
	t.Run("a dangling link there: refused with a reason", func(t *testing.T) {
		d, top, dir, _ := rwf2NewTabFolderGone(t)
		if err := os.Symlink(filepath.Join(top, "nowhere"), dir); err != nil {
			t.Fatal(err)
		}
		d.Save(false)
		d.WaitSave()
		if _, err := os.Stat(filepath.Join(top, "nowhere")); err == nil {
			t.Fatal("the answer made the folder a dangling link pointed at")
		}
		_, why := d.Status()
		if strings.Contains(why+d.SaveFailure(), "<nil>") {
			t.Fatalf("the refusal gives no reason: %q | %q", why, d.SaveFailure())
		}
	})
}
