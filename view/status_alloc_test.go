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

// Status runs for every open document on every watch poll, so an idle
// clean document's Status must not build the path-holding question texts
// (clashOverwriteText, createHint: about 300 bytes each) only to throw them
// away. Measured on this machine: Status of a clean document allocated 1
// object per call before Status built them only for a non-empty reason
// (clashOverwriteText(d.Path)), and allocates 0 now.
func TestStatusCleanDocumentAllocatesNothing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	fabWrite(t, p, "one\ntwo\n")
	d := fabOpen(t, p, buffer.Options{})
	if st, why := d.Status(); st != SaveIdle || why != "" {
		t.Fatalf("premise: a clean document's Status is (%v, %q)", st, why)
	}
	if n := testing.AllocsPerRun(100, func() { d.Status() }); n != 0 {
		t.Errorf("Status of an idle clean document allocates %.1f objects per call, want 0", n)
	}
}

// The texts Status rewrites stay byte for byte what they were: the armed
// clash with nothing of the person's loses its Overwrite words (rest kept),
// with the person's edits keeps them.
func TestStatusClashOverwriteTextKeptOrDropped(t *testing.T) {
	t.Run("theirs_kept", func(t *testing.T) {
		d, _, p, _ := reopenClash(t)
		if _, why := d.Status(); why != clashOverwriteText(p) {
			t.Errorf("with the person's edits: %q, want the Overwrite question", why)
		}
	})
	t.Run("clean_dropped", func(t *testing.T) {
		d, _, p, _ := reopenClash(t)
		ed := NewEditor(d, port.FontSpec{})
		t.Cleanup(ed.Close)
		if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
			t.Fatal(err)
		}
		if _, why := d.Status(); why != clashText(p) {
			t.Errorf("nothing of the person's: %q, want %q", why, clashText(p))
		}
	})
	t.Run("clean_dropped_rest_kept", func(t *testing.T) {
		d, _, _, p, _ := reopenTab(t, "ONE\ntwo\n")
		reopenLook(t, d, true)
		d.mu.Lock()
		snap := d.Buf.Snapshot()
		_, ok1 := d.saveTicketLocked(snap, false, filestore.Options{}, false, nil)
		_, ok2 := d.saveTicketLocked(snap, false, filestore.Options{}, false, nil)
		d.mu.Unlock()
		if !ok1 || !ok2 {
			t.Fatalf("premise: saves did not start/queue: %v %v", ok1, ok2)
		}
		d.WaitSave()
		ed := NewEditor(d, port.FontSpec{})
		t.Cleanup(ed.Close)
		if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
			t.Fatal(err)
		}
		if _, why := d.Status(); why != clashText(p)+"; not saved" {
			t.Errorf("nothing of the person's, re-asked: %q, want %q", why, clashText(p)+"; not saved")
		}
	})
}

// An away question whose words hold createHint, on a tab with nothing of
// the person's: Status says writesBack's refusal instead, exactly.
func TestStatusAwayCreateHintBecomesRefusal(t *testing.T) {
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
	ed.TextInput().ReplaceText(0, 0, "MINE ")
	if err := os.RemoveAll(sub); err != nil {
		t.Fatal(err)
	}
	if !d.Save(false) {
		t.Fatal("premise: the save did not start")
	}
	d.WaitSave()
	if _, err := ed.Exec(&nopHost{}, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	raw, back := d.reason, d.writesBackLocked(d.Buf.Snapshot())
	d.mu.Unlock()
	if !strings.Contains(raw, createHint(p)) || back == "" {
		t.Fatalf("premise: the question %q holds no createHint, or writesBack is %q", raw, back)
	}
	if _, why := d.Status(); why != back {
		t.Errorf("Status %q, want writesBack's %q", why, back)
	}
}
