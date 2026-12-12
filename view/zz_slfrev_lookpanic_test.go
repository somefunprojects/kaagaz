package view

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// BIG: lookPanicked (view/document.go:1287-1292,1328-1352) checks only
// d.inFlight != nil || d.seen != seen. Because editor has neither lookMu nor
// an epoch counter, any newer look whose outcome leaves d.seen unchanged (a
// clean re-check, a pending disk change, a deleted-file question) has the same
// d.seen. When an older concurrent look then panics, lookPanicked passes the
// guard and overwrites the newer look's state with SaveDiskChanged/DiskConflict
// (and clears ext.pending).
func TestZZSLFRevStaleLookPanicClobbersNewerCleanLookAndPendingMerge(t *testing.T) {
	t.Run("newer clean look overwritten with DiskConflict", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(top, "a.go")
		writeAside(t, p, "base\n")

		st := &srStore{Local: filestore.Local{Poll: time.Hour}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		d.SetOnPanic(func(string, any, []byte) {})

		held := make(chan struct{})
		release := make(chan struct{})
		var first atomic.Bool
		st.mu.Lock()
		st.onBeforeRd = func(context.Context, string) {
			if first.CompareAndSwap(false, true) {
				close(held)
				<-release
				panic("slfrev: stale look panicked")
			}
		}
		st.mu.Unlock()

		staleDone := make(chan struct{})
		go func() {
			defer close(staleDone)
			defer func() { _ = recover() }()
			d.CheckDisk()
		}()
		<-held

		// Newer look runs to completion while the stale look is blocked and
		// confirms the file is unchanged (SaveIdle, DiskConflict=false).
		d.CheckDisk()
		if sv, why := d.Status(); sv != SaveIdle || d.DiskConflict() {
			t.Fatalf("premise: newer clean look got (%v, %q) DiskConflict=%v", sv, why, d.DiskConflict())
		}

		// Now the stale look resumes and panics.
		close(release)
		<-staleDone

		if sv, why := d.Status(); d.DiskConflict() || sv != SaveIdle {
			t.Fatalf("BIG: stale look panic overwrote newer clean look: Status=(%v, %q) DiskConflict=%v", sv, why, d.DiskConflict())
		}
	})

	t.Run("newer look pending disk change wiped by stale look panic", func(t *testing.T) {
		top, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(top, "a.go")
		writeAside(t, p, "base\n")

		st := &srStore{Local: filestore.Local{Poll: time.Hour}}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		d.SetOnPanic(func(string, any, []byte) {})

		held := make(chan struct{})
		release := make(chan struct{})
		var first atomic.Bool
		st.mu.Lock()
		st.onBeforeRd = func(context.Context, string) {
			if first.CompareAndSwap(false, true) {
				close(held)
				<-release
				panic("slfrev: stale look panicked")
			}
		}
		st.mu.Unlock()

		staleDone := make(chan struct{})
		go func() {
			defer close(staleDone)
			defer func() { _ = recover() }()
			d.CheckDisk()
		}()
		<-held

		// Agent edits disk and a newer look observes it (ext.pending=true, d.seen unchanged).
		writeAside(t, p, "agent\n")
		d.CheckDisk()
		if !d.CanMergeDisk() || d.DiskConflict() {
			sv, why := d.Status()
			t.Fatalf("premise: newer look should mark pending merge, got CanMergeDisk=%v DiskConflict=%v Status=(%v, %q)", d.CanMergeDisk(), d.DiskConflict(), sv, why)
		}

		// Stale look resumes and panics: must not wipe ext.pending or raise a conflict.
		close(release)
		<-staleDone

		if !d.CanMergeDisk() || d.DiskConflict() {
			sv, why := d.Status()
			t.Fatalf("BIG: stale look panic wiped newer look's pending merge: CanMergeDisk=%v DiskConflict=%v Status=(%v, %q)", d.CanMergeDisk(), d.DiskConflict(), sv, why)
		}
	})
}

// BIG: When a save is refused with an armed away question (view/document.go:1026),
// d.seen does not change and d.inFlight returns to nil. An older concurrent look
// that then panics passes lookPanicked's guard (view/document.go:1337) and calls
// clearAwayAllLocked() (view/document.go:1340-1343), disarming the user's armed
// away answer so their next cmd-S (to create the file when nothing is at the path)
// is refused again instead of creating it.
func TestZZSLFRevStaleLookPanicDisarmsRefusedSaveAwayQuestion(t *testing.T) {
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

	st := &srStore{Local: filestore.Local{Poll: time.Hour}}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.SetOnPanic(func(string, any, []byte) {})

	// Edit buffer so cmd-S writes "mine\n".
	s := d.Buf.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: s.Text().Len(), Text: "mine\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Buf.Apply(buffer.Tx{Actor: Human, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	held := make(chan struct{})
	release := make(chan struct{})
	var first atomic.Bool
	st.mu.Lock()
	st.onBeforeRd = func(context.Context, string) {
		if first.CompareAndSwap(false, true) {
			close(held)
			<-release
			panic("slfrev: stale look panicked after away refusal")
		}
	}
	st.mu.Unlock()

	staleDone := make(chan struct{})
	go func() {
		defer close(staleDone)
		defer func() { _ = recover() }()
		d.CheckDisk()
	}()
	<-held

	// Move dir away (nothing at p) and press cmd-S: refuses and arms the away question.
	if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
		t.Fatal(err)
	}
	d.Save(false)
	d.WaitSave()
	if !d.DiskConflict() {
		sv, why := d.Status()
		t.Fatalf("premise: expected armed away question after refused save, got (%v, %q)", sv, why)
	}

	// Stale look now panics: must not clear or disarm the armed away question.
	close(release)
	<-staleDone

	// Second cmd-S is the user's armed answer: nothing is at p, so it should create p.
	d.Save(false)
	d.WaitSave()
	got, rerr := os.ReadFile(p)
	if rerr != nil || string(got) != "mine\n" {
		sv, why := d.Status()
		t.Fatalf("BIG: stale look panic disarmed the armed away question; second cmd-S did not create %s: read=(%q, %v) Status=(%v, %q)", p, string(got), rerr, sv, why)
	}
}
