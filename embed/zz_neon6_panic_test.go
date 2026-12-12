// Promise 4 & 5: A panic in Close's work still releases the StateDir and Err
// after Done still names what was not kept and ErrStopped (R100); a panic in a
// queued StateDir job must not leave stale state or falsely report "maybe kept".
package embed

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

type zzNeon6PanickingBehindStore struct {
	reviewdoc.Store
}

func (zzNeon6PanickingBehindStore) Flush(time.Duration) error { panic("marks Flush boom") }
func (zzNeon6PanickingBehindStore) Failure() error            { return nil }
func (zzNeon6PanickingBehindStore) OnFailure(func()) func()   { return func() {} }
func (zzNeon6PanickingBehindStore) Unwritten() error {
	return errors.New("reviewdoc: review marks not written: 1 change unwritten")
}

// TestZZNeon6PanicInFinishDoneBeforeErrStopped checks Promise 5 (R100):
// when Close's work (finish) panics (e.g. in b.Flush), finish's own deferred
// letGoState() and close(finished) run before safego.Go's Catch records
// e.fault, so Close's waiter closes Done before e.fault is set and Err() read
// immediately after <-Done() misses ErrStopped.
func TestZZNeon6PanicInFinishDoneBeforeErrStopped(t *testing.T) {
	hcLax(t)
	for i := range 5 {
		root, dir := stateRoot(t)
		r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
		r.open("a.go", Lines{})
		r.settle()
		r.ed.marks = zzNeon6PanickingBehindStore{Store: r.ed.marks}

		closeOK(t, r.ed)
		select {
		case <-r.ed.Done():
		case <-time.After(10 * time.Second):
			t.Fatalf("iter %d: Done never closed after Flush panic", i)
		}
		if gotErr := r.ed.Err(); !errors.Is(gotErr, ErrStopped) {
			t.Fatalf("iter %d: Promise 5 (R100): Err() right after <-Done() missed ErrStopped: %v", i, gotErr)
		}
	}
}

// TestZZNeon6PanicInQueuedSessionWriteLeaksLandingAndTemp checks Promise 4 and
// queue survival: if replaceSession panics after landing.Add(1) and before
// Rename, landing is never decremented and the temporary file is never removed,
// so Err() after Done falsely claims "session.json maybe kept: a write of it
// was under way at Done" and leaks session.json.tmp*.
func TestZZNeon6PanicInQueuedSessionWriteLeaksLandingAndTemp(t *testing.T) {
	hcLax(t)
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r.open("a.go", Lines{})
	r.settle()

	var panickedOnce atomic.Bool
	hook := func(d, what string) {
		if filepath.Clean(d) == filepath.Clean(r.ed.state.dir) && what == "session.json" && panickedOnce.CompareAndSwap(false, true) {
			panic("simulated crash in session.json queued job")
		}
	}
	stateJobHook.Store(&hook)
	t.Cleanup(func() { stateJobHook.Store(nil) })

	closeOK(t, r.ed)
	select {
	case <-r.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done never closed after panic in queued session job")
	}

	if _, err := os.Stat(filepath.Join(dir, "session.json")); err == nil {
		t.Fatal("premise: session.json should not exist after panic before Rename")
	}
	gotErr := r.ed.Err()
	if gotErr == nil {
		t.Fatal("Err() = nil, want ErrStopped + ErrNotKept")
	}
	if strings.Contains(gotErr.Error(), "maybe kept") {
		t.Errorf("Promise 4: Err() falsely says 'maybe kept' after session.json job panicked before Rename: %v", gotErr)
	}
	tmps, _ := filepath.Glob(filepath.Join(dir, "session.json.tmp*"))
	if len(tmps) > 0 {
		t.Errorf("leaked temporary session file(s) after panic in queued job: %v", tmps)
	}
}
