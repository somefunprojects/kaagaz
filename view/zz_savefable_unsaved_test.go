package view

// Independent save review (R42 ladder step 2). Finding 5.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A cmd-S that met the file gone is not done, and soon nothing says so.
//
// A plain process replaces the file the slow way: remove, work, create (a
// checkout, a generator). The person presses cmd-S while the file is gone.
// The save is refused with the question "deleted; not saved" (Document.write).
// A moment later the process creates the file; the look takes that for an
// ordinary change, the merge brings it in and sets the state to idle with
// the note "agent changed ...". The person's save never happened and the
// strip no longer says so: no SaveFailed, no question, only the modified
// dot, which was there before the key was pressed.
//
// Nothing is lost while the editor stays open; the person believes cmd-S
// worked. Either the save is done once the file is back (the person wins),
// or the strip keeps saying that the save was not done.
func TestZZSavefableSaveMetADeletedFileAndTheQuestionVanishes(t *testing.T) {
	sfSettle(t, 20*time.Millisecond, 2*time.Second)
	path := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, path, "one\ntwo\nthree\n")
	d := r39Open(t, path)
	r39Type(t, d, "two", "MINE ")

	if err := os.Remove(path); err != nil { // the process, step 1
		t.Fatal(err)
	}
	d.Save(false) // cmd-S, whether or not the poll has seen the file gone
	d.WaitSave()
	st, why := d.Status()
	if b, err := os.ReadFile(path); err == nil && strings.Contains(string(b), "MINE") {
		t.Skipf("the save created the file (state %d %q): the person won, nothing to show", st, why)
	}
	t.Logf("after cmd-S on the missing file: state %d %q", st, why)

	writeAside(t, path, "one\ntwo\nthree agent\n") // the process, step 2
	r39Until(t, d, "the new file is brought in", func() bool { return strings.Contains(r39Text(d), "three agent") })
	d.WaitSave()

	disk, _ := os.ReadFile(path)
	st, why = d.Status()
	saved := strings.Contains(string(disk), "MINE")
	says := st == SaveFailed || d.DiskConflict() || strings.Contains(why, "not saved")
	if !saved && !says {
		t.Errorf("cmd-S was pressed; the text is not on disk (%q) and nothing says the save was not done: state %d %q, note %q, modified %v",
			disk, st, why, d.MergeNote(), d.Modified())
	}
}
