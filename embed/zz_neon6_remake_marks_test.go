// Promise 3 (and spec §2-§3): Per file in StateDir (including marks.json),
// nothing of an older editor lands after anything a newer editor wrote or read,
// and a late write never appears in a folder removed and re-made at that path.
package embed

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZNeon6RemoveAndRemakeMarksLateWriteLandsInNewFolder checks Promise 3
// when the host removes and re-makes StateDir at the same path while an older
// editor's marks.json write is in flight. Because reviewdoc.FileStore keys its
// writer by folder (dev, ino) but writes by path (not os.Root), the newer
// editor gets a second writer for the fresh folder while the old editor's
// writer lands in the new folder at that path, resurrecting old marks.
func TestZZNeon6RemoveAndRemakeMarksLateWriteLandsInNewFolder(t *testing.T) {
	root, dir := stateRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r1.open("a.go", Lines{})
	r1.settle()
	marksPath := filepath.Join(r1.ed.state.dir, "marks.json")

	entered := make(chan struct{})
	release := make(chan struct{})
	var relOnce sync.Once
	let := func() { relOnce.Do(func() { close(release) }) }
	var triggered atomic.Bool
	h := func(p string) error {
		if filepath.Clean(p) == filepath.Clean(marksPath) && triggered.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
		return nil
	}
	revStoreWriteHook.Store(&h)
	t.Cleanup(func() {
		let()
		revStoreWriteHook.Store(nil)
		reviewdoc.NewFileStore(marksPath).Flush(10 * time.Second)
	})

	oldMark := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x11}, Title: "from-old-deleted-statedir"}
	if err := r1.ed.marks.Put(oldMark); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: E1 marks write never entered hook")
	}

	closeOK(t, r1.ed)
	select {
	case <-r1.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("E1 Done never closed")
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	r2 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})
	r2.open("b.go", Lines{})
	r2.settle()
	newMark := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x22}, Title: "from-new-statedir"}
	if err := r2.ed.marks.Put(newMark); err != nil {
		t.Fatal(err)
	}
	closeOK(t, r2.ed)
	select {
	case <-r2.ed.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("E2 Done never closed")
	}
	if err := r2.ed.Err(); err != nil {
		t.Fatalf("E2 Err() = %v", err)
	}

	let()
	time.Sleep(250 * time.Millisecond)

	ms, err := reviewdoc.NewFileStore(marksPath).Marks("s")
	if err != nil {
		t.Fatalf("reading new folder marks.json: %v", err)
	}
	for _, m := range ms {
		if m.Content == oldMark.Content {
			t.Fatalf("Promise 3: E1's late marks write landed in a re-made StateDir at the same path (marks=%d, resurrected %q)", len(ms), m.Title)
		}
	}
	if len(ms) != 1 || ms[0].Content != newMark.Content {
		t.Fatalf("new folder marks.json corrupted: got %d marks, want only %q", len(ms), newMark.Title)
	}
}
