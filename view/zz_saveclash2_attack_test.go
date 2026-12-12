package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Review rv/saveclash-r2 (Opus 5.5). The reopen clash, armed with Overwrite
// on a dirty tab ("MINE one" against the branch's "ONE"), then undone to
// clean: the refusal says "reload to take it". From there, reload takes the
// file that came back, and no question or failure is left.
func TestZZSaveclash2UndoneRefusedThenReloadTakesTheFile(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if ok, why := d.saveSaying(false); ok || why != clashNotSaved {
		t.Fatalf("premise: clean cmd-S %v %q", ok, why)
	}
	d.WaitSave()
	if _, err := ed.Exec(&nopHost{}, "file.reload", Args{}); err != nil {
		t.Fatal(err)
	}
	d.WaitSave()
	if got := r39Text(d); got != "ONE\ntwo\n" {
		t.Errorf("reload after the refusal: buffer %q, want the file that came back", got)
	}
	if d.Modified() || d.DiskConflict() || d.SaveFailure() != "" || d.CleanRefusal() != "" {
		st, why := d.Status()
		t.Errorf("reload left: modified %v conflict %v failure %q refusal %q status %v %q",
			d.Modified(), d.DiskConflict(), d.SaveFailure(), d.CleanRefusal(), st, why)
	}
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Errorf("disk %q", got)
	}
}

// Typed, then typed back (not undone) to the file's text as last seen: the
// same refusal as an undo; typed something new: Overwrite is offered again
// with its words, and it writes that text.
func TestZZSaveclash2TypedBackRefusesTypedNewOverwrites(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)
	ed.KeyName = func(cmd string) string { return "<" + cmd + ">" }
	// "MINE one" -> "one" by deleting the typed text (a new edit, not an undo)
	ed.TextInput().ReplaceText(0, len("MINE "), "")
	if r39Text(d) != "one\ntwo\n" {
		t.Fatalf("premise: typed back to the file's text: %q", r39Text(d))
	}
	if d.ClashOverwriteOffered() {
		t.Error("typed back: Overwrite offered")
	}
	if _, why := d.Status(); why != clashText(p) {
		t.Errorf("typed back: Status %q, want the question without Overwrite", why)
	}
	if note, _ := ed.notes(); strings.Contains(note, "<file.save>") || !strings.Contains(note, "<file.reload>") {
		t.Errorf("typed back: strip %q", note)
	}
	if ok, why := d.saveSaying(false); ok || why != clashNotSaved {
		t.Errorf("typed back cmd-S: %v %q", ok, why)
	}
	d.WaitSave()
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Fatalf("typed back cmd-S wrote: %q", got)
	}
	ed.TextInput().ReplaceText(0, 0, "NEW ")
	if !d.ClashOverwriteOffered() {
		t.Fatal("typed new: Overwrite not offered")
	}
	if _, why := d.Status(); why != clashOverwriteText(p) {
		t.Errorf("typed new: Status %q, want the armed question", why)
	}
	if note, _ := ed.notes(); !strings.Contains(note, "<file.save> Overwrite") {
		t.Errorf("typed new: strip %q", note)
	}
	if ok, why := d.saveSaying(false); !ok {
		t.Fatalf("typed new: Overwrite refused %q", why)
	}
	d.WaitSave()
	if got := readFile(t, p); got != "NEW one\ntwo\n" {
		t.Errorf("typed new Overwrite: disk %q", got)
	}
}

// A host's ticketed save and a save-all over the clean clash tab write
// nothing. The failure of the first (dirty) cmd-S still stands, and the
// close modal and quit say it (SaveFailure, "<path> not saved: <why>"):
// on the clean tab its words must not offer the Overwrite it refuses.
func TestZZSaveclash2UndoneHostAndSaveAllWriteNothing(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.SaveTicket(false); ok {
		t.Error("host save over a clean clash tab started")
	}
	d.WaitSave()
	if _, ok := d.SaveTicket(true); ok {
		t.Error("save-all over a clean clash tab started")
	}
	d.WaitSave()
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Errorf("disk %q", got)
	}
	if why := d.SaveFailure(); strings.Contains(why, "Overwrite:") {
		t.Errorf("clean clash tab: the close path says %q", why)
	}
}

// The host calls MergeDisk each frame. After the undo the reopen merge is
// retried (reopenClashRetryLocked: the revision moved): with nothing of the
// person's it no longer clashes, and brings the file in; a stale refusal or
// question must not stay.
func TestZZSaveclash2UndoneRetryMergeLeavesNoStaleQuestion(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.MergeDisk(Agent) {
		d.WaitSave()
	}
	st, why := d.Status()
	text := r39Text(d)
	switch {
	case text == "ONE\ntwo\n":
		if d.DiskConflict() || d.CleanRefusal() != "" || strings.Contains(why, "came back") {
			t.Errorf("merged in, yet asked: %v %q refusal %q", st, why, d.CleanRefusal())
		}
	case text == "one\ntwo\n":
		if why != clashText(p) || d.CleanRefusal() != clashNotSaved {
			t.Errorf("not merged: %v %q refusal %q", st, why, d.CleanRefusal())
		}
	default:
		t.Errorf("buffer %q", text)
	}
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Errorf("disk %q", got)
	}
}
