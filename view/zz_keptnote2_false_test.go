package view

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Review round 2 (rv/keptnote-r2): "overwrote agent change at lines N" said
// of bytes the save did not overwrite.

// BIG (daily): the agent deletes line 2; the merge takes the deletion (the
// person's unsaved typing is on line 4). After the merge the person edits
// line 1, the line just above the deleted one. The save writes "x one,
// three, mine four" over "one, three, four": the agent's deletion stays on
// disk, nothing of the agent's is overwritten, yet the note warns
// "overwrote agent change at lines 1". The line comparison counts an
// agent's deletion as met by any edit beside it (merge3.Kept's doubt),
// which for a merge note was a doubt and for a save note is a false claim.
func TestZZKeptnote2EditBesideAgentDeletionClaimsNoOverwrite(t *testing.T) {
	okSettle(t, 5*time.Millisecond)
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\nthree\nfour\n")
	d := fabOpen(t, p, buffer.Options{})
	fabType(t, d, "four", "mine ")
	fabWrite(t, p, "one\nthree\nfour\n") // the agent deletes line 2
	d.CheckDisk()
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: the merge did not start")
	}
	d.WaitSave()
	if got := fabText(d); got != "one\nthree\nmine four\n" {
		t.Fatalf("premise: buffer after the merge %q", got)
	}
	if n := d.MergeNote(); strings.Contains(n, "kept") {
		t.Fatalf("premise: the merge kept something: %q", n)
	}
	fabType(t, d, "one", "x ") // the person edits line 1 after the merge
	d.Save(false)
	d.WaitSave()
	if got := fabDisk(t, p); got != "x one\nthree\nmine four\n" {
		t.Fatalf("premise: disk %q", got)
	}
	if n := d.SavedNote(); strings.Contains(n, "overwrote agent change") {
		t.Errorf("saved note %q: the agent's deletion of line 2 is still on disk; nothing of the agent's was overwritten", n)
	}
}
