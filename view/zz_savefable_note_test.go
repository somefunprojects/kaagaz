package view

// Independent save review (R42 ladder step 2). Findings 3 and 4: the quiet
// note (R40(a)).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The note says the person's text was kept over the agent's change only
// until the agent writes the file again.
//
// The agent changes line 2, where the person has unsaved text: the person's
// line stays, the note says "your text kept over the agent's change at
// lines 2". The agent then writes again (its usual second edit, a moment
// later), changing line 5 too. The second merge compares with the file as
// last brought in, where line 2 is already the agent's, so it reports only
// line 5, and the note becomes "agent changed line 5": what stays on screen
// reads as a merge that took everything, while line 2 of the buffer is not
// the file's and the next cmd-S puts the person's line 2 over the agent's
// without a word (the saved note speaks only of changes "not brought in
// yet").
//
// Nothing the person typed is lost; the note stops being honest about what
// was dropped.
func TestZZSavefableKeptNoteIsReplacedByTheNextMerge(t *testing.T) {
	sfSettle(t, 5*time.Millisecond, 2*time.Second)
	path := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, path, "one\ntwo\nthree\nfour\nfive\n")
	d := r39Open(t, path)
	r39Type(t, d, "two", "MINE ")

	writeAside(t, path, "one\ntwo agent\nthree\nfour\nfive\n")
	r39Until(t, d, "the first change is looked at", func() bool { return strings.Contains(d.MergeNote(), "kept") })
	first := d.MergeNote()

	writeAside(t, path, "one\ntwo agent\nthree\nfour\nfive agent\n")
	r39Until(t, d, "the second change comes in", func() bool { return strings.Contains(r39Text(d), "five agent") })

	if got := r39Text(d); got != "one\nMINE two\nthree\nfour\nfive agent\n" {
		t.Fatalf("buffer %q", got)
	}
	disk, _ := os.ReadFile(path)
	if note := d.MergeNote(); !strings.Contains(note, "kept") {
		t.Errorf("line 2 of the buffer (%q) is still not the file's (%q): the agent's change there was dropped,\nbut the note no longer says so.\nnote after the first write:  %q\nnote after the second write: %q",
			"MINE two", strings.Split(string(disk), "\n")[1], first, note)
	}
}

// A note that says the editor is waiting for the file stays after the
// person's save has replaced that file: nothing is waited for.
//
// The agent's write looks cut short (here: it truncated the file), so the
// merge waits settleCut and says so. The person presses cmd-S: their text
// is written over it (R39) and the strip says saved. The merge note still
// reads "the file on disk looks cut short (still being written?); waiting
// before bringing it in", for as long as the file is not changed again.
func TestZZSavefableWaitingNoteStaysAfterTheSaveThatEndedTheWait(t *testing.T) {
	sfSettle(t, 5*time.Millisecond, 400*time.Millisecond)
	path := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, path, "one\ntwo\nthree\n")
	d := r39Open(t, path)
	r39Type(t, d, "two", "MINE ")

	writeAside(t, path, "") // a writer that truncated and has not written yet
	r39Until(t, d, "the merge waits", func() bool { return strings.Contains(d.MergeNote(), "waiting") })
	d.Save(false)
	d.WaitSave()
	if st, why := d.Status(); st != SaveSaved {
		t.Fatalf("save: state %d %q", st, why)
	}
	time.Sleep(3 * settleCut) // the wait's own timer has come and gone
	got, _ := os.ReadFile(path)
	if string(got) != "one\nMINE two\nthree\n" {
		t.Fatalf("file %q", got)
	}
	if note := d.MergeNote(); strings.Contains(note, "waiting") {
		st, _ := d.Status()
		t.Errorf("the file is the person's saved text (state %d, modified %v), nothing is pending, yet the note says %q", st, d.Modified(), note)
	}
}
