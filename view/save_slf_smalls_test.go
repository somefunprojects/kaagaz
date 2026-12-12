package view

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func TestSaveSLFPanicInAllBoundReadPathsReleasesFoldersOnClose(t *testing.T) {
	t.Run("ghostSame in placeForSave", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(top, "dir")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "a.go")
		writeAside(t, p, "base\n")
		before := filestore.HeldDirs()
		st := &srStore{Local: filestore.Local{Poll: time.Hour}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		d.SetOnPanic(func(string, any, []byte) {})
		// Edit the buffer to "edited\n", remove dir and recreate it with "edited\n"
		// so placeForSave reaches ghostSame (p == filestore.Removed).
		s := d.Buf.Snapshot()
		cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: s.Text().Len(), Text: "edited\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: s.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeAside(t, p, "edited\n")
		var once atomic.Bool
		st.mu.Lock()
		st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
			if once.CompareAndSwap(false, true) {
				panic("slf: ghostSame read panic")
			}
		}
		st.mu.Unlock()
		d.Save(false)
		d.WaitSave()
		if !once.Load() {
			t.Fatal("premise: ghostSame read never panicked")
		}
		d.Close()
		if n := filestore.HeldDirs(); n != before {
			t.Fatalf("held dirs after Close = %d, want %d", n, before)
		}
	})

	t.Run("reloadFn via reloadRead rebind", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(top, "dir")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "a.go")
		writeAside(t, p, "base\n")
		before := filestore.HeldDirs()
		st := &srStore{Local: filestore.Local{Poll: time.Hour}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		d.SetOnPanic(func(string, any, []byte) {})
		if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeAside(t, p, "OTHER\n")
		var once atomic.Bool
		st.mu.Lock()
		st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
			if once.CompareAndSwap(false, true) {
				panic("slf: reloadRead rebind panic")
			}
		}
		st.mu.Unlock()
		if err := d.TryReload(); err != nil {
			t.Fatalf("TryReload: %v", err)
		}
		d.WaitSave()
		if !once.Load() {
			t.Fatal("premise: reload read never panicked")
		}
		d.Close()
		if n := filestore.HeldDirs(); n != before {
			t.Fatalf("held dirs after Close = %d, want %d", n, before)
		}
	})

	t.Run("reopenRemoved in placeForLook", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(top, "dir")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "a.go")
		writeAside(t, p, "base\n")
		before := filestore.HeldDirs()
		st := &srStore{Local: filestore.Local{Poll: time.Hour}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		d.SetOnPanic(func(string, any, []byte) {})
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeAside(t, p, "OTHER\n")
		var once atomic.Bool
		st.mu.Lock()
		st.onAfterRd = func(context.Context, string, []byte, filestore.Identity, error) {
			if once.CompareAndSwap(false, true) {
				panic("slf: reopenRemoved panic")
			}
		}
		st.mu.Unlock()
		func() {
			defer func() { _ = recover() }()
			d.CheckDisk()
		}()
		d.WaitSave()
		if !once.Load() {
			t.Fatal("premise: reopenRemoved read never panicked")
		}
		d.Close()
		if n := filestore.HeldDirs(); n != before {
			t.Fatalf("held dirs after Close = %d, want %d", n, before)
		}
	})
}

func TestSaveSLFReadOnlyTabAwayQuestionLabelsRestoreAndClose(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "bad \xc3\x28 bytes\n")
	before := filestore.HeldDirs()
	d, _ := slOpen(t, p)
	if d.ReadOnlyReason() == "" {
		t.Fatal("premise: opened read-only")
	}

	dir2 := filepath.Join(top, "dir2")
	if err := os.Rename(dir, dir2); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "OTHER\n")
	d.CheckDisk()
	d.WaitSave()

	st, why := d.Status()
	if st != SaveDiskChanged || !d.DiskConflict() {
		t.Fatalf("expected SaveDiskChanged and DiskConflict, got (%v, %q) DiskConflict=%v", st, why, d.DiskConflict())
	}
	for _, bad := range []string{"not saved", "Save again", "Save As", "drop your edits"} {
		if strings.Contains(why, bad) {
			t.Errorf("read-only away question contains %q: %q", bad, why)
		}
	}
	if !strings.Contains(why, "Reload") {
		t.Errorf("read-only away question missing Reload hint: %q", why)
	}

	ed := NewEditor(d, port.FontSpec{Family: "Mono", Size: 14})
	strip, warn := ed.StatusText()
	if !warn {
		t.Errorf("expected warning status strip, got warn=false (%q)", strip)
	}
	if strings.Contains(strip, "overwrite") {
		t.Errorf("read-only status strip must not offer overwrite: %q", strip)
	}
	if !strings.Contains(strip, "reload from disk") {
		t.Errorf("read-only status strip missing reload from disk: %q", strip)
	}

	// Restore the original folder: the away question must end.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir2, dir); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk()
	d.WaitSave()
	if d.DiskConflict() {
		st, why := d.Status()
		t.Fatalf("question did not end after folder restored: (%v, %q)", st, why)
	}
	if st, why := d.Status(); st != SaveIdle {
		t.Fatalf("expected SaveIdle after folder restored, got (%v, %q)", st, why)
	}

	// Replace again and Close with the question shown.
	if err := os.Rename(dir, dir2); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "OTHER\n")
	d.CheckDisk()
	d.WaitSave()
	if !d.DiskConflict() || !d.CloseState().Asks() {
		t.Fatalf("expected DiskConflict and Asks before Close, got conflict=%v cs=%+v", d.DiskConflict(), d.CloseState())
	}
	d.Close()
	if n := filestore.HeldDirs(); n != before {
		t.Fatalf("held dirs after Close with question shown = %d, want %d", n, before)
	}
}

