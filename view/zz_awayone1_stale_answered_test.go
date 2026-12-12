package view

import (
	"os"
	"strings"
	"testing"
)

// Review rv/awayone-r1 (BIG, regression vs b7d4a60bb): deleting !d.diskRead from
// writesBackLocked exposes stale d.answered == d.question left behind by an
// earlier question whose save SUCCEEDED (write's err == nil clears d.diskRead
// but never resets d.answered or bumps d.question). If any later save on the
// healthy, unchanged file fails (e.g. transient I/O error), writesBackLocked
// falsely returns changedNotSaved on the clean tab, so CleanRefusal() and
// SaveFailure() falsely claim "Changed on disk", SaveOwed() stays true, and
// cmd-S refuses after the store recovers even though the disk never changed.
func TestZZAwayone1SucceededAnswerThenLaterIOErrorRefusesCleanAsChanged(t *testing.T) {
	d, ed, st := revsaveOpen(t)

	// Step 1: agent deletes file -> dirty tab answers -> save SUCCEEDS.
	// d.answered == d.question (1 == 1) remains set; d.diskRead is false.
	if err := os.Remove(d.Path); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if !d.DiskConflict() {
		t.Fatal("premise: deletion not seen")
	}
	ed.TextInput().ReplaceText(0, 0, "v1 ")
	if !d.Save(false) {
		t.Fatal("premise: answer save did not start")
	}
	d.WaitSave()
	if d.Modified() || d.DiskConflict() || d.SaveFailure() != "" {
		t.Fatalf("premise: answer save did not land cleanly: mod=%v conflict=%v failure=%q",
			d.Modified(), d.DiskConflict(), d.SaveFailure())
	}

	// Step 2: later, on the completely unchanged file, a save hits a transient
	// I/O error (disk never changed), then the store recovers.
	st.gone = true
	if !d.Save(false) {
		t.Fatal("premise: second save did not start")
	}
	d.WaitSave()
	st.gone = false
	if d.Modified() || d.DiskConflict() {
		t.Fatalf("premise: tab should be clean with no disk conflict: mod=%v conflict=%v",
			d.Modified(), d.DiskConflict())
	}

	// Disk never changed since Step 1: CleanRefusal must be "", SaveFailure must
	// not claim "Changed on disk", and cmd-S must not refuse as changedNotSaved.
	if got := d.CleanRefusal(); got != "" {
		t.Errorf("CleanRefusal() on unchanged file = %q, want empty", got)
	}
	if why := d.SaveFailure(); strings.Contains(why, "Changed on disk") {
		t.Errorf("SaveFailure() on unchanged file falsely claims Changed on disk: %q", why)
	}
	ok, refusal := d.saveSaying(false)
	d.WaitSave()
	if !ok || refusal != "" {
		t.Errorf("cmd-S on unchanged file refused after store recovered: ok=%v refusal=%q", ok, refusal)
	}
}

// Review rv/awayone-r1 (SMALL, regression vs b7d4a60bb): deleting !d.ext.pending
// from writesBackLocked breaks bring-in of pending agent text when a dirty
// answer to "deleted" failed (leaving d.answered == d.question and d.saveFailed
// set), the store recovered, an agent wrote new text to the file (CheckDisk
// sets d.ext.pending = true), and the person undid back to clean before pressing
// cmd-S. On b7d4a60bb cmd-S refused with nothingOfYours and brought the agent's
// text into the buffer; here writesBackLocked intercepts it with changedNotSaved
// and skips bringInLocked, leaving the buffer stale.
func TestZZAwayone1FailedAnswerPendingAgentWriteNotBroughtInOnCleanSave(t *testing.T) {
	oldRead, oldCut := settleRead, settleCut
	settleRead = 0
	settleCut = 0
	t.Cleanup(func() { settleRead, settleCut = oldRead, oldCut })

	d, ed, st := revsaveOpen(t)
	if err := os.Remove(d.Path); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	if !d.DiskConflict() {
		t.Fatal("premise: deletion not seen")
	}

	// Dirty answer to "deleted" fails with transient I/O error.
	ed.TextInput().ReplaceText(0, 0, "x")
	st.gone = true
	if !d.Save(false) {
		t.Fatal("premise: answer save did not start")
	}
	d.WaitSave()
	if d.SaveFailure() == "" {
		t.Fatal("premise: answer save did not fail")
	}
	st.gone = false

	// Agent creates the file with new content; look marks ext.pending = true.
	const agentText = "agent wrote new file\n"
	writeAside(t, d.Path, agentText)
	d.CheckDisk()

	// Person undoes back to clean and presses cmd-S before any frame MergeDisk.
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() {
		t.Fatal("premise: undo did not return tab to clean")
	}

	ok, refusal := d.saveSaying(false)
	d.WaitSave()
	if ok {
		t.Fatal("clean cmd-S over pending agent write must refuse")
	}
	if refusal != nothingOfYours {
		t.Errorf("clean cmd-S refusal = %q, want %q", refusal, nothingOfYours)
	}
	if got := r39Text(d); got != agentText {
		t.Errorf("pending agent text was not brought in on clean cmd-S: buffer=%q, want %q", got, agentText)
	}
}
