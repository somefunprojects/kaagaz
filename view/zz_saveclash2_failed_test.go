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

// saveclash2Failed: a dirty tab's Overwrite answer to the reopen clash
// fails (an I/O error), then the store recovers.
func saveclash2Failed(t *testing.T) (*Document, *Editor, string) {
	t.Helper()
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
	ed.TextInput().ReplaceText(0, 0, "MINE ")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "ONE\ntwo\n")
	reopenLook(t, d, true)
	if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
		t.Fatalf("premise: clash Overwrite not armed: %v %q", asked, why)
	}
	st.gone = true
	if !d.Save(false) {
		t.Fatal("premise: the Overwrite answer did not start")
	}
	d.WaitSave()
	if d.SaveFailure() == "" {
		t.Fatal("premise: the Overwrite answer did not fail")
	}
	st.gone = false
	return d, ed, p
}

// Review rv/saveclash-r2: after the failed Overwrite answer, undone to
// clean, the refusal says "reload to take it": reload does take it.
func TestZZSaveclash2FailedOverwriteUndoneReloadTakesTheFile(t *testing.T) {
	d, ed, p := saveclash2Failed(t)
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	if got := d.CleanRefusal(); got != clashNotSaved {
		t.Fatalf("premise: refusal %q", got)
	}
	if _, err := ed.Exec(&nopHost{}, "file.reload", Args{}); err != nil {
		t.Fatal(err)
	}
	d.WaitSave()
	if got := r39Text(d); got != "ONE\ntwo\n" {
		t.Errorf("reload after the refusal: buffer %q", got)
	}
	if d.Modified() || d.CleanRefusal() != "" || d.SaveFailure() != "" {
		t.Errorf("reload left: modified %v refusal %q failure %q", d.Modified(), d.CleanRefusal(), d.SaveFailure())
	}
	if got := readFile(t, p); got != "ONE\ntwo\n" {
		t.Errorf("disk %q", got)
	}
}

// A dirty tab's failed Overwrite answer, the store back: the person's text
// is still theirs, so cmd-S (asked again at most once) writes it. Undone
// and redone in between, the same.
func TestZZSaveclash2FailedOverwriteDirtyRetryWrites(t *testing.T) {
	for _, undoRedo := range []bool{false, true} {
		d, ed, p := saveclash2Failed(t)
		if undoRedo {
			if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
				t.Fatal(err)
			}
			if _, err := ed.Exec(&nopHost{}, "edit.redo", Args{}); err != nil {
				t.Fatal(err)
			}
		}
		if got := d.CleanRefusal(); got != "" {
			t.Errorf("undoRedo %v: dirty tab refuses %q", undoRedo, got)
		}
		for range 2 {
			if readFile(t, p) == "MINE one\ntwo\n" {
				break
			}
			d.Save(false)
			d.WaitSave()
		}
		if got := readFile(t, p); got != "MINE one\ntwo\n" {
			st, why := d.Status()
			t.Errorf("undoRedo %v: two cmd-S after the failed answer: disk %q, status %v %q", undoRedo, got, st, why)
		}
	}
}