func TestSaveSLFCleanEditableTabStillFollowsSilently(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.go")
	writeAside(t, p, "base\n")
	d, _ := slOpen(t, p)

	if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "OTHER\n")
	d.CheckDisk()
	d.MergeDisk(Agent)
	d.WaitSave()
	if got := d.Buf.Snapshot().Text().String(); got != "OTHER\n" {
		st, why := d.Status()
		t.Fatalf("clean editable tab did not follow silently: buf=%q Status=(%v, %q)", got, st, why)
	}
	if d.DiskConflict() {
		t.Fatalf("clean editable tab raised DiskConflict after silent follow")
	}
}

func TestSaveSLFReadOnlyReloadTakesPathContent(t *testing.T) {
	t.Run("roBytes reloaded with valid text becomes editable without undo to bad bytes", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(top, "dir")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "a.go")
		writeAside(t, p, "bad \xc3\x28 bytes\n")
		d, _ := slOpen(t, p)
		if d.ReadOnlyReason() == "" {
			t.Fatal("premise: opened read-only")
		}
		ed := NewEditor(d, port.FontSpec{Family: "Mono", Size: 14})

		if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeAside(t, p, "OTHER\n")
		d.CheckDisk()
		d.WaitSave()
		if !d.DiskConflict() {
			t.Fatalf("premise: expected read-only away question")
		}

		if err := d.TryReload(); err != nil {
			t.Fatalf("TryReload: %v", err)
		}
		d.WaitSave()
		if got := d.Buf.Snapshot().Text().String(); got != "OTHER\n" {
			t.Fatalf("text after reload = %q, want %q", got, "OTHER\n")
		}
		if d.DiskConflict() {
			t.Fatalf("DiskConflict still set after reload")
		}
		if ro := d.ReadOnlyReason(); ro != "" {
			t.Fatalf("ReadOnlyReason after reloading valid text = %q, want empty", ro)
		}
		if d.Modified() {
			t.Fatalf("Modified() = true after reload")
		}
		// Human undo must not restore the old U+FFFD lossy text.
		ed.Exec(&nopHost{}, "edit.undo", Args{})
		if got := d.Buf.Snapshot().Text().String(); got != "OTHER\n" {
			t.Fatalf("edit.undo reverted reload of read-only file to %q", got)
		}
	})

	t.Run("roBytes reloaded with other invalid bytes takes new bytes", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(top, "a.go")
		writeAside(t, p, "first \xff\n")
		d, _ := slOpen(t, p)

		writeAside(t, p, "second \xfe\n")
		if err := d.TryReload(); err != nil {
			t.Fatalf("TryReload: %v", err)
		}
		d.WaitSave()
		if got := d.Buf.Snapshot().Text().String(); got != "second \ufffd\n" {
			t.Fatalf("text after reload = %q, want %q", got, "second \ufffd\n")
		}
		if d.ReadOnlyReason() == "" {
			t.Fatalf("expected still read-only after reloading invalid UTF-8")
		}
		if d.Modified() {
			t.Fatalf("Modified() = true after reload")
		}
	})

	t.Run("fixed read-only reloaded stays fixed and non-undoable", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(top, "a.go")
		writeAside(t, p, "v1\n")
		d, _ := slOpen(t, p)
		d.SetFixed("read-only")
		ed := NewEditor(d, port.FontSpec{Family: "Mono", Size: 14})

		writeAside(t, p, "v2\n")
		if err := d.TryReload(); err != nil {
			t.Fatalf("TryReload: %v", err)
		}
		d.WaitSave()
		if got := d.Buf.Snapshot().Text().String(); got != "v2\n" {
			t.Fatalf("text after reload = %q, want %q", got, "v2\n")
		}
		if !d.Buf.Snapshot().Fixed() || d.ReadOnlyReason() != "read-only" {
			t.Fatalf("fixed state lost: fixed=%v reason=%q", d.Buf.Snapshot().Fixed(), d.ReadOnlyReason())
		}
		ed.Exec(&nopHost{}, "edit.undo", Args{})
		if got := d.Buf.Snapshot().Text().String(); got != "v2\n" || d.Modified() {
			t.Fatalf("undo modified fixed doc: text=%q modified=%v", got, d.Modified())
		}
	})
}
