package embed

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZHydCloseWaitZeroAndOneNs checks Claim (3): Close with CloseWait=0
// (defaults to 2s) and CloseWait=1ns when marks are not yet written reports
// ErrMarksNotWritten at Done without hanging on a lock.
func TestZZHydCloseWaitZeroAndOneNs(t *testing.T) {
	for _, tc := range []struct {
		name string
		wait time.Duration
	}{
		{name: "zero", wait: 0},
		{name: "one_ns", wait: 1 * time.Nanosecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := localRoot(t)
			dir := t.TempDir()
			canon, err := filepath.EvalSymlinks(dir)
			if err != nil {
				t.Fatal(err)
			}
			marksPath := filepath.Join(canon, "marks.json")

			r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: tc.wait})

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

			st := reviewdoc.NewFileStore(marksPath)
			if err := st.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x11}, Title: "x"}); err != nil {
				t.Fatal(err)
			}
			time.Sleep(20 * time.Millisecond)

			if err := closeEd(r.ed); err != nil {
				t.Fatal(err)
			}
			select {
			case <-r.ed.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("Done never closed")
			}
			if err := r.ed.Err(); !errors.Is(err, ErrMarksNotWritten) {
				t.Fatalf("CloseWait=%v: Err() at Done = %v, want ErrMarksNotWritten", tc.wait, err)
			}
		})
	}
}

// TestZZHydStateDirSymlinkToSymlink checks Claim (5) in embed: a StateDir
// that is a symlink to a symlink shares the same writer as the real dir.
func TestZZHydStateDirSymlinkToSymlink(t *testing.T) {
	root := localRoot(t)
	real := t.TempDir()
	mid := filepath.Join(t.TempDir(), "mid")
	if err := os.Symlink(real, mid); err != nil {
		t.Fatal(err)
	}
	top := filepath.Join(t.TempDir(), "top")
	if err := os.Symlink(mid, top); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, Options{Root: root, StateDir: top, CloseWait: 1 * time.Nanosecond})
	realMarks := filepath.Join(real, "marks.json")

	release := make(chan struct{})
	var once sync.Once
	h := func(p string) error {
		if filepath.Clean(p) == filepath.Clean(realMarks) {
			<-release
		}
		return nil
	}
	revStoreWriteHook.Store(&h)
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		revStoreWriteHook.Store(nil)
		reviewdoc.NewFileStore(realMarks).Flush(10 * time.Second)
	})

	if err := reviewdoc.NewFileStore(realMarks).Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x22}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)

	if err := closeEd(r.ed); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done never closed")
	}
	if err := r.ed.Err(); !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("symlink-to-symlink StateDir: Err() = %v, want ErrMarksNotWritten", err)
	}
}
