package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Review rv/awayone-r1 (BIG): on a clean tab (or one undone / typed back to
// clean) under non-clash away questions (folder removed, folder moved, host
// store without CreatesExclusively, wrong-base after clean rebind, R109 step 7),
// cmd-S refuses with changedNotSaved, yet Document.Status() and the editor
// status strip (ed.notes()) still offer "Save again: create <path> if nothing
// is there" — directly promising a save that cmd-S then refuses.
func TestZZAwayone1CleanAwayQuestionsOfferSaveAgain(t *testing.T) {
	checkNoSaveOffer := func(t *testing.T, label string, d *Document, ed *Editor) {
		t.Helper()
		if got := d.CleanRefusal(); got == "" {
			t.Errorf("%s: CleanRefusal() is empty, want refusal", label)
		}
		if ok, why := d.saveSaying(false); ok || why == "" {
			t.Errorf("%s: cmd-S on clean tab did not refuse: ok=%v why=%q", label, ok, why)
		}
		d.WaitSave()
		st, why := d.Status()
		if st != SaveDiskChanged {
			t.Fatalf("%s: premise: Status() = (%v, %q), want SaveDiskChanged", label, st, why)
		}
		if strings.Contains(why, "Save again") {
			t.Errorf("%s: Status() on clean tab offers Save again while cmd-S refuses: %q", label, why)
		}
		if note, _ := ed.notes(); strings.Contains(note, "Save again") {
			t.Errorf("%s: editor strip on clean tab offers Save again while cmd-S refuses: %q", label, note)
		}
	}

	t.Run("folder_removed_undone", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		sub := filepath.Join(top, "sub")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(sub, "f.txt")
		writeAside(t, p, "one\ntwo\n")

		d, err := OpenDocument(context.Background(), filestore.Local{Poll: time.Hour}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		ed := NewEditor(d, port.FontSpec{})
		t.Cleanup(func() { ed.Close(); d.Close() })
		ed.KeyName = func(cmd string) string { return "<" + cmd + ">" }

		ed.TextInput().ReplaceText(0, 0, "MINE ")
		if err := os.RemoveAll(sub); err != nil {
			t.Fatal(err)
		}
		if !d.Save(false) {
			t.Fatal("premise: dirty save did not start")
		}
		d.WaitSave()

		if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
			t.Fatal(err)
		}
		if d.Modified() {
			t.Fatal("premise: undo did not return tab to clean")
		}
		checkNoSaveOffer(t, "folder_removed_undone", d, ed)
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("clean cmd-S created file at %s", p)
		}
	})

	t.Run("folder_moved_clean_direct", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		sub := filepath.Join(top, "sub")
		subMoved := filepath.Join(top, "sub_moved")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(sub, "f.txt")
		writeAside(t, p, "one\ntwo\n")

		d, err := OpenDocument(context.Background(), filestore.Local{Poll: time.Hour}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		ed := NewEditor(d, port.FontSpec{})
		t.Cleanup(func() { ed.Close(); d.Close() })
		ed.KeyName = func(cmd string) string { return "<" + cmd + ">" }

		if err := os.Rename(sub, subMoved); err != nil {
			t.Fatal(err)
		}
		if !d.Save(false) {
			t.Fatal("premise: first save did not start")
		}
		d.WaitSave()
		checkNoSaveOffer(t, "folder_moved_clean_direct", d, ed)
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("clean cmd-S created file at %s", p)
		}
	})

	t.Run("host_store_no_exclusive_create", func(t *testing.T) {
		st := &rwMemStore{files: map[string][]byte{}}
		p := filepath.Join(t.TempDir(), "new.txt")
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		ed := NewEditor(d, port.FontSpec{})
		t.Cleanup(func() { ed.Close(); d.Close() })
		ed.KeyName = func(cmd string) string { return "<" + cmd + ">" }

		if !d.Save(false) {
			t.Fatal("premise: first save did not start")
		}
		d.WaitSave()
		checkNoSaveOffer(t, "host_store_no_exclusive_create", d, ed)
	})

	t.Run("step7_folder_moved_mid_save_clean", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		sub := filepath.Join(top, "sub")
		subMoved := filepath.Join(top, "sub_moved")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(sub, "f.txt")
		writeAside(t, p, "one\ntwo\n")

		st := &xfStep7Store{
			Local:    filestore.Local{Poll: time.Hour},
			moveFrom: sub,
			moveTo:   subMoved,
		}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		ed := NewEditor(d, port.FontSpec{})
		t.Cleanup(func() { ed.Close(); d.Close() })
		ed.KeyName = func(cmd string) string { return "<" + cmd + ">" }

		st.armMove.Store(true)
		if !d.Save(false) {
			t.Fatal("premise: save did not start")
		}
		d.WaitSave()
		checkNoSaveOffer(t, "step7_folder_moved_mid_save_clean", d, ed)
	})
}
