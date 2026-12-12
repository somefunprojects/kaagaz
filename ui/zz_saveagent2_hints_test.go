package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// Review rv/saveagent-r2 (Q3): the workspace hint strip (ui/frame.go:2286)
// must never offer cmd-S "keep mine" on a clean tab under "deleted" or after
// undoing back to clean while the question stands, because cmd-S refuses.
func TestZZSaveagent2HintStripOffersKeepMineOnCleanDeleted(t *testing.T) {
	w := hostKeysWorkspace(t)
	s := newSurface(t, w)
	s.settle()

	doc := w.Document()
	if err := os.Remove(doc.Path); err != nil {
		t.Fatal(err)
	}
	doc.CheckDisk()
	if !doc.DiskConflict() {
		t.Fatal("premise: deletion was not seen as a disk conflict")
	}

	hasKeepMine := func() bool {
		for _, h := range w.hints() {
			if strings.Contains(h.what, "keep mine") {
				return true
			}
		}
		return false
	}

	// Clean tab under "deleted": cmd-S refuses, so the strip must not offer it.
	if hasKeepMine() {
		w.save(nopHost{})
		doc.WaitSave()
		notes, _ := w.cur.ed.Notes()
		t.Errorf("clean tab under deleted: hint strip offers %q even though cmd-S refuses (%q)", "keep mine", notes)
	}

	// Dirty tab under "deleted": cmd-S is allowed, then undo back to clean:
	// the strip must stop offering "keep mine" once the tab is clean again.
	w.cur.ed.TextInput().ReplaceText(0, 0, "x")
	if !doc.Modified() {
		t.Fatal("premise: edit did not dirty the tab")
	}
	if _, err := w.cur.ed.Exec(nopHost{}, "edit.undo", view.Args{}); err != nil {
		t.Fatal(err)
	}
	if doc.Modified() {
		t.Fatal("premise: undo did not return the tab to clean")
	}
	if hasKeepMine() {
		w.save(nopHost{})
		doc.WaitSave()
		notes, _ := w.cur.ed.Notes()
		t.Errorf("dirty->undo->clean under deleted: hint strip still offers %q even though cmd-S refuses (%q)", "keep mine", notes)
	}
}
