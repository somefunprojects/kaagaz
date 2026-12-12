package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

const clashRefusal = "Came back in a new folder · not saved (no changes) · reload to take it"

// Review rv/saveclash-r3 (BIG): after clash Overwrite is armed on a dirty tab,
// an agent write to the reopened file sets d.ext.pending = true while leaving
// d.state = SaveDiskChanged, d.reason = clashOverwriteText, d.awayArmed = d.question,
// and d.awayFile intact (lookLanded skips clearing d.reason when awayShownLocked).
// After undoing back to clean, both writesBackLocked (checks !d.ext.pending) and
// nothingOfYoursLocked (checks !d.awayShownLocked) return empty/false, so:
//   - CleanRefusal() is "";
//   - Status() and SaveFailure() still quote "Overwrite: replace that file with your edits";
//   - if the agent's transient/truncated write restores the asked file before
//     cmd-S runs, cmd-S on the clean tab actually executes the armed Overwrite
//     and writes the old clean buffer over the agent's file on disk.
func TestZZSaveclash3PendingWriteUnderArmedClashUndoneOverwritesDisk(t *testing.T) {
	oldCut := settleCut
	settleCut = 2 * time.Second
	t.Cleanup(func() { settleCut = oldCut })

	d, _, p, _ := reopenClash(t)
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)

	// Agent writes a truncated change (waiting in settleCut: ext.pending stays true),
	// then restores the file before the 2 s timer fires.
	writeAside(t, p, "O")
	d.CheckDisk()
	if d.MergeDisk(Agent) {
		d.WaitSave()
	}
	writeAside(t, p, "ONE\ntwo\n")

	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() || r39Text(d) != "one\ntwo\n" {
		t.Fatalf("premise: undo did not return tab to clean: mod=%v text=%q", d.Modified(), r39Text(d))
	}

	if got := d.CleanRefusal(); got != clashRefusal {
		t.Errorf("CleanRefusal() = %q, want %q", got, clashRefusal)
	}
	if _, why := d.Status(); strings.Contains(why, "Overwrite:") {
		t.Errorf("Status() on clean tab quotes Overwrite: %q", why)
	}
	if why := d.SaveFailure(); strings.Contains(why, "Overwrite:") {
		t.Errorf("SaveFailure() on clean tab quotes Overwrite: %q", why)
	}

	res, err := ed.Exec(&nopHost{}, "file.save", Args{})
	if err != nil {
		t.Fatal(err)
	}
	d.WaitSave()
	if res != Failed {
		t.Errorf("file.save on clean tab returned %v, want Failed", res)
	}
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Errorf("cmd-S on clean tab overwrote agent's file on disk: got %q, want %q", got, "ONE\ntwo\n")
	}
	if note, _ := ed.notes(); !strings.Contains(note, clashRefusal) {
		t.Errorf("strip after clean cmd-S = %q, want %q", note, clashRefusal)
	}
}

// Review rv/saveclash-r3 (BIG): the same pending-write state when the person
// backspaces their edit back to the file's text as last seen (instead of undo):
// d.oursLocked is false (nothing of theirs), but d.modifiedLocked is true, so
// Document.Status hits the d.failed branch (line 510) and returns
// (SaveFailed, clashOverwriteText), quoting "Overwrite:" in Status() AND the
// editor status strip ("SAVE FAILED: ... Overwrite: ..."), while cmd-S starts
// a save instead of refusing with clashNotSaved.
func TestZZSaveclash3PendingWriteUnderArmedClashTypedBackQuotesOverwrite(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)
	ed.KeyName = func(cmd string) string { return "<" + cmd + ">" }

	writeAside(t, p, "ONE\ntwo\nthree\n")
	d.CheckDisk()

	// Delete the typed prefix back to the file's text as last seen (not an undo).
	ed.TextInput().ReplaceText(0, len("MINE "), "")
	if r39Text(d) != "one\ntwo\n" {
		t.Fatalf("premise: typed back text = %q", r39Text(d))
	}

	if got := d.CleanRefusal(); got != clashRefusal {
		t.Errorf("CleanRefusal() = %q, want %q", got, clashRefusal)
	}
	if _, why := d.Status(); strings.Contains(why, "Overwrite:") {
		t.Errorf("Status() on typed-back clean tab quotes Overwrite: %q", why)
	}
	if note, _ := ed.notes(); strings.Contains(note, "Overwrite:") {
		t.Errorf("editor strip on typed-back clean tab quotes Overwrite: %q", note)
	}
	if why := d.SaveFailure(); strings.Contains(why, "Overwrite:") {
		t.Errorf("SaveFailure() on typed-back clean tab quotes Overwrite: %q", why)
	}

	ok, refusal := d.saveSaying(false)
	d.WaitSave()
	if ok || refusal != clashRefusal {
		t.Errorf("cmd-S on typed-back clean tab: ok=%v refusal=%q, want false %q", ok, refusal, clashRefusal)
	}
	if got := readFile(t, p); got != "ONE\ntwo\nthree\n" {
		t.Fatalf("disk changed: %q", got)
	}
}
