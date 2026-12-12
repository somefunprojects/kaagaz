// Promises 4 & 5: Err right after Done already names what may not be kept
// (including ErrMarksNotWritten) and already shows ErrStopped after any panic
// in Close's work.
package embed

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

type zzNeon8SlowUnwrittenStore struct {
	reviewdoc.Store
	flushWait   time.Duration
	flushPanic  bool
	unwrittenCh chan struct{}
	unwrittenFn func() error
	once        sync.Once
}

func (s *zzNeon8SlowUnwrittenStore) Flush(d time.Duration) error {
	wait := s.flushWait
	if wait == 0 && d > 120*time.Millisecond {
		wait = d - 120*time.Millisecond
	}
	if wait > 0 {
		time.Sleep(wait)
	}
	if s.flushPanic {
		panic("marks Flush boom near doneBy")
	}
	return nil
}

func (s *zzNeon8SlowUnwrittenStore) Failure() error          { return nil }
func (s *zzNeon8SlowUnwrittenStore) OnFailure(func()) func() { return func() {} }
func (s *zzNeon8SlowUnwrittenStore) Unwritten() error {
	if s.unwrittenCh != nil {
		s.once.Do(func() { close(s.unwrittenCh) })
	}
	if s.unwrittenFn != nil {
		return s.unwrittenFn()
	}
	return nil
}

// TestZZNeon8DoneClosesWhileSealAndSayStillRunning checks Promises 4 & 5:
// sealAndSay guards with a boolean e.doneClosed (not sync.Once). If letGoState
// enters sealAndSay shortly before doneBy, sets e.doneClosed = true, and is
// still running marksFate() when awaitDone's doneBy timer fires, awaitDone's
// call to sealAndSay sees e.doneClosed == true and returns immediately, closing
// Done BEFORE marksFate records ErrMarksNotWritten (or ErrStopped on panic).
func TestZZNeon8DoneClosesWhileSealAndSayStillRunning(t *testing.T) {
	hcLax(t)
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r.open("a.go", Lines{})
	r.settle()

	unwrittenDone := make(chan struct{})
	r.ed.marks = &zzNeon8SlowUnwrittenStore{
		Store:      r.ed.marks,
		flushPanic: true,
		unwrittenFn: func() error {
			defer close(unwrittenDone)
			time.Sleep(350 * time.Millisecond) // crosses doneBy while sealAndSay is mid-flight
			return fmt.Errorf("%w: 1 change not in marks.json", ErrMarksNotWritten)
		},
	}

	closeOK(t, r.ed)
	waitDone(t, r.ed)

	// Immediately after <-Done(), Err() must ALREADY include ErrMarksNotWritten.
	errAtDone := r.ed.Err()
	<-unwrittenDone
	if !errors.Is(errAtDone, ErrMarksNotWritten) {
		t.Fatalf("Promise 4: Done closed while letGoState's sealAndSay was still running marksFate; Err() right after Done = %v (later Err() = %v), want ErrMarksNotWritten", errAtDone, r.ed.Err())
	}
}

// TestZZNeon8DoneClosesBeforeReleaseBookPanicRecorded checks Promise 5 (R100):
// in finish(), defer e.letGoState() runs BEFORE defer e.releaseBook() and closes
// e.released. When CloseWait expires before finishWork finishes, awaitDone waits
// only on <-e.released, so Done closes before e.releaseBook() runs: a panic in
// releaseBook is missing from Err() immediately after <-Done().
func TestZZNeon8DoneClosesBeforeReleaseBookPanicRecorded(t *testing.T) {
	hcLax(t)
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 30 * time.Millisecond})
	r.open("a.go", Lines{})
	r.settle()

	// Finish work in ~90ms: past CloseWait (30ms) so awaitDone is waiting on
	// <-e.released, well before doneBy (~2.03s).
	r.ed.marks = &zzNeon8SlowUnwrittenStore{
		Store:     r.ed.marks,
		flushWait: 90 * time.Millisecond,
	}
	unbookDone := make(chan struct{})
	r.ed.mu.Lock()
	r.ed.unbook = func() {
		defer close(unbookDone)
		time.Sleep(80 * time.Millisecond)
		panic("releaseBook boom")
	}
	r.ed.mu.Unlock()

	closeOK(t, r.ed)
	waitDone(t, r.ed)

	errAtDone := r.ed.Err()
	<-unbookDone
	if !errors.Is(errAtDone, ErrStopped) {
		waitFor(t, "late ErrStopped after Done", func() bool { return errors.Is(r.ed.Err(), ErrStopped) })
		t.Fatalf("Promise 5 (R100): Done closed on e.released before finish()'s deferred releaseBook ran; Err() right after Done = %v (later Err() = %v), want ErrStopped", errAtDone, r.ed.Err())
	}
}
