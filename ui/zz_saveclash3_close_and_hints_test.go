package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// setupReopenClashTab opens sub/f.txt in w, dirties it, replaces sub/ with a
// clashing file (optional extraSetup runs on the new file before look), and
// arms clash Overwrite.
func setupReopenClashTab(t *testing.T, w *Workspace, s *surface, extraSetup func(sub, p string)) (*view.Document, string) {
	t.Helper()
	sub := filepath.Join(w.cfg.Root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(sub, "f.txt")
	if err := os.WriteFile(p, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := w.Open(nopHost{}, "sub/f.txt", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	doc := w.cur.doc
	if doc.Path != p {
		t.Fatalf("premise: opened %q, want %q", doc.Path, p)
	}
	w.cur.ed.TextInput().ReplaceText(0, 0, "MINE ")

	if err := os.RemoveAll(sub); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("ONE\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if extraSetup != nil {
		extraSetup(sub, p)
	}
	doc.CheckDisk()
	if doc.MergeDisk(view.Agent) {
		doc.WaitSave()
	}
	if !doc.DiskConflict() {
		st, why := doc.Status()
		t.Fatalf("premise: clash not raised: (%v, %q)", st, why)
	}
	// First cmd-S arms Overwrite.
	if !doc.Save(false) {
		t.Fatal("premise: arming save did not start")
	}
	doc.WaitSave()
	if !doc.ClashOverwriteOffered() {
		st, why := doc.Status()
		t.Fatalf("premise: clash Overwrite not armed: (%v, %q)", st, why)
	}
	return doc, p
}

// Review rv/saveclash-r3 (BIG): when an agent writes to the reopened file after
// Overwrite is armed (setting ext.pending=true while awayShownLocked stays true)
// and the person undoes back to clean, the close modal (ModalText) and save-all
// (SaveDocs) both quote "Overwrite: replace that file with your edits".
func TestZZSaveclash3PendingClashUndoneModalAndSaveAllQuoteOverwrite(t *testing.T) {
	w := hostKeysWorkspace(t)
	s := newSurface(t, w)
	s.settle()

	doc, p := setupReopenClashTab(t, w, s, nil)

	// Agent writes to the reopened file -> look sets ext.pending = true while
	// leaving clashOverwriteText shown.
	if err := os.WriteFile(p, []byte("ONE\ntwo\nthree\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	doc.CheckDisk()

	// Undo back to clean.
	if _, err := w.cur.ed.Exec(nopHost{}, "edit.undo", view.Args{}); err != nil {
		t.Fatal(err)
	}
	if doc.Modified() {
		t.Fatal("premise: undo did not return tab to clean")
	}

	w.OpenCloseModal(nopHost{}, CloseQuit, nil, func(Outcome) {})
	if modal := w.ModalText(); strings.Contains(modal, "Overwrite:") {
		t.Errorf("close modal on clean clash tab quotes Overwrite:\n%s", modal)
	}

	res := w.SaveDocs(context.Background(), []*view.Document{doc})
	if len(res) != 1 {
		t.Fatalf("SaveDocs len = %d", len(res))
	}
	if strings.Contains(res[0].Why, "Overwrite:") {
		t.Errorf("SaveDocs on clean clash tab quotes Overwrite: %+v", res[0])
	}
}

// Review rv/saveclash-r3 (SMALL): when a dirty clash Overwrite answer is
// refused with ErrNeedsOverwrite (e.g. file has another hard link), the
// question becomes cannotReplaceText. After undoing back to clean,
// writesBackLocked returns "" AND ui/frame.go's second copy of the clash check
// (strings.Contains(why, "came back in a new folder")) misses cannotReplaceText,
// so the workspace hint strip offers "keep mine" (cmd-S) on the clean tab even
// though nothing of the person's is unsaved.
func TestZZSaveclash3CannotReplaceClashUndoneOffersKeepMine(t *testing.T) {
	w := hostKeysWorkspace(t)
	s := newSurface(t, w)
	s.settle()

	doc, p := setupReopenClashTab(t, w, s, func(sub, p string) {
		if err := os.Link(p, filepath.Join(sub, "hardlink.txt")); err != nil {
			t.Fatal(err)
		}
	})

	// Dirty Overwrite answer hits ErrNeedsOverwrite -> cannotReplaceText.
	if !doc.Save(false) {
		t.Fatal("premise: Overwrite answer did not start")
	}
	doc.WaitSave()
	if _, why := doc.Status(); !strings.Contains(why, "cannot be replaced") {
		t.Fatalf("premise: expected cannotReplaceText, got %q", why)
	}

	// Undo back to clean.
	if _, err := w.cur.ed.Exec(nopHost{}, "edit.undo", view.Args{}); err != nil {
		t.Fatal(err)
	}
	if doc.Modified() {
		t.Fatal("premise: undo did not return tab to clean")
	}

	for _, h := range w.hints() {
		if strings.Contains(h.what, "keep mine") || strings.Contains(h.what, "Overwrite") {
			t.Errorf("clean tab under cannotReplace clash offers %q in hint strip: %+v", h.what, w.hints())
		}
	}
	const wantRefusal = "Came back in a new folder · not saved (no changes) · reload to take it"
	if got := doc.CleanRefusal(); got != wantRefusal {
		t.Errorf("CleanRefusal() = %q, want %q", got, wantRefusal)
	}
	if got, _ := os.ReadFile(p); string(got) != "ONE\ntwo\n" {
		t.Fatalf("disk changed: %q", got)
	}
}
