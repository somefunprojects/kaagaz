package reviewdoc

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestZZHydCanonicalSymlinkToSymlink tests Claim (5): a StateDir path that is a
// symlink to a symlink shares one writer with the real path, keeping writes in order.
func TestZZHydCanonicalSymlinkToSymlink(t *testing.T) {
	real := t.TempDir()
	mid := filepath.Join(t.TempDir(), "mid")
	if err := os.Symlink(real, mid); err != nil {
		t.Fatal(err)
	}
	top := filepath.Join(t.TempDir(), "top")
	if err := os.Symlink(mid, top); err != nil {
		t.Fatal(err)
	}
	pa := filepath.Join(real, "marks.json")
	pb := filepath.Join(top, "marks.json")

	a := NewFileStore(pa)
	b := NewFileStore(pb)
	if a.w != b.w {
		t.Fatalf("symlink-to-symlink %q and real %q got different writers", pb, pa)
	}

	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var firstWrite atomic.Bool
	onWrite(t, pa, func() {
		if firstWrite.CompareAndSwap(false, true) {
			<-release
		}
	})

	x := Mark{Scope: "s", Content: ContentID{1}, Title: "x"}
	a.Put(x)
	time.Sleep(20 * time.Millisecond)
	xu := x
	xu.Title = "u" // R115: the 1-bit payload was Unread
	b.Put(xu)
	once.Do(func() { close(release) })
	if err := b.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := a.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	got := fileMarks(t, pa, "s")
	if u, ok := got[x.Content]; !ok || !u {
		t.Fatalf("after ordered writes through real and symlink-to-symlink, unread=%v present=%v, want unread=true", u, ok)
	}
}

// TestZZHydOnFailureFailSucceedFailWakesEachRun tests Claim (4): a write that
// fails, then succeeds, then fails wakes OnFailure at the start of each failing run.
func TestZZHydOnFailureFailSucceedFailWakesEachRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marks.json")
	st := NewFileStore(path)

	var shouldFail atomic.Bool
	shouldFail.Store(true)
	errDisk := errors.New("disk full")
	h := func(p string) error {
		if filepath.Clean(p) == filepath.Clean(st.w.store.path) && shouldFail.Load() {
			return errDisk
		}
		return nil
	}
	storeWriteHook.Store(&h)
	t.Cleanup(func() {
		shouldFail.Store(false)
		storeWriteHook.Store(nil)
		st.Flush(5 * time.Second)
	})

	var wakes atomic.Int32
	stop := st.OnFailure(func() { wakes.Add(1) })
	defer stop()

	// Run 1: fail
	st.Put(Mark{Scope: "s", Content: ContentID{1}})
	if err := st.Flush(2 * time.Second); !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("run 1 Flush = %v, want ErrMarksNotWritten", err)
	}
	if w := wakes.Load(); w != 1 {
		t.Fatalf("after run 1 failure, wakes = %d, want 1", w)
	}

	// Run 2: succeed
	shouldFail.Store(false)
	st.Put(Mark{Scope: "s", Content: ContentID{2}})
	if err := st.Flush(2 * time.Second); err != nil {
		t.Fatalf("run 2 Flush = %v, want nil", err)
	}
	if w := wakes.Load(); w != 1 {
		t.Fatalf("after run 2 success, wakes = %d, want 1", w)
	}

	// Run 3: fail again
	shouldFail.Store(true)
	st.Put(Mark{Scope: "s", Content: ContentID{3}})
	if err := st.Flush(2 * time.Second); !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("run 3 Flush = %v, want ErrMarksNotWritten", err)
	}
	if w := wakes.Load(); w != 2 {
		t.Fatalf("after run 3 failure, wakes = %d, want 2", w)
	}
}
