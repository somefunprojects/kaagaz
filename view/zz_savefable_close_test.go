package view

// Independent save review (R42 ladder step 2). Finding 1.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The person types, an agent's process writes the file, and while that
// change is being brought in (a merge is in flight for at least settleRead)
// the person presses cmd-S and then closes the file (cmd-W, cmd-Q: a clean
// exit, not a crash).
//
// Save answers true: the save is queued behind the merge (Document.save,
// "started when that ends"). Close promises "a save that is still running
// is waited for: a clean exit finishes the person's save". But Document.end
// starts the queued save only if the document is not closed, so the save is
// dropped without a word and the typed text is on no disk.
//
// Loss: everything typed since the last save, after an accepted cmd-S and a
// clean close. Not a crash (R43 does not cover it). The window is every
// merge and every look after a save, so most of the time an agent is
// writing the file.
func TestZZSavefableSaveQueuedBehindAMergeIsDroppedByClose(t *testing.T) {
	sfSettle(t, 300*time.Millisecond, 2*time.Second) // a merge takes 300 ms: room to press two keys
	path := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, path, "one\ntwo\nthree\n")
	d := r39Open(t, path)

	r39Type(t, d, "two", "TYPED BY THE PERSON ")
	writeAside(t, path, "one\ntwo\nthree agent\n") // a plain process
	r39Until(t, d, "the merge is in flight", d.Busy)

	if !d.Save(false) { // cmd-S
		t.Fatal("cmd-S was refused; the test wants the queued save")
	}
	d.Close() // cmd-W / cmd-Q: returns when nothing is in flight

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "TYPED BY THE PERSON") {
		st, why := d.Status()
		t.Errorf("cmd-S was accepted (Save reported true), then the file was closed cleanly: the typed text is not on disk.\nfile %q\nbuffer %q\nstate %d %q", got, r39Text(d), st, why)
	}
}

// The same with the look that follows a save: cmd-S, typing, cmd-S again
// while the first save looks at the file, close.
func TestZZSavefableSaveQueuedBehindALookIsDroppedByClose(t *testing.T) {
	sfSettle(t, 300*time.Millisecond, 2*time.Second)
	path := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, path, "one\ntwo\nthree\n")
	d := r39Open(t, path)

	r39Type(t, d, "two", "FIRST ")
	d.Save(false)
	// an agent writes right after the save: the save's own end brings that
	// in (Document.end), still in flight
	r39Until(t, d, "the first save is written", func() bool {
		b, _ := os.ReadFile(path)
		return strings.Contains(string(b), "FIRST")
	})
	writeAside(t, path, "one\nFIRST two\nthree agent\n")
	time.Sleep(20 * time.Millisecond)
	r39Type(t, d, "one", "SECOND ")
	if !d.Busy() {
		t.Skip("the save ended before the agent's write was seen; nothing in flight to queue behind")
	}
	if !d.Save(false) {
		t.Skip("cmd-S was not queued (the first save's write was still running)")
	}
	d.Close()
	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), "SECOND") {
		t.Errorf("the second cmd-S was accepted, then a clean close: SECOND is not on disk; file %q", got)
	}
}
