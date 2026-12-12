package embed

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

func hydDoneTempDir(t *testing.T, prefix string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func hydDoneSnapDir(dir string) map[string]string {
	out := map[string]string{}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range ents {
		fi, err := e.Info()
		if err != nil {
			continue
		}
		data, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		out[e.Name()] = fmt.Sprintf("%d:%d:%x", fi.Size(), fi.ModTime().UnixNano(), data)
	}
	return out
}

// hydDoneSlowStatStore wraps a filestore.Store and delays Stat on a named suffix.
type hydDoneSlowStatStore struct {
	filestore.Store
	targetSuffix string
	delay        time.Duration
	release      <-chan struct{}
	entered      chan struct{}
	once         sync.Once
}

func (s *hydDoneSlowStatStore) Stat(ctx context.Context, name string) (filestore.Identity, error) {
	if strings.HasSuffix(filepath.ToSlash(name), s.targetSuffix) {
		s.once.Do(func() {
			if s.entered != nil {
				close(s.entered)
			}
		})
		if s.release != nil {
			<-s.release
		} else if s.delay > 0 {
			time.Sleep(s.delay)
		}
	}
	return s.Store.Stat(ctx, name)
}

// TestZZHydDoneMarksWriteOneSecBlocksPastFlushWaitWritesAfterDone tests
// Claim (1): with CloseWait 50ms (and 0) and a disk that blocks each write
// 1 s, queuing a second mark while the first is in flight causes Flush(1s)
// in Close's work to time out at ~1s (< CloseWait+2s), Done closes early,
// and the second mark still writes marks.json into StateDir ~1s AFTER Done.
func TestZZHydDoneMarksWriteOneSecBlocksPastFlushWaitWritesAfterDone(t *testing.T) {
	for _, cw := range []time.Duration{50 * time.Millisecond, 0} {
		t.Run(fmt.Sprintf("CloseWait_%v", cw), func(t *testing.T) {
			root := localRoot(t)
			dir := hydDoneTempDir(t, "hyd-done-1s-")
			canon, err := filepath.EvalSymlinks(dir)
			if err != nil {
				t.Fatal(err)
			}
			marksPath := filepath.Join(canon, "marks.json")

			h := func(p string) error {
				if filepath.Clean(p) == filepath.Clean(marksPath) {
					time.Sleep(1 * time.Second)
				}
				return nil
			}
			revStoreWriteHook.Store(&h)
			t.Cleanup(func() {
				revStoreWriteHook.Store(nil)
				reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
			})

			r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: cw})
			r.open("a.go", Lines{})
			r.settle()

			m1 := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{1}, Title: "first"}
			m2 := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{2}, Title: "second"}
			if err := r.ed.marks.Put(m1); err != nil {
				t.Fatal(err)
			}
			time.Sleep(50 * time.Millisecond) // write 1 is now inside the 1s hook
			if err := r.ed.marks.Put(m2); err != nil {
				t.Fatal(err)
			}

			t0 := time.Now()
			closeOK(t, r.ed)
			select {
			case <-r.ed.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("Done never closed")
			}
			doneAt := time.Since(t0)
			snapAtDone := hydDoneSnapDir(canon)

			// Watch StateDir for 3s after Done: nothing may write into StateDir
			// unless Close's work was stuck past CloseWait + 2s.
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if later := hydDoneSnapDir(canon); !maps.Equal(snapAtDone, later) {
					t.Fatalf("CloseWait=%v (Done at %v): StateDir changed after Done:\n at Done: %v\n later:   %v",
						cw, doneAt, snapAtDone, later)
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
}

// TestZZHydDoneMarksWriteWithinReleaseWaitFalseErr tests Claim (1): when
// CloseWait is short (1ns or 50ms) and a mark write finishes within
// releaseWait (e.g. 400ms), marks.json IS written before Done closes, yet
// Close's waiter checks marksFate at CloseWait before waiting for released,
// so Err() falsely reports ErrMarksNotWritten.
func TestZZHydDoneMarksWriteWithinReleaseWaitFalseErr(t *testing.T) {
	for _, cw := range []time.Duration{time.Nanosecond, 50 * time.Millisecond} {
		t.Run(fmt.Sprintf("CloseWait_%v", cw), func(t *testing.T) {
			root := localRoot(t)
			dir := hydDoneTempDir(t, "hyd-done-false-err-")
			canon, err := filepath.EvalSymlinks(dir)
			if err != nil {
				t.Fatal(err)
			}
			marksPath := filepath.Join(canon, "marks.json")

			h := func(p string) error {
				if filepath.Clean(p) == filepath.Clean(marksPath) {
					time.Sleep(400 * time.Millisecond)
				}
				return nil
			}
			revStoreWriteHook.Store(&h)
			t.Cleanup(func() {
				revStoreWriteHook.Store(nil)
				reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
			})

			r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: cw})
			r.open("a.go", Lines{})
			r.settle()

			m1 := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x31}, Title: "written-before-done"}
			if err := r.ed.marks.Put(m1); err != nil {
				t.Fatal(err)
			}
			time.Sleep(20 * time.Millisecond)

			closeOK(t, r.ed)
			select {
			case <-r.ed.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("Done never closed")
			}

			ms, merr := reviewdoc.NewFileStore(marksPath).Marks("s")
			if merr != nil || len(ms) != 1 {
				t.Fatalf("marks at Done = %v, %v; want 1 mark written", ms, merr)
			}
			if err := r.ed.Err(); err != nil {
				t.Fatalf("CloseWait=%v: mark WAS written before Done, yet Err() = %v", cw, err)
			}
		})
	}
}

