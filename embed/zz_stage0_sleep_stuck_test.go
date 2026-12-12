package embed

// Stage 0 fix round: Sleep, then New on the same StateDir, while a write of
// the review marks is stuck on the disk. Sleep returns (bounded); Done's
// Err names ErrMarksNotWritten; New does not wait for the stuck write; the
// new Editor's store is the same queue, so once the disk answers the file
// has the mark made before Sleep and the one made after New, in order.

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

func TestZZStage0SleepAndNewWithAStuckMarksWrite(t *testing.T) {
	root, dir := stateRoot(t)
	o := Options{Root: root, StateDir: dir, CloseWait: 300 * time.Millisecond}
	r := newRig(t, o)
	r.open("a.go", Lines{})
	r.settle()
	canon, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(canon, "marks.json")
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
	a := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{1}, Title: "before sleep"}
	if err := r.ed.marks.Put(a); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) // the write is stuck
	t0 := time.Now()
	if err := r.ed.Sleep(); err != nil { // R105: Sleep waits for input under way itself
		t.Fatal(err)
	}
	select {
	case <-r.ed.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done never closed")
	}
	if el := time.Since(t0); el > 3*time.Second {
		t.Fatalf("Sleep and Done took %v with a stuck marks write", el)
	}
	if err := r.ed.Err(); !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("Err after Sleep with the mark not on disk = %v", err)
	}
	t1 := time.Now()
	r2 := newRig(t, o)
	if el := time.Since(t1); el > 3*time.Second {
		t.Fatalf("New waited %v for the stuck write", el)
	}
	r2.settle()
	b := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{2}, Title: "after new"}
	if err := r2.ed.marks.Put(b); err != nil {
		t.Fatal(err)
	}
	once.Do(func() { close(release) })
	if err := r2.ed.marks.(reviewdoc.Behind).Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	ms, err := reviewdoc.NewFileStore(path).Marks("s")
	if err != nil || len(ms) != 2 {
		t.Fatalf("the file holds %d marks (%v), want the one before Sleep and the one after New", len(ms), err)
	}
	if err := closeEd(r2.ed); err != nil {
		t.Fatal(err)
	}
	<-r2.ed.Done()
}
