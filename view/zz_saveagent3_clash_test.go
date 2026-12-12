package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Review rv/saveagent-r3. The predicate (writesBackLocked) leaves out the
// away questions (awayShownLocked). A reopen clash armed with Overwrite on
// a dirty tab ("MINE one" against the branch's "ONE"), then the person
// undoes their typing: the tab holds nothing of theirs (the file's text as
// last seen). Promise 1: a save of it never writes over what was done on
// disk; promise 3: no strip offers cmd-S for it.
func TestZZSaveagent3ClashOverwriteAfterUndoToClean(t *testing.T) {
	d, _, p, _ := reopenClash(t)
	if !d.ClashOverwriteOffered() {
		t.Fatal("premise: clash Overwrite not armed")
	}
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(ed.Close)
	ed.KeyName = func(cmd string) string { return "<" + cmd + ">" }
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if r39Text(d) != "one\ntwo\n" || d.Modified() {
		t.Fatalf("premise: undo did not return to the file's text as last seen: %q modified %v", r39Text(d), d.Modified())
	}
	if note, _ := ed.notes(); strings.Contains(note, "<file.save>") {
		t.Errorf("clean tab under the clash question: the strip offers cmd-S: %q", note)
	}
	if _, err := ed.Exec(&nopHost{}, "file.save", Args{}); err != nil {
		t.Fatal(err)
	}
	d.WaitSave()
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Errorf("cmd-S on a clean tab wrote its text over the file that came back: disk %q", got)
	}
}