// TestZZHydDoneDiskBlocksForeverBound tests Claim (2) for CloseWait 0, 1 ns,
// and 50 ms when marks.json blocks forever and when a Store blocks forever:
// Done must close within effective CloseWait + 2 s.
func TestZZHydDoneDiskBlocksForeverBound(t *testing.T) {
	loadbudget.Watch(t)
	for _, tc := range []struct {
		name      string
		cw        time.Duration
		effective time.Duration
	}{
		{"zero", 0, 2 * time.Second},
		{"one_ns", time.Nanosecond, 0},
		{"fifty_ms", 50 * time.Millisecond, 50 * time.Millisecond},
	} {
		t.Run(tc.name+"/marks_forever", func(t *testing.T) {
			root := localRoot(t)
			dir := hydDoneTempDir(t, "hyd-done-forever-marks-")
			canon, err := filepath.EvalSymlinks(dir)
			if err != nil {
				t.Fatal(err)
			}
			marksPath := filepath.Join(canon, "marks.json")
			release := make(chan struct{})
			var once sync.Once
			h := func(p string) error {
				if filepath.Clean(p) == filepath.Clean(marksPath) {
					<-release
				}
				return nil
			}
			revStoreWriteHook.Store(&h)
			t.Cleanup(func() {
				once.Do(func() { close(release) })
				revStoreWriteHook.Store(nil)
				reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
			})

			r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: tc.cw})
			r.open("a.go", Lines{})
			r.settle()
			if err := r.ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x41}}); err != nil {
				t.Fatal(err)
			}
			time.Sleep(20 * time.Millisecond)

			t0 := time.Now()
			closeOK(t, r.ed)
			select {
			case <-r.ed.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("Done never closed")
			}
			el := time.Since(t0)
			maxWait := loadbudget.Budget(tc.effective + 2*time.Second + 500*time.Millisecond)
			if el > maxWait {
				t.Fatalf("CloseWait=%v: Done waited %v, want <= %v", tc.cw, el, maxWait)
			}
			if err := r.ed.Err(); !errors.Is(err, ErrMarksNotWritten) {
				t.Fatalf("Err() = %v, want ErrMarksNotWritten", err)
			}
		})

		t.Run(tc.name+"/store_forever", func(t *testing.T) {
			dir := hydDoneTempDir(t, "hyd-done-forever-store-")
			entered := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			t.Cleanup(func() { once.Do(func() { close(release) }) })

			st := &hydDoneSlowStatStore{
				Store:        newMemStore(map[string]string{"/ws/a.go": sample, "/ws/b.go": sample}),
				targetSuffix: "/b.go",
				release:      release,
				entered:      entered,
			}
			r := newRig(t, Options{Root: "/ws", Store: st, StateDir: dir, CloseWait: tc.cw})
			r.open("a.go", Lines{})
			if err := r.ed.Open("b.go", Lines{}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("b.go Stat never entered")
			}

			t0 := time.Now()
			closeOK(t, r.ed)
			select {
			case <-r.ed.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("Done never closed")
			}
			el := time.Since(t0)
			maxWait := loadbudget.Budget(tc.effective + 2*time.Second + 500*time.Millisecond)
			if el > maxWait {
				t.Fatalf("CloseWait=%v: Done waited %v, want <= %v", tc.cw, el, maxWait)
			}
			if err := r.ed.Err(); !errors.Is(err, ErrNotKept) {
				t.Errorf("CloseWait=%v: Store hung forever and session.json not written, yet Err() = %v (want ErrNotKept)", tc.cw, err)
			}
		})
	}
}

