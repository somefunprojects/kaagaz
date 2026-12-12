package embed

// Reviewer's attack on Stage 0 in the embed: Close with the marks write
// stuck on the disk. Promise 3: past FlushWait, one line and
// ErrMarksNotWritten. Done is what a host waits on before it reads Err and
// quits; a host that set CloseWait below FlushWait (or whose Close's other
// work took the rest of it) must still learn that the marks are not on
// disk, or it quits without them and nobody is told.

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	_ "unsafe" // linkname: the store's test hook (a disk that does not answer)

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

//go:linkname revStoreWriteHook github.com/somefunprojects/kaagaz/review/reviewdoc.storeWriteHook
var revStoreWriteHook atomic.Pointer[func(path string) error]

func TestZZRevStage0DoneWithMarksNotWrittenSaysSo(t *testing.T) {
	dir := t.TempDir()
	canon, err := filepath.EvalSymlinks(dir) // the Editor's StateDir is canonical (changeset.StateOutside)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(canon, "marks.json")
	r := newRig(t, Options{Root: localRoot(t), StateDir: dir, CloseWait: 300 * time.Millisecond})

	release := make(chan struct{})
	var once sync.Once
	h := func(p string) error {
		if filepath.Clean(p) == filepath.Clean(path) {
			<-release
		}
		return nil
	}
	revStoreWriteHook.Store(&h)
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		revStoreWriteHook.Store(nil)
		reviewdoc.NewFileStore(path).Flush(10 * time.Second)
	})

	// a mark of this StateDir's store (every FileStore of the path shares
	// its writer, as the Editor's does): the write is stuck on the disk
	st := reviewdoc.NewFileStore(path)
	st.Put(reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{1}, Title: "x"})
	time.Sleep(20 * time.Millisecond)

	t0 := time.Now()
	if err := closeEd(r.ed); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done never closed")
	}
	el := time.Since(t0)
	err = r.ed.Err()
	if !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("Done after %v with the marks not on disk; Err = %v, want ErrMarksNotWritten (CloseWait 300ms < FlushWait %v: the host quits and the mark is lost unsaid)",
			el.Round(time.Millisecond), err, reviewdoc.FlushWait)
	}
}
