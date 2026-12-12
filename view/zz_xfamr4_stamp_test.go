package view_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// TestZZXfamr4StampSureFalseWhenDiskChangedOrConflicted attacks Document.StampSure
// across every external-write polling / conflict path where d.CheckDisk() has
// already read the disk and recorded that the file differs from d.seen (d.disk /
// d.state == SaveDiskChanged / d.DiskConflict() / d.ext.pending), without
// setting d.ext.isLanding or d.ext.unsure.
//
// In every subcase, d.Buf and d.seen remain at the old content, d.ext.isLanding
// is false and d.ext.unsure is 0, so StampSure() returns sure=true with the
// stale text and stale onDisk=true. Callers such as the folded-items cache
// rely on StampSure() to decide whether the file is unchanged and give a tick.
func TestZZXfamr4StampSureFalseWhenDiskChangedOrConflicted(t *testing.T) {
	const orig = "package a\n\nfunc A() int { return 111 }\n"
	const changed = "package a\n\nfunc A() int { return 999 }\n"

	t.Run("DeletedOnDisk", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte(orig), 0o644); err != nil {
			t.Fatal(err)
		}
		d, err := view.OpenDocument(context.Background(), filestore.Local{}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()

		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()
		st, why := d.Status()
		if !d.DiskConflict() || st != view.SaveDiskChanged || why != "deleted" {
			t.Fatalf("premise: expected DiskConflict deleted, got conflict=%v st=%v why=%q", d.DiskConflict(), st, why)
		}

		snap, onDisk, mod, f, sure := d.StampSure()
		if sure {
			t.Errorf("StampSure() returned sure=true after CheckDisk detected deleted file on disk (textLen=%d onDisk=%v mod=%v fmt=%+v)",
				snap.Text().Len(), onDisk, mod, f)
		}
	})

	t.Run("ReplacedWithDirectory", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte(orig), 0o644); err != nil {
			t.Fatal(err)
		}
		d, err := view.OpenDocument(context.Background(), filestore.Local{}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()

		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()
		st, why := d.Status()
		if !d.DiskConflict() || st != view.SaveDiskChanged || why != "no longer a file" {
			t.Fatalf("premise: expected DiskConflict 'no longer a file', got conflict=%v st=%v why=%q", d.DiskConflict(), st, why)
		}

		snap, onDisk, mod, f, sure := d.StampSure()
		if sure {
			t.Errorf("StampSure() returned sure=true after CheckDisk detected file replaced by directory (textLen=%d onDisk=%v mod=%v fmt=%+v)",
				snap.Text().Len(), onDisk, mod, f)
		}
	})

	t.Run("PendingExternalWrite", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "a.go")
		if err := os.WriteFile(p, []byte(orig), 0o644); err != nil {
			t.Fatal(err)
		}
		d, err := view.OpenDocument(context.Background(), filestore.Local{}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()

		if err := os.WriteFile(p, []byte(changed), 0o644); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()
		st, _ := d.Status()
		if st != view.SaveDiskChanged || !d.CanMergeDisk() {
			t.Fatalf("premise: expected pending disk write (SaveDiskChanged + CanMergeDisk), got st=%v canMerge=%v", st, d.CanMergeDisk())
		}

		snap, onDisk, mod, f, sure := d.StampSure()
		if sure {
			t.Errorf("StampSure() returned sure=true while an unmerged disk change is pending (textLen=%d onDisk=%v mod=%v fmt=%+v)",
				snap.Text().Len(), onDisk, mod, f)
		}
	})

	t.Run("ReadOnlyBadUTF8ModifiedOnDisk", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "a.go")
		bad := []byte("package a\n// bad \xff\nfunc A() int { return 111 }\n")
		if err := os.WriteFile(p, bad, 0o644); err != nil {
			t.Fatal(err)
		}
		d, err := view.OpenDocument(context.Background(), filestore.Local{}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		if !d.Buf.Snapshot().ReadOnly() {
			t.Fatal("premise: invalid UTF-8 file did not open read-only")
		}

		if err := os.WriteFile(p, []byte(changed), 0o644); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()
		st, _ := d.Status()
		if st != view.SaveDiskChanged || d.CanMergeDisk() {
			t.Fatalf("premise: expected SaveDiskChanged with CanMergeDisk=false on read-only tab, got st=%v canMerge=%v", st, d.CanMergeDisk())
		}

		snap, onDisk, mod, f, sure := d.StampSure()
		if sure {
			t.Errorf("StampSure() returned sure=true on read-only tab after CheckDisk detected disk modification (textLen=%d onDisk=%v mod=%v fmt=%+v)",
				snap.Text().Len(), onDisk, mod, f)
		}
	})

	t.Run("AwayMovedFolderThenUndo", func(t *testing.T) {
		dir := t.TempDir()
		sub := filepath.Join(dir, "sub")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(sub, "a.go")
		if err := os.WriteFile(p, []byte(orig), 0o644); err != nil {
			t.Fatal(err)
		}
		d, err := view.OpenDocument(context.Background(), filestore.Local{}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()

		// Dirty the buffer so placeForLook does not silently rebind when sub/ moves.
		cur := d.Buf.Snapshot()
		cs, err := change.New(cur.Text().Len(), change.Replace{Start: cur.Text().Len(), End: cur.Text().Len(), Text: "// draft\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		if !d.Modified() {
			t.Fatal("premise: document not modified")
		}

		// Rename folder away and put different bytes at the original path.
		if err := os.Rename(sub, filepath.Join(dir, "sub_old")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(changed), 0o644); err != nil {
			t.Fatal(err)
		}

		d.CheckDisk()
		if !d.DiskConflict() {
			t.Fatalf("premise: expected DiskConflict after folder rename while dirty, got status=(%v, %q)", func() view.SaveState { s, _ := d.Status(); return s }(), func() string { _, r := d.Status(); return r }())
		}

		// Undo back to orig while the away conflict stands and disk holds changed.
		if _, err := d.Hist.Undo(view.Human); err != nil {
			t.Fatalf("premise: undo failed: %v", err)
		}
		if d.Modified() || !d.DiskConflict() {
			t.Fatalf("premise: expected clean buffer with standing DiskConflict, got mod=%v conflict=%v", d.Modified(), d.DiskConflict())
		}

		snap, onDisk, mod, f, sure := d.StampSure()
		if sure {
			t.Errorf("StampSure() returned sure=true while away DiskConflict stands after folder rename and undo (textLen=%d onDisk=%v mod=%v fmt=%+v)",
				snap.Text().Len(), onDisk, mod, f)
		}
	})
}