// TestZZHydDoneRemoveStateDirRightAfterDoneCleanAndWatch3s verifies that
// on a fast disk with CloseWait 1ns and 50ms, session.json, marks.json, and
// comments.jsonl are complete at Done, RemoveAll succeeds, and watching 3 s
// sees no new files appear afterwards.
func TestZZHydDoneRemoveStateDirRightAfterDoneCleanAndWatch3s(t *testing.T) {
	for _, cw := range []time.Duration{time.Nanosecond, 50 * time.Millisecond} {
		t.Run(fmt.Sprintf("CloseWait_%v", cw), func(t *testing.T) {
			root := localRoot(t)
			dir := hydDoneTempDir(t, "hyd-done-remove-")
			r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: cw})
			r.open("a.go", Lines{From: 2, To: 2})
			r.comment("a.go", Lines{3, 3}, "saved draft")
			r.settle()
			if err := r.ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x55}, Title: "ok"}); err != nil {
				t.Fatal(err)
			}
			closeOK(t, r.ed)
			select {
			case <-r.ed.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("Done never closed")
			}
			if err := r.ed.Err(); err != nil {
				t.Fatalf("clean close Err() = %v", err)
			}
			if err := os.RemoveAll(dir); err != nil {
				t.Fatalf("RemoveAll right after Done: %v", err)
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				ents, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				if len(ents) > 0 {
					t.Fatalf("new files appeared in StateDir after Done+RemoveAll: %v", ents)
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
}

// TestZZHydDoneGoroutineCountAfterDone checks that closing cleanly with
// StateDir (open, comment, mark, pending poke timer) leaves no leaked
// goroutines after Done (and after saveAfter 1s).
func TestZZHydDoneGoroutineCountAfterDone(t *testing.T) {
	runOne := func(cw time.Duration) {
		root := localRoot(t)
		dir := hydDoneTempDir(t, "hyd-done-goroutines-")
		r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: cw})
		r.open("a.go", Lines{})
		r.comment("a.go", Lines{3, 3}, "g")
		r.settle()
		if err := r.ed.marks.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x61}}); err != nil {
			t.Fatal(err)
		}
		closeOK(t, r.ed)
		select {
		case <-r.ed.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("Done never closed")
		}
		<-r.ed.ev.gone
	}
	// Warm up once so one-time background goroutines (if any) are initialized.
	runOne(50 * time.Millisecond)
	time.Sleep(1200 * time.Millisecond)
	runtime.GC()
	base := runtime.NumGoroutine()

	runOne(50 * time.Millisecond)
	// Allow Close's waiter / poke timer (saveAfter = 1s) to settle.
	deadline := time.Now().Add(2500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if cur := runtime.NumGoroutine(); cur <= base+1 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	if cur := runtime.NumGoroutine(); cur > base+1 {
		buf := make([]byte, 1<<16)
		n := runtime.Stack(buf, true)
		t.Fatalf("goroutine count after Done: got %d, baseline %d\n%s", cur, base, buf[:n])
	}
}
