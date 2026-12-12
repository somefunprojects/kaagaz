package view

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review rv/saveclash-r1 (SMALL): when a dirty Overwrite answer to a reopen
// clash fails with a store I/O error, write clears d.state to SaveIdle and
// d.reason to "" while leaving d.awayWhy = clashOverwriteText, d.reopened = true,
// d.diskRead = true, and d.answered = d.question. After the store recovers and
// the person undoes back to clean, writesBackLocked sees d.awayShownLocked() ==
// false and falls through to changedNotSaved ("edit, then save, to write it back")
// instead of clashNotSaved ("reload to take it") — and editing then saving does
// not even write it back (saveTicketLocked clears awayArmed/awayFile and
// placeForSave refuses with clashText).
func TestZZSaveclash1FailedClashOverwriteUndoneSaysReload(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "sub")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "f.txt")
	writeAside(t, p, "one\ntwo\n")

	st := &revsaveGoneStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ed := NewEditor(d, port.FontSpec{})
	t.Cleanup(func() { ed.Close(); d.Close() })

	// Dirty the tab, then replace the folder with a clashing file.
	ed.TextInput().ReplaceText(0, 0, "MINE ")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "ONE\ntwo\n")

	reopenLook(t, d, true)
	asked, why := reopenSave(d)
	if !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: clash Overwrite not armed: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
	}

	// Dirty Overwrite answer fails with an I/O error, then store recovers.
	st.gone = true
	if !d.Save(false) {
		t.Fatal("premise: dirty Overwrite answer did not start")
	}
	d.WaitSave()
	if d.SaveFailure() == "" {
		t.Fatal("premise: dirty Overwrite answer did not fail")
	}
	st.gone = false

	// Undo back to clean.
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if d.Modified() {
		t.Fatal("premise: undo did not return tab to clean")
	}

	ok, refusal := d.saveSaying(false)
	d.WaitSave()
	if ok {
		t.Fatal("clean cmd-S after failed clash Overwrite started a save")
	}
	const wantRefusal = "Came back in a new folder · not saved (no changes) · reload to take it"
	if refusal != wantRefusal {
		t.Errorf("clean cmd-S after failed clash Overwrite: refusal = %q, want %q", refusal, wantRefusal)
	}
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Fatalf("disk overwritten: %q", got)
	}
}
