// Promise (Marks): Marks are not fenced (their queue belongs to the file), but
// nothing may START a new marks.json write after Done.
package embed

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZNeon6DoneMarksFateStartsNoNewWriteAfterDone replaces
// TestZZNeonDoneMarksFateStartsNewWriteAfterDone (whose setup let finish's
// flush succeed before Done). It checks both paths where marks remain unwritten
// at Done with no write in flight:
//   - before_finish_flush: finish() is stalled before reaching b.Flush, so
//     sealAndSay() runs marksFate() at Done while the disk is healthy again.
//   - after_finish_flush_failed: finish()'s b.Flush runs while the disk fails
//     (leaving the writer idle with unwritten changes), then the disk recovers
//     after Done.
//
// In both cases, Err() at Done must wrap ErrMarksNotWritten and nothing may
// start a brand-new marks.json write after Done.
func TestZZNeon6DoneMarksFateStartsNoNewWriteAfterDone(t *testing.T) {
	t.Run("before_finish_flush", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "state")
		release := make(chan struct{})
		var relOnce sync.Once
		let := func() { relOnce.Do(func() { close(release) }) }

		// Hold Watch on the first Open so finish() blocks on e.create.Lock()
		// past doneBy and never reaches its b.Flush before Done.
		st := &stuckReadStore{
			Store:   newMemStore(map[string]string{"/ws/a.go": sample}),
			name:    "/ws/a.go",
			watch:   true,
			entered: make(chan struct{}),
			release: release,
		}
		m := &fakeMaker{}
		ed, err := newEditor(Options{Root: "/ws", Store: st, StateDir: dir, CloseWait: 50 * time.Millisecond}, m.make)
		if err != nil {
			t.Fatal(err)
		}
		marksPath := filepath.Join(ed.state.dir, "marks.json")

		failedOnce := make(chan struct{})
		var failFlag atomic.Bool
		failFlag.Store(true)
		var wroteAfterFail atomic.Int32
		var hookOnce sync.Once
		h := func(p string) error {
			if filepath.Clean(p) != filepath.Clean(marksPath) {
				return nil
			}
			if failFlag.Load() {
				hookOnce.Do(func() { close(failedOnce) })
				return errors.New("simulated disk full")
			}
			wroteAfterFail.Add(1)
			time.Sleep(120 * time.Millisecond)
			return nil
		}
		revStoreWriteHook.Store(&h)
		t.Cleanup(func() {
			let()
			<-ed.Done()
			revStoreWriteHook.Store(nil)
			reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
		})

		if err := ed.Attach(1); err != nil {
			t.Fatal(err)
		}
		<-ed.ready
		if err := ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x77}, Title: "failed-first"}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-failedOnce:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: initial marks write never ran")
		}
		time.Sleep(80 * time.Millisecond)
		if _, err := os.Stat(marksPath); err == nil {
			t.Fatal("premise: marks.json should not exist after failed write")
		}

		// Disk is healthy again, and no marks write is in flight.
		failFlag.Store(false)

		if err := ed.Open("a.go", Lines{}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-st.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("premise: stuck Watch never began")
		}

		ed.CloseDiscard()
		select {
		case <-ed.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("Done never closed")
		}
		if _, err := os.Stat(marksPath); err == nil {
			t.Fatal("premise: marks.json already existed at Done")
		}
		if err := ed.Err(); !errors.Is(err, ErrMarksNotWritten) {
			t.Fatalf("Err() at Done = %v, want ErrMarksNotWritten", err)
		}

		// Release finish()'s stall after Done too: neither marksFate() nor the
		// resuming finish() may start a new marks.json write after Done.
		let()
		deadline := time.Now().Add(600 * time.Millisecond)
		for time.Now().Before(deadline) {
			if wroteAfterFail.Load() > 0 {
				t.Fatalf("started a new marks.json write after Done (count=%d)", wroteAfterFail.Load())
			}
			if _, err := os.Stat(marksPath); err == nil {
				t.Fatalf("marks.json appeared after Done (count=%d)", wroteAfterFail.Load())
			}
			time.Sleep(20 * time.Millisecond)
		}
	})

	t.Run("after_finish_flush_failed", func(t *testing.T) {
		root, dir := stateRoot(t)
		r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
		r.open("a.go", Lines{})
		r.settle()
		marksPath := filepath.Join(r.ed.state.dir, "marks.json")

		var failFlag atomic.Bool
		failFlag.Store(true)
		var failedCount atomic.Int32
		var wroteAfterDone atomic.Int32
		var doneClosed atomic.Bool
		h := func(p string) error {
			if filepath.Clean(p) != filepath.Clean(marksPath) {
				return nil
			}
			if doneClosed.Load() {
				wroteAfterDone.Add(1)
			}
			if failFlag.Load() {
				failedCount.Add(1)
				return errors.New("simulated disk full")
			}
			return nil
		}
		revStoreWriteHook.Store(&h)
		t.Cleanup(func() {
			revStoreWriteHook.Store(nil)
			reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
		})

		if err := r.ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x78}, Title: "failed-flush"}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "initial marks write failed", func() bool { return failedCount.Load() >= 1 })
		time.Sleep(50 * time.Millisecond)

		closeOK(t, r.ed)
		select {
		case <-r.ed.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("Done never closed")
		}
		doneClosed.Store(true)
		if failedCount.Load() < 2 {
			t.Fatalf("premise: expected finish's Flush to attempt a retry and fail (failedCount=%d)", failedCount.Load())
		}
		if _, err := os.Stat(marksPath); err == nil {
			t.Fatal("premise: marks.json should not exist after failed Flush")
		}
		if err := r.ed.Err(); !errors.Is(err, ErrMarksNotWritten) {
			t.Fatalf("Err() at Done = %v, want ErrMarksNotWritten", err)
		}

		// Disk recovers after Done: nothing may start a new marks write.
		failFlag.Store(false)
		deadline := time.Now().Add(400 * time.Millisecond)
		for time.Now().Before(deadline) {
			if wroteAfterDone.Load() > 0 {
				t.Fatalf("started a new marks.json write after Done (count=%d)", wroteAfterDone.Load())
			}
			if _, err := os.Stat(marksPath); err == nil {
				t.Fatalf("marks.json appeared after Done")
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}
