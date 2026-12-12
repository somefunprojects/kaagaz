package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Review rv/saveclash-r3 (SMALL): when a dirty clash Overwrite answer races
// with an agent edit on disk, write turns ErrChanged into clashChangedText with
// clearDisk: true (setting d.diskRead = false). After undoing back to clean,
// writesBackLocked returns "" (both because !d.diskRead and because isClashText
// misses clashChangedText), so CleanRefusal() is "", SaveTicket starts a save,
// file.save returns Done without clashNotSaved, and leaves the tab on literal
// clashText with d.diskRead still false so every later cmd-S also fails to
// refuse with clashNotSaved.
func TestZZSaveclash3ClashChangedUndoneRefusesCleanly(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)

	// Agent edits disk before the dirty Overwrite answer runs.
	writeAside(t, p, "TWO\ntwo\n")
	if !d.Save(false) {
		t.Fatal("premise: dirty Overwrite answer did not start")
	}
	d.WaitSave()
	if _, why := d.Status(); why != clashChangedText(p) {
		t.Fatalf("premise: expected clashChangedText, got %q", why)
	}

	// Undo back to clean.
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() || r39Text(d) != "one\ntwo\n" {
		t.Fatalf("premise: undo did not return tab to clean: mod=%v text=%q", d.Modified(), r39Text(d))
	}

	if got := d.CleanRefusal(); got != clashRefusal {
		t.Errorf("CleanRefusal() after clashChanged undone = %q, want %q", got, clashRefusal)
	}
	if got := d.SaveFailure(); got != clashRefusal {
		t.Errorf("SaveFailure() after clashChanged undone = %q, want %q", got, clashRefusal)
	}

	res, err := ed.Exec(&nopHost{}, "file.save", Args{})
	if err != nil {
		t.Fatal(err)
	}
	d.WaitSave()
	if res != Failed {
		t.Errorf("first file.save on clean clashChanged tab returned %v, want Failed", res)
	}
	if note, _ := ed.notes(); !strings.Contains(note, clashRefusal) {
		t.Errorf("strip after first file.save = %q, want %q", note, clashRefusal)
	}

	// Even after the first save re-asked literal clashText, d.diskRead is still false.
	if got := d.CleanRefusal(); got != clashRefusal {
		t.Errorf("CleanRefusal() on literal clashText = %q, want %q", got, clashRefusal)
	}
	if _, ok := d.SaveTicket(false); ok {
		t.Error("SaveTicket on clean clash tab started a save")
	}
	d.WaitSave()
	if got := readFile(t, p); got != "TWO\ntwo\n" {
		t.Fatalf("disk changed: %q", got)
	}
}

// Review rv/saveclash-r3 (SMALL): after clash Overwrite is armed (setting
// d.saveFailed = clashOverwriteText) and undone to clean, if the reopened
// folder's file reverts to the tab's seen text ("one\ntwo\n"), lookLanded's
// SameContent(d.seen) branch commits the reopen and clears the clash, leaving
// writesBackLocked == "" while d.saveFailed STILL holds clashOverwriteText.
// SaveFailure() then quotes "Overwrite: replace that file with your edits" on
// a completely clean tab.
func TestZZSaveclash3RevertedFileAfterClashKeepsOverwriteInSaveFailure(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)

	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() {
		t.Fatal("premise: undo did not return tab to clean")
	}

	// File in the reopened folder reverts to the tab's seen text.
	writeAside(t, p, "one\ntwo\n")
	d.CheckDisk()
	d.WaitSave()

	if d.Modified() || d.DiskConflict() {
		st, why := d.Status()
		t.Fatalf("premise: expected clean idle tab, got mod=%v conflict=%v status=(%v,%q)",
			d.Modified(), d.DiskConflict(), st, why)
	}
	if why := d.SaveFailure(); strings.Contains(why, "Overwrite:") {
		t.Errorf("SaveFailure() on clean tab after revert still quotes Overwrite: %q", why)
	}
}
