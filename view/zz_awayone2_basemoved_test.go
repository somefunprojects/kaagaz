package view

import (
	"strings"
	"testing"
)

// Review rv/awayone-r2 (SMALL): errBaseMoved is an away question whose words
// offer a save ("Save again to write it") without createHint. Status replaces
// an away question's words with the refusal only when they contain
// createHint, so a tab with nothing of the person's (typed, refused at the
// write because the base moved, then undone to the file's text) still shows
// "Save again to write it" while cmd-S refuses it with changedNotSaved. The
// premise is write()'s errAway branch for errBaseMoved, applied as it does
// (a look raising a new question while the person's answer is being
// written, or a reload or another save's landing moving the base).
func TestZZAwayone2BaseMovedUndoneStillOffersSaveAgain(t *testing.T) {
	d, ed, _ := revsaveOpen(t)
	ed.TextInput().ReplaceText(0, 0, "x")
	if !d.Modified() {
		t.Fatal("premise: typing did not modify the tab")
	}
	func() { // write()'s errAway branch for errBaseMoved (noArm false, no file)
		d.mu.Lock()
		defer d.mu.Unlock()
		why := errBaseMoved.why
		d.failed, d.saveFailed = why, why
		d.ext.pending = false
		d.awayLocked(d.awayPlace(), why, true)
	}()
	if _, why := d.Status(); !strings.Contains(why, "Save again") {
		t.Fatalf("premise: the dirty tab is not asked the base-moved question: %q", why)
	}
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() {
		t.Fatal("premise: undo did not return the tab to the file's text")
	}
	ok, refusal := d.saveSaying(false)
	d.WaitSave()
	if ok {
		t.Fatal("clean cmd-S under the base-moved question wrote")
	}
	if _, why := d.Status(); strings.Contains(why, "Save again") {
		t.Errorf("Status offers a save the tab's cmd-S refuses (%q): %q", refusal, why)
	}
	if why := d.SaveFailure(); strings.Contains(why, "Save again") {
		t.Errorf("SaveFailure quotes a save the tab's cmd-S refuses: %q", why)
	}
}
