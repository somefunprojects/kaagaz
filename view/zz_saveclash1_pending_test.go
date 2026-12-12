package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Review rv/saveclash-r1 (BIG): writesBackLocked's new "!d.askingLocked()"
// branch has no !d.ext.pending guard, and a landed save never clears
// d.answered (or bumps d.question). After ANY answered question in the tab's
// lifetime (even one whose save succeeded cleanly), a later normal pending
// agent text write sets d.ext.pending=true and d.diskRead=true while
// d.answered==d.question still holds. writesBackLocked then fires before
// nothingOfYoursLocked, returning changedNotSaved instead of nothingOfYours
// and never calling bringInLocked to bring the agent's text change in.
func TestZZSaveclash1PendingAgentTextAfterAnsweredQuestionBringsIn(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\n")
	d := fabOpen(t, p, buffer.Options{})

	// Step 1: raise and answer a question cleanly (agent deletes, person edits and saves).
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if !d.DiskConflict() {
		t.Fatal("premise: deletion was not seen as a disk conflict")
	}
	fabType(t, d, "two", "x")
	if !d.Save(false) {
		t.Fatal("premise: answer save did not start")
	}
	d.WaitSave()
	if d.Modified() || d.DiskConflict() || d.SaveFailure() != "" {
		st, why := d.Status()
		t.Fatalf("premise: tab not clean after answered save: mod=%v conflict=%v fail=%q status=(%v,%q)",
			d.Modified(), d.DiskConflict(), d.SaveFailure(), st, why)
	}

	// Step 2: later, an agent writes ordinary text while the tab is clean.
	agent := "one\nxtwo\nthree by the agent\n"
	fabWrite(t, p, agent)
	d.CheckDisk()
	if !d.CanMergeDisk() {
		t.Fatal("premise: pending agent text write is not mergeable")
	}

	// Step 3: cmd-S on the clean tab must refuse with nothingOfYours and start
	// bringing the agent's text change in (A's promise 1), never changedNotSaved.
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)
	ok, why := d.saveSaying(false)
	if ok {
		t.Fatal("clean cmd-S over a pending agent write started a save")
	}
	if why != nothingOfYours {
		t.Errorf("clean cmd-S over pending agent text: why = %q, want %q", why, nothingOfYours)
	}
	d.WaitSave()
	if got := fabDisk(t, p); got != agent {
		t.Fatalf("disk changed: %q, want %q", got, agent)
	}
	if got := fabText(d); got != agent {
		t.Errorf("cmd-S did not bring the pending agent text change in: buffer %q, want %q", got, agent)
	}
	if n := d.MergeNote(); !strings.Contains(n, "agent changed line 3") {
		t.Errorf("merge note = %q, want agent changed line 3", n)
	}
}
