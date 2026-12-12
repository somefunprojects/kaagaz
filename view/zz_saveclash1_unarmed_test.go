package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Review rv/saveclash-r1 (SMALL): when a reopen clash is raised by look+merge
// (askReopenClashLocked -> d.ask(id, clashText)), d.awayWhy is "" so
// d.awayShownLocked() is false. Undoing back to clean leaves writesBackLocked
// returning "" (because isClashText is only checked inside case d.awayShownLocked()).
// CleanRefusal() is "", SaveTicket starts a save (settling with clashOverwriteText)
// instead of returning (0, false), and file.save returns Done without showing
// clashNotSaved on the strip.
func TestZZSaveclash1UnarmedClashUndoneRefusesCleanly(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)
	if !d.DiskConflict() {
		st, why := d.Status()
		t.Fatalf("premise: clash not shown after reopenLook: (%v, %q)", st, why)
	}

	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() || r39Text(d) != "one\ntwo\n" {
		t.Fatalf("premise: undo did not return tab to clean: text=%q mod=%v", r39Text(d), d.Modified())
	}

	const wantRefusal = "Came back in a new folder · not saved (no changes) · reload to take it"
	if got := d.CleanRefusal(); got != wantRefusal {
		t.Errorf("CleanRefusal() = %q, want %q", got, wantRefusal)
	}
	res, err := ed.Exec(&nopHost{}, "file.save", Args{})
	if err != nil {
		t.Fatal(err)
	}
	d.WaitSave()
	if res != Failed {
		t.Errorf("file.save on clean unarmed clash returned %v, want Failed", res)
	}
	if note, _ := ed.notes(); !strings.Contains(note, wantRefusal) {
		t.Errorf("strip after cmd-S = %q, want %q", note, wantRefusal)
	}
	if d.SaveFailure() != "" || d.SaveOwed() {
		t.Errorf("clean cmd-S refusal left failure/owed: SaveFailure=%q SaveOwed=%v", d.SaveFailure(), d.SaveOwed())
	}
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Fatalf("disk overwritten: %q", got)
	}
}
