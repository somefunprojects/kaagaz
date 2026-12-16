package view

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// rev2DotStore wraps filestore.Local with a controllable one-shot or persistent
// read gate, optional one-shot read panic, and optional ErrUnknownOutcome.
type rev2DotStore struct {
	filestore.Local
	name string

	mu        sync.Mutex
	readGate  chan struct{}
	readIn    chan struct{}
	gateOnce  bool
	panicOnce bool
	lost      bool
	readCount int
}

func (s *rev2DotStore) Unwrap() filestore.Store { return s.Local }

func (s *rev2DotStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if filepath.Base(name) == s.name {
		s.mu.Lock()
		g, in, once, doPanic := s.readGate, s.readIn, s.gateOnce, s.panicOnce
		if once && g != nil {
			s.readGate = nil
		}
		if doPanic {
			s.panicOnce = false
		}
		s.readCount++
		s.mu.Unlock()
		if doPanic {
			panic("rev2 injected read panic")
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
	return s.Local.Read(ctx, name)
}

func (s *rev2DotStore) Replace(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	if filepath.Base(name) == s.name {
		s.mu.Lock()
		lost := s.lost
		s.mu.Unlock()
		if lost {
			return filestore.Result{}, filestore.ErrUnknownOutcome
		}
	}
	return s.Local.Replace(ctx, name, expect, h, content, opt)
}

// BIG (Attack 1 — snap mismatch across lookOnce's I/O):
// lookOnce snapshots `was = d.closeStateLocked(d.Buf.Snapshot())` BEFORE
// Store.Read, then lookLanded compares `was` against `d.closeStateLocked(d.Buf.Snapshot())`
// AFTER Store.Read. When a clean document is edited while Store.Read is in
// flight (typing takes no d.mu and does not bump lookSeq) and Store.Read
// returns the exact new buffer bytes, cleanAsFileLocked transitions the edited
// revision from KeptUnsaved -> KeptClean, but `was` (from the older rev) and
// `now` (after cleanAsFileLocked) are both KeptClean and [state, reason] stayed
// [SaveIdle, ""], so lookLanded asks 0 frames and the painted dots stay stale.
func TestZZRev2DotLookEditDuringReadHidesCleanWake(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gate, in := make(chan struct{}), make(chan struct{}, 1)
	st := &rev2DotStore{Local: filestore.Local{Poll: time.Hour}, name: "a.go"}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var wakes atomic.Int32
	d.SetWake(func() { wakes.Add(1) })
	if d.CloseState().Owed() || d.CloseState().Unsaved() {
		t.Fatalf("premise: opened document should be clean, got %+v", d.CloseState())
	}

	// Agent writes "one\ntwo\n" on disk; gate the look's Store.Read.
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.readGate, st.readIn = gate, in
	st.mu.Unlock()
	released := false
	defer func() {
		if !released {
			close(gate)
		}
	}()

	done := make(chan struct{})
	go func() {
		defer close(done)
		d.look(onEvent)
	}()
	select {
	case <-in:
	case <-time.After(3 * time.Second):
		t.Fatal("premise: look did not reach Store.Read")
	}

	// While Store.Read is in flight (after lookOnce already recorded was=KeptClean),
	// the buffer is edited to "one\ntwo\n" -> dirty (dots painted on screen).
	sfSet(t, d, "one\ntwo\n")
	if cs := d.CloseState(); !cs.Owed() || !cs.Unsaved() {
		t.Fatalf("premise: edit should make document Owed & Unsaved, got %+v", cs)
	}
	wakes.Store(0)

	// Release Store.Read: lookLanded sees holdsLocked == true and runs cleanAsFileLocked.
	close(gate)
	released = true
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("premise: look did not finish")
	}

	if cs := d.CloseState(); cs.Owed() || cs.Unsaved() {
		t.Fatalf("premise: settled state should be clean after look, got %+v", cs)
	}
	if n := wakes.Load(); n == 0 {
		t.Fatalf("CloseState().Owed() and Unsaved() changed true -> false under lookLanded (edit landed during Store.Read), yet 0 frames were asked")
	}
}

// BIG (Attack 1 — placeForLook heal wake lost to a concurrent look):
// placeForLook clears d.away and d.state inside lookClearAway WITHOUT waking,
// relying on lookLanded to wake because `was` had DiskConflict=true. If a
// second look (e.g. CheckDisk) runs while the first look is in Store.Read, the
// second look sees was.DiskConflict=false, commits (bumping lookSeq) with 0
// wakes, and causes the first look to be refused as stale and retry with
// was.DiskConflict=false -> 0 wakes total even though DiskConflict went true->false.
func TestZZRev2DotLookConcurrentLookDropsAwayHealWake(t *testing.T) {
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
	st := &rev2DotStore{Local: filestore.Local{Poll: time.Hour}, name: "a.go"}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var wakes atomic.Int32
	d.SetWake(func() { wakes.Add(1) })
	sfSet(t, d, "one\ntwo\n")

	// Move folder away -> away question shown (DiskConflict=true).
	if err := os.Rename(sub, subOld); err != nil {
		t.Fatal(err)
	}
	d.look(onEvent)
	if !d.CloseState().DiskConflict {
		t.Fatalf("premise: expected DiskConflict while folder moved away, got %+v", d.CloseState())
	}

	// Move folder back; hold ONLY Look 1's Store.Read so Look 2 can commit first.
	if err := os.Rename(subOld, sub); err != nil {
		t.Fatal(err)
	}
	gate, in := make(chan struct{}), make(chan struct{}, 1)
	st.mu.Lock()
	st.readGate, st.readIn, st.gateOnce = gate, in, true
	st.mu.Unlock()
	released := false
	defer func() {
		if !released {
			close(gate)
		}
	}()
	wakes.Store(0)

	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		d.look(onEvent)
	}()
	select {
	case <-in:
	case <-time.After(3 * time.Second):
		t.Fatal("premise: Look 1 did not reach Store.Read")
	}
	if d.CloseState().DiskConflict {
		t.Fatalf("premise: Look 1's placeForLook should already have cleared DiskConflict, got %+v", d.CloseState())
	}

	// Concurrent Look 2 (e.g. CheckDisk) runs while Look 1 is in Store.Read.
	d.CheckDisk()

	// Release Look 1; it is refused as stale (lookSeq moved by Look 2) and retries.
	close(gate)
	released = true
	select {
	case <-done1:
	case <-time.After(3 * time.Second):
		t.Fatal("premise: Look 1 did not finish")
	}

	if d.CloseState().DiskConflict {
		t.Fatalf("premise: DiskConflict should remain cleared, got %+v", d.CloseState())
	}
	if n := wakes.Load(); n == 0 {
		t.Fatalf("DiskConflict changed true -> false (SaveDiskChanged -> SaveIdle) in placeForLook, yet concurrent look dropped the wake (0 frames asked)")
	}
}

