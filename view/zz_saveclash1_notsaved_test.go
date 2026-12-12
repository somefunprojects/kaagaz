package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review rv/saveclash-r1 (SMALL): when a second cmd-S was queued while the
// first cmd-S was arming clash Overwrite, startAskedLocked appends "; not saved"
// to d.reason (clashOverwriteText(path) + "; not saved"). After undoing back to
// clean, writesBackLocked trims "; not saved" and refuses with clashNotSaved,
// but Document.Status compares reason == clashOverwriteText(d.Path) without
// trimming "; not saved", so Status() and the editor strip still display
// "Overwrite: replace that file with your edits" even though Overwrite is not
// offered and cmd-S refuses.
func TestZZSaveclash1QueuedClashNotSavedUndoneDropsOverwriteFromStatus(t *testing.T) {
	d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
	reopenLook(t, d, true)

	// Start Save #1 (which will arm clashOverwriteText and bump d.question) and
	// queue Save #2 while Save #1 is in flight, deterministically under d.mu.
	d.mu.Lock()
	snap := d.Buf.Snapshot()
	_, ok1 := d.saveTicketLocked(snap, false, filestore.Options{}, false, nil)
	_, ok2 := d.saveTicketLocked(snap, false, filestore.Options{}, false, nil)
	d.mu.Unlock()
	if !ok1 || !ok2 {
		t.Fatalf("premise: saves did not start/queue: ok1=%v ok2=%v", ok1, ok2)
	}
	d.WaitSave()

	if _, why := d.Status(); !strings.HasSuffix(why, "; not saved") || !strings.Contains(why, "Overwrite:") {
		t.Fatalf("premise: expected clashOverwriteText + '; not saved', got %q", why)
	}

	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)
	ed.KeyName = func(cmd string) string { return "<" + cmd + ">" }
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() {
		t.Fatal("premise: undo did not return tab to clean")
	}
	if d.ClashOverwriteOffered() {
		t.Fatal("clean tab still offers ClashOverwriteOffered")
	}

	_, why := d.Status()
	if strings.Contains(why, "Overwrite") {
		t.Errorf("Status() on clean tab still offers Overwrite: %q", why)
	}
	if note, _ := ed.notes(); strings.Contains(note, "Overwrite") {
		t.Errorf("editor strip on clean tab still mentions Overwrite: %q", note)
	}
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Fatalf("disk overwritten: %q", got)
	}
}
