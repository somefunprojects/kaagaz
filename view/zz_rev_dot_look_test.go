package view

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// revDotStore wraps filestore.Local with controllable gates and fault injection
// for one base name, used by the dot-look review tests.
type revDotStore struct {
	filestore.Local
	name string

	mu          sync.Mutex
	readGate    chan struct{}
	readIn      chan struct{}
	readErr     error
	replaceGate chan struct{}
	replaceIn   chan struct{}
	lost        bool
	reads       int
}

func (s *revDotStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if filepath.Base(name) == s.name {
		s.mu.Lock()
		g, in, rerr := s.readGate, s.readIn, s.readErr
		s.reads++
		s.mu.Unlock()
		if g != nil {
			select {
			case in <- struct{}{}:
			default:
			}
			select {
			case <-g:
			case <-ctx.Done():
			}
		}
		if rerr != nil {
			return nil, filestore.Identity{}, rerr
		}
	}
	return s.Local.Read(ctx, name)
}

func (s *revDotStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	if filepath.Base(name) == s.name {
		s.mu.Lock()
		lost, g, in := s.lost, s.replaceGate, s.replaceIn
		s.mu.Unlock()
		if lost {
			return filestore.Result{}, filestore.ErrUnknownOutcome
		}
		if g != nil {
			select {
			case in <- struct{}{}:
			default:
			}
			select {
			case <-g:
			case <-ctx.Done():
			}
		}
	}
	return s.Local.Replace(ctx, name, expect, h, content, opt)
}

// Attack 4 / 5: lookLanded compares d.Buf.Saved() instead of d.modifiedLocked(snap)
// (or CloseState). When d.Buf.Saved() already equals snap.Rev() while d.ext.haveBase
// makes Modified() true (and state == SaveIdle, inDoubt == false, saveFailed == ""),
// an agent write of the buffer's exact bytes clears CloseState().Owed() and
// CloseState().Unsaved() from true to false without changing any of lookLanded's
// 5 compared fields, so lookLanded asks zero frames.
func TestZZRevDotLookModifiedClearsWithUnchangedBufSaved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &revDotStore{Local: filestore.Local{Poll: time.Hour}, name: "a.go"}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var wakes atomic.Int32
	d.SetWake(func() { wakes.Add(1) })

	// Step 1: edit to rev 1 and save with lost answer (ErrUnknownOutcome -> in doubt).
	sfSet(t, d, "one\ntwo\n")
	st.mu.Lock()
	st.lost = true
	st.mu.Unlock()
	if !d.Save(false) {
		t.Fatal("premise: save did not start")
	}
	d.WaitSave()
	if !d.InDoubt() {
		t.Fatalf("premise: expected save in doubt, got %+v", d.CloseState())
	}

	// Step 2: edit to rev 2; agent writes rev 2's exact bytes -> cleanAsFileLocked
	// advances Buf.Saved() to rev 2 (document stays KeptInDoubt for rev 1's save).
	sfSet(t, d, "one\ntwo\nthree\n")
	if err := os.WriteFile(path, []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.look(onEvent)
	if d.Buf.Saved() != d.Buf.Snapshot().Rev() {
		t.Fatalf("premise: expected Buf.Saved() == head rev, got %d vs %d", d.Buf.Saved(), d.Buf.Snapshot().Rev())
	}

	// Step 3: lost save of rev 1 lands on disk -> d.landed -> savedAt(rev 1)
	// fails MarkSaved (1 < 2), setting ext.haveBase=true while Buf.Saved() stays 2.
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.look(onEvent)
	if d.InDoubt() || !d.Modified() {
		t.Fatalf("premise: expected resolved doubt and Modified=true, got %+v", d.CloseState())
	}

	// Step 4: agent writes a conflicting line ("FOUR\n") on disk -> merge keeps
	// the buffer's line ("three\n") with 0 edits -> commitMergeLocked leaves
	// state=SaveIdle, reason="", inDoubt=false, saveFailed="", Buf.Saved()==head rev,
	// and ext.haveBase=true so CloseState().Owed() and Unsaved() are BOTH true.
	if err := os.WriteFile(path, []byte("one\ntwo\nFOUR\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldSettle := settleRead
	settleRead = 0
	defer func() { settleRead = oldSettle }()
	d.look(onEvent)
	d.bringIn()
	d.WaitSave()

	csBefore := d.CloseState()
	stBefore, whyBefore := d.Status()
	if !csBefore.Owed() || !csBefore.Unsaved() || stBefore != SaveIdle || whyBefore != "" {
		t.Fatalf("premise: want Owed&Unsaved with SaveIdle before final write; got cs=%+v status=(%v,%q) saved=%d rev=%d",
			csBefore, stBefore, whyBefore, d.Buf.Saved(), d.Buf.Snapshot().Rev())
	}

	// Step 5: agent writes buffer's exact bytes -> cleanAsFileLocked clears Owed/Unsaved.
	wakes.Store(0)
	if err := os.WriteFile(path, []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.look(onEvent)

	csAfter := d.CloseState()
	if csAfter.Owed() || csAfter.Unsaved() {
		t.Fatalf("premise: document should now be clean, got %+v", csAfter)
	}
	if n := wakes.Load(); n == 0 {
		t.Fatalf("CloseState().Owed() and Unsaved() changed true -> false (state=%v, Buf.Saved()=%d unchanged), yet lookLanded asked 0 frames", stBefore, d.Buf.Saved())
	}
}

// Attack 4 / 3: when a document's folder is moved away (DiskConflict=true) and
// then moved back (same folder, same file bytes), placeForLook clears d.away and
// d.state inside lookClearAway BEFORE lookLanded captures `before`, so lookLanded
// sees before==after and asks zero frames.
func TestZZRevDotAwayHealedInPlaceForLookAsksNoFrame(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	subOld := filepath.Join(root, "sub.old")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(sub, "a.go")
	if err := os.WriteFile(path, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &revDotStore{Local: filestore.Local{Poll: time.Hour}, name: "a.go"}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var wakes atomic.Int32
	d.SetWake(func() { wakes.Add(1) })
	sfSet(t, d, "one\ntwo\n")

	// Move folder away -> away question shown.
	if err := os.Rename(sub, subOld); err != nil {
		t.Fatal(err)
	}
	d.look(onEvent)
	if !d.DiskConflict() {
		t.Fatalf("premise: expected DiskConflict while folder moved away, got %+v", d.CloseState())
	}

	// Move the exact same folder back.
	if err := os.Rename(subOld, sub); err != nil {
		t.Fatal(err)
	}
	wakes.Store(0)
	d.look(onEvent)
	if d.DiskConflict() {
		t.Fatalf("premise: expected DiskConflict cleared when folder returned, got %+v", d.CloseState())
	}
	if n := wakes.Load(); n == 0 {
		t.Fatalf("away question cleared (DiskConflict true -> false, SaveDiskChanged -> SaveIdle), yet look asked 0 frames")
	}
}
