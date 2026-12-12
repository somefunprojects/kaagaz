package view

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Reviewer (discard tests, simplify-2 row 11): three tests that pin what
// Discard must do under "Discard lands or fails" (no Undiscard). Written
// before the change; each says what it holds today in the report.

// zzDiscardStore is the local store with no watching, and two armed
// seams: the next Replace is held inside the store until released, and
// the next Read is held, or fails, until released.
type zzDiscardStore struct {
	filestore.Local

	repArmed   atomic.Bool
	repReached chan struct{}
	repRelease chan struct{}

	readArmed   atomic.Bool
	readReached chan struct{}
	readRelease chan struct{}

	mu      sync.Mutex
	readErr error
}

func newZZDiscardStore() *zzDiscardStore {
	return &zzDiscardStore{
		repReached: make(chan struct{}), repRelease: make(chan struct{}),
		readReached: make(chan struct{}), readRelease: make(chan struct{}),
	}
}

func (s *zzDiscardStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if s.readArmed.CompareAndSwap(true, false) {
		close(s.readReached)
		<-s.readRelease
	}
	s.mu.Lock()
	err := s.readErr
	s.mu.Unlock()
	if err != nil {
		return nil, filestore.Identity{}, err
	}
	return s.Local.Read(ctx, name)
}

func (s *zzDiscardStore) Replace(ctx context.Context, name string, e filestore.Expect, h filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	if s.repArmed.CompareAndSwap(true, false) {
		close(s.repReached)
		<-s.repRelease
	}
	return s.Local.Replace(ctx, name, e, h, b, o)
}

func (s *zzDiscardStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

func zzDiscardOpen(t *testing.T, text string) (*Document, *zzDiscardStore, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, text)
	st := newZZDiscardStore()
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d, st, p
}

func zzWait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("premise: %s never happened", what)
	}
}

// zzDiscardPress presses Discard on its own goroutine and returns once
// Discard has returned or is parked inside Discard (the new rule may have
// Discard wait for a save in flight, as Close does). The returned channel
// closes when Discard returns.
func zzDiscardPress(t *testing.T, d *Document) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.Discard()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Millisecond):
		if !waitStack(").Discard(", 5*time.Second, "zzDiscardPress") {
			select {
			case <-done:
			default:
				t.Fatal("premise: Discard neither returned nor is waiting inside Discard")
			}
		}
	}
	return done
}

// 1. A save is already inside Store.Replace when the person presses
// Discard. The save still lands; the discard then ends on the saved text:
// buffer = disk = the saved text, the tab is clean, nothing is asked, and
// no ghost note or clash question appears (the bytes on disk are the
// person's own save, not a discarded text that landed late).
func TestDiscardWithSaveInFlightEndsCleanOnTheSavedText(t *testing.T) {
	d, st, p := zzDiscardOpen(t, "one\n")
	r39Type(t, d, "one", "mine ")
	const saved = "mine one\n"

	st.repArmed.Store(true)
	tk, ok := d.SaveTicket(false)
	if !ok {
		t.Fatal("premise: no save")
	}
	zzWait(t, st.repReached, "the save reaching Store.Replace")

	discarded := zzDiscardPress(t, d) // the save is inside Replace now
	close(st.repRelease)
	zzWait(t, discarded, "Discard returning after the save was let go")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	o, why := d.WaitTicket(ctx, tk)
	d.WaitSave()

	if got := readFile(t, p); got != saved {
		t.Errorf("disk holds %q, want the saved text %q", got, saved)
	}
	if got := r39Text(d); got != saved {
		t.Errorf("buffer holds %q, want the saved text %q", got, saved)
	}
	if o != SaveLanded {
		t.Errorf("the save under way when Discard was pressed ended %v (%q), want landed", o, why)
	}
	if d.Modified() {
		t.Error("the tab is modified, want clean")
	}
	cs := d.CloseState()
	if cs.Kept != KeptClean || cs.Flight != FlightNone || cs.Asks() || cs.Owed() {
		t.Errorf("close state %+v (asks %v, owed %v), want clean, idle, nothing asked", cs, cs.Asks(), cs.Owed())
	}
	if d.Unwritten() {
		t.Error("Unwritten: a close would ask about this tab")
	}
	if s, why := d.Status(); s == SaveDiskChanged || s == SaveFailed {
		t.Errorf("status %v %q, want no question and no failure", s, why)
	}
	if d.DiskConflict() {
		t.Error("a disk conflict (clash question) stands")
	}
	if n := d.GhostNote(); n != "" {
		t.Errorf("ghost note %q, want none: the file holds the person's own save", n)
	}
	if n := d.MergeNote(); n != "" {
		t.Errorf("merge note %q, want none", n)
	}
}

