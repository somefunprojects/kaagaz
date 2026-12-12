package view

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// TestZZNeon3R106ReloadDuringRunningSaveRetiresIt attacks the promise:
// "A reload retires older saves" and "The editor never says 'saved' for, and
// never silently keeps, text written by a discarded, superseded or cancelled save."
// When a save is running (e.g. slow or hung in Replace), calling Reload()
// must retire that save instead of failing to start and letting the save
// land as SaveSaved.
func TestZZNeon3R106ReloadDuringRunningSaveRetiresIt(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "orig\n")
	st := &replaceHoldStore{reached: make(chan struct{}), release: make(chan struct{})}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		select {
		case <-st.release:
		default:
			close(st.release)
		}
		d.Close()
	})

	r39Type(t, d, "orig", "stale ")
	t1, ok := d.SaveTicket(false)
	if !ok {
		t.Fatal("premise: save did not start")
	}
	select {
	case <-st.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: save never reached store")
	}

	// Person asks to reload from disk while the save is still in flight.
	// Front ruling 2026-11-26: the reload is refused with a reason, never
	// waits and never retires the save; the save is the person's and lands.
	if err := d.TryReload(); !errors.Is(err, ErrSaveUnderWay) || err.Error() != "reload after the save ends" {
		t.Fatalf("Reload during a running save: %v, want ErrSaveUnderWay (\"reload after the save ends\")", err)
	}
	if d.Reload() {
		t.Fatal("Reload() started during a running save")
	}
	if o, _ := d.Outcome(t1); o != SaveRunning {
		t.Fatalf("ticket %d after a refused Reload() during save: %v, want SaveRunning (the save goes on)", t1, o)
	}
	close(st.release)
	d.WaitSave()

	if st, why := d.Status(); st != SaveSaved {
		t.Fatalf("the person's save after a refused Reload(): %v (%q), want SaveSaved", st, why)
	}
}

// panicAfterWriteHoldStore blocks in Replace until released, writes the bytes
// to disk via filestore.Local, and then panics.
type panicAfterWriteHoldStore struct {
	filestore.Local
	once    sync.Once
	reached chan struct{}
	release chan struct{}
}

func (s *panicAfterWriteHoldStore) Replace(ctx context.Context, name string, expect filestore.Expect, newHash filestore.Hash, content []byte, opt filestore.Options) (filestore.Result, error) {
	s.once.Do(func() { close(s.reached) })
	<-s.release
	if _, err := s.Local.Replace(ctx, name, expect, newHash, content, opt); err != nil {
		return filestore.Result{}, err
	}
	panic("store panicked after writing")
}

// TestZZNeon3R106HungRetiredSavePanicsAfterWriting attacks:
// "a hung save whose store call panics after writing" (direct view.Document /
// standalone ui store without embed's hostStore).
// When a retired hung save writes to disk and then panics in Replace,
// flightPanicked returns early because d.inFlight != done: it neither calls
// d.look(onEvent) (so the document never notices the ghost on a non-watching
// store) nor calls ghostReturned (so the ghost record leaks in the ghost book
// forever even after being asked about).
func TestZZNeon3R106HungRetiredSavePanicsAfterWriting(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "orig\n")
	st := &panicAfterWriteHoldStore{
		Local:   filestore.Local{Poll: time.Hour},
		reached: make(chan struct{}),
		release: make(chan struct{}),
	}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	panicked := make(chan struct{}, 1)
	d.SetOnPanic(func(string, any, []byte) {
		select {
		case panicked <- struct{}{}:
		default:
		}
	})
	t.Cleanup(func() {
		select {
		case <-st.release:
		default:
			close(st.release)
		}
		d.Close()
	})

	r39Type(t, d, "orig", "discarded ")
	t1, ok := d.SaveTicket(false)
	if !ok {
		t.Fatal("premise: save did not start")
	}
	select {
	case <-st.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: save never reached store")
	}

	d.Discard()
	d.WaitSave() // waits for FlightDiscard reload of "orig\n"
	if got := d.Buf.Snapshot().Text().String(); got != "orig\n" {
		t.Fatalf("premise: buffer after Discard is %q, want %q", got, "orig\n")
	}
	if o, _ := d.Outcome(t1); o != SaveRetired {
		t.Fatalf("premise: ticket %d is %v, want SaveRetired", t1, o)
	}

	// Hung store call writes "discarded orig\n" and then panics.
	close(st.release)
	select {
	case <-panicked:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: store panic never reached OnPanic")
	}
	if got := readFile(t, p); got != "discarded orig\n" {
		t.Fatalf("premise: file holds %q", got)
	}

	// Wait briefly for detached panic handler to trigger a look, as a normal
	// detached write does (document.go:863 d.look(onEvent)).
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && !d.CanMergeDisk() && !d.DiskConflict() {
		time.Sleep(10 * time.Millisecond)
	}
	if !d.CanMergeDisk() && !d.DiskConflict() {
		t.Fatalf("after retired hung save wrote and panicked, document never looked at disk (CanMergeDisk=%v, DiskConflict=%v, Status=%v)",
			d.CanMergeDisk(), d.DiskConflict(), func() SaveState { s, _ := d.Status(); return s }())
	}
}