// SMALL (Attack 1 / R100 — Store.Read panic after placeForLook cleared away):
// If Store.Read panics after placeForLook cleared d.away/d.state, lookPanicked
// asks 0 frames and a subsequent look sees DiskConflict=false from the start,
// so 0 frames are ever asked.
func TestZZRev2DotLookReadPanicDropsAwayHealWake(t *testing.T) {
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
	st := &rev2DotStore{Local: filestore.Local{Poll: time.Hour}, name: "a.go"}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var wakes atomic.Int32
	d.SetWake(func() { wakes.Add(1) })
	sfSet(t, d, "one\ntwo\n")

	if err := os.Rename(sub, subOld); err != nil {
		t.Fatal(err)
	}
	d.look(onEvent)
	if !d.CloseState().DiskConflict {
		t.Fatalf("premise: expected DiskConflict while folder moved away, got %+v", d.CloseState())
	}

	if err := os.Rename(subOld, sub); err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.panicOnce = true
	st.mu.Unlock()
	wakes.Store(0)

	var panicked atomic.Bool
	safego.Run("rev2 panic test", func(string, any, []byte) { panicked.Store(true) }, func() {
		d.look(onEvent)
	})
	if !panicked.Load() {
		t.Fatal("premise: injected read panic did not happen")
	}
	// A subsequent look succeeds cleanly.
	d.look(onEvent)

	if d.CloseState().DiskConflict {
		t.Fatalf("premise: DiskConflict should be cleared, got %+v", d.CloseState())
	}
	if n := wakes.Load(); n == 0 {
		t.Fatalf("DiskConflict changed true -> false in placeForLook before Store.Read panicked, yet 0 frames were asked across panic + follow-up look")
	}
}