// 2. Discard's reload from disk fails (the store returns an error on
// Read, every time). Discard did not happen: the person's text stays
// exactly as it was, still modified and still unsaved (a close asks about
// it again), and a visible reason says the discard failed and why. The
// wording is free; the reason must name the discard and carry the store's
// error.
func TestDiscardThatCannotReloadLeavesTextAndSaysSo(t *testing.T) {
	d, st, p := zzDiscardOpen(t, "one\ntwo\n")
	r39Type(t, d, "two", "mine ")
	before := r39Text(d)

	readErr := errors.New("zz: the disk cannot be read")
	st.mu.Lock()
	st.readErr = readErr
	st.mu.Unlock()

	<-zzDiscardPress(t, d)
	d.WaitSave()

	if got := r39Text(d); got != before {
		t.Errorf("buffer holds %q, want the person's text unchanged %q", got, before)
	}
	if got := readFile(t, p); got != "one\ntwo\n" {
		t.Errorf("disk holds %q, want it untouched", got)
	}
	if !d.Modified() {
		t.Error("the tab is not modified: the person's unsaved text looks saved")
	}
	cs := d.CloseState()
	if cs.Kept != KeptUnsaved || !cs.Asks() {
		t.Errorf("close state %+v (asks %v), want unsaved and asked about: the discard did not happen, a close must not drop the text silently", cs, cs.Asks())
	}
	s, why := d.Status()
	if why == "" || !strings.Contains(why, readErr.Error()) || !strings.Contains(strings.ToLower(why), "discard") {
		t.Errorf("status %v %q, want a reason that says the discard did not happen, with the store's error %q", s, why, readErr)
	}
}

// 3. The person types while Discard's reload is in flight (its Read is
// held). Today's own rule (ReloadSince, typedSince in reloadFn and
// discardingLocked): an edit of the person's after the discard was pressed
// ends the discard; the reload loads nothing and their text stays, and is
// theirs. So "kept" means: the discard is abandoned, the buffer is the
// text before the discard with the typing applied, it is modified and
// unsaved (a close asks about it), the disk is untouched, and no failure
// is shown (the person chose to keep editing; nothing went wrong).
func TestTypingDuringDiscardReloadIsKept(t *testing.T) {
	d, st, p := zzDiscardOpen(t, "one\n")
	r39Type(t, d, "one", "mine ")

	st.readArmed.Store(true)
	pressed := zzDiscardPress(t, d)
	zzWait(t, st.readReached, "the discard's reload reaching Store.Read")
	r39Type(t, d, "one", "typed ")
	close(st.readRelease)
	zzWait(t, pressed, "Discard returning")
	d.WaitSave()

	const want = "mine typed one\n"
	if got := r39Text(d); got != want {
		t.Errorf("buffer holds %q, want the person's text with the typing kept %q", got, want)
	}
	if got := readFile(t, p); got != "one\n" {
		t.Errorf("disk holds %q, want it untouched", got)
	}
	if !d.Modified() {
		t.Error("the tab is not modified: the typing looks saved")
	}
	cs := d.CloseState()
	if cs.Kept != KeptUnsaved || !cs.Asks() {
		t.Errorf("close state %+v (asks %v), want unsaved and asked about", cs, cs.Asks())
	}
	if s, why := d.Status(); s == SaveFailed || s == SaveDiskChanged {
		t.Errorf("status %v %q, want no failure and no question", s, why)
	}
}
