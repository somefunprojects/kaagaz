package view_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

type rev1f5Store struct {
	filestore.Store
	panicRead   atomic.Bool
	unknownSave atomic.Bool
}

func (s *rev1f5Store) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if s.panicRead.Load() {
		panic("rev1f5 injected read panic")
	}
	return s.Store.Read(ctx, name)
}

func (s *rev1f5Store) Replace(ctx context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	if s.unknownSave.Load() {
		return filestore.Result{}, filestore.ErrUnknownOutcome
	}
	return s.Store.Replace(ctx, name, expect, newHash, content, opt)
}

func (s *rev1f5Store) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, errors.ErrUnsupported
}

// TestZZRev1F5GoneAfterUnreadableRecreate proves that after a file is deleted
// (Gone=true), re-created on disk as an unreadable file (mode 0000, EACCES),
// and checked via CheckDisk, lookLanded ignores the non-ErrNotRegular error
// and leaves d.diskRead=true, !d.disk.Exists intact — so Gone() stays true
// for a file that now exists on disk (unreadable).
func TestZZRev1F5GoneAfterUnreadableRecreate(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "d.txt")
	if err := os.WriteFile(p, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := view.OpenDocument(context.Background(), filestore.Local{Root: dir}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	rev := d.Buf.Snapshot().Rev()
	if !d.Gone(rev) {
		t.Fatalf("premise: expected Gone=true after delete")
	}

	if err := os.WriteFile(p, []byte("recreated secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(p, 0o644)
	if f, err := os.Open(p); err == nil {
		f.Close()
		t.Skip("file is still readable (running as root?)")
	}

	d.CheckDisk()
	if d.Gone(rev) {
		t.Errorf("Gone(rev)=true after file was re-created unreadable (chmod 0000) and CheckDisk ran")
	}
}

// TestZZRev1F5GoneOnDanglingSymlink proves that a dangling symlink on disk
// (both replacing a regular file and a symlink whose target was removed) makes
// filestore.Local.Read return ENOENT (!id.Exists, Linked: true), so Gone()
// reports true even though a symlink entry exists at the path on disk.
func TestZZRev1F5GoneOnDanglingSymlink(t *testing.T) {
	t.Run("RegularReplacedByDanglingSymlink", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "d.txt")
		if err := os.WriteFile(p, []byte("hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		d, err := view.OpenDocument(context.Background(), filestore.Local{Root: dir}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()

		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("missing_target.txt", p); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()
		rev := d.Buf.Snapshot().Rev()
		if d.Gone(rev) {
			t.Errorf("Gone(rev)=true when path is a dangling symlink (exists on disk as symlink -> missing_target.txt)")
		}
	})

	t.Run("RegularReplacedByDanglingSymlinkMissingParent", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "d.txt")
		if err := os.WriteFile(p, []byte("hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		d, err := view.OpenDocument(context.Background(), filestore.Local{Root: dir}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()

		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		// Dangling symlink pointing through a missing parent directory:
		// resolveConfinedHow hits ENOENT on the intermediate dir, dropping
		// linked=true so even id.Linked and d.linked stay false.
		if err := os.Symlink("missing_dir/target.txt", p); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()
		rev := d.Buf.Snapshot().Rev()
		if d.Gone(rev) {
			t.Errorf("Gone(rev)=true when path is a dangling symlink through a missing dir (exists on disk as symlink -> missing_dir/target.txt)")
		}
	})

	t.Run("SymlinkTargetRemoved", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target.txt")
		p := filepath.Join(dir, "d.txt")
		if err := os.WriteFile(target, []byte("hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("target.txt", p); err != nil {
			t.Fatal(err)
		}
		d, err := view.OpenDocument(context.Background(), filestore.Local{Root: dir}, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()

		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()
		rev := d.Buf.Snapshot().Rev()
		if d.Gone(rev) {
			t.Errorf("Gone(rev)=true when symlink d.txt still exists on disk and only its target was removed")
		}
	})
}

// TestZZRev1F5GoneAfterLookPanic proves that when a look panics after the file
// was deleted and re-created, lookPanicked marks d.lookOwed=true without
// clearing d.diskRead, and Gone() does not check !d.lookOwed — so Gone()
// stays true over a file that now exists on disk.
func TestZZRev1F5GoneAfterLookPanic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "d.txt")
	if err := os.WriteFile(p, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &rev1f5Store{Store: filestore.Local{Root: dir}}
	d, err := view.OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	rev := d.Buf.Snapshot().Rev()
	if !d.Gone(rev) {
		t.Fatalf("premise: expected Gone=true after delete")
	}

	if err := os.WriteFile(p, []byte("recreated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st.panicRead.Store(true)
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		d.CheckDisk()
	}()
	if !panicked {
		t.Fatal("premise: expected CheckDisk to panic")
	}

	if d.Gone(rev) {
		t.Errorf("Gone(rev)=true after look panicked over a re-created file (lookOwed is true)")
	}
}

// TestZZRev1F5GoneAfterFolderReplacedReadOnly proves that for a clean read-only
// tab whose file was deleted (Gone=true), replacing its parent folder with a
// new folder holding a new file at the same path causes placeForLook ->
// awayLocked to set d.away=Moved without clearing d.diskRead, so Gone() stays
// true while the file exists at the path and Status says "leads to another file".
func TestZZRev1F5GoneAfterFolderReplacedReadOnly(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(sub, "d.txt")
	// Invalid UTF-8 opens read-only in buffer.Open.
	if err := os.WriteFile(p, []byte("abc\xffdef\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := view.OpenDocument(context.Background(), filestore.Local{Root: dir}, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if !d.Buf.Snapshot().ReadOnly() {
		t.Fatal("premise: expected read-only buffer")
	}

	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	rev := d.Buf.Snapshot().Rev()
	if !d.Gone(rev) {
		t.Fatalf("premise: expected Gone=true after delete on read-only tab")
	}

	if err := os.Rename(sub, filepath.Join(dir, "sub_old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("new file content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	sv, why := d.Status()
	if sv != view.SaveDiskChanged || !strings.Contains(why, "another file") {
		t.Fatalf("premise: expected SaveDiskChanged away question, got (%v, %q)", sv, why)
	}

	if d.Gone(rev) {
		t.Errorf("Gone(rev)=true after parent folder was replaced with a new file at %s (Status=%q)", p, why)
	}
}

// TestZZRev1F5GoneWhileSaveInDoubt proves that when a save's outcome is
// unknown (InDoubt=true) and the user undoes back to savedRev (!Modified),
// deleting the file sets d.diskRead=true, !d.disk.Exists via lookLanded's
// inDoubtLocked branch, and Gone() returns true even though an in-doubt save
// may still land on disk.
func TestZZRev1F5GoneWhileSaveInDoubt(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "d.txt")
	if err := os.WriteFile(p, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &rev1f5Store{Store: filestore.Local{Root: dir}}
	d, err := view.OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// Edit and save with unknown outcome -> InDoubt=true.
	snap := d.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: 0, End: 0, Text: "X"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	st.unknownSave.Store(true)
	if !d.Save(false) {
		t.Fatal("premise: Save did not start")
	}
	d.WaitSave()
	if !d.InDoubt() {
		t.Fatal("premise: expected InDoubt=true")
	}

	// Undo back to savedRev so !Modified() while InDoubt() remains true.
	if _, err := d.Hist.Undo(view.Human); err != nil {
		t.Fatal(err)
	}
	if d.Modified() {
		t.Fatal("premise: expected !Modified() after undo")
	}
	if !d.InDoubt() {
		t.Fatal("premise: expected InDoubt=true after undo")
	}

	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	rev := d.Buf.Snapshot().Rev()
	if d.Gone(rev) {
		t.Errorf("Gone(rev)=true while a save is InDoubt (outcome unknown)")
	}
}
