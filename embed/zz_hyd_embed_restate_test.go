package embed

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/wire"
)

// TestZZHydEmbedRestateSecondNewBeforeFirstCloseFinished restates
// TestHyd5SecondNewBeforeFirstCloseFinished: under load the first Close can
// outlast handNow (1s), so the second New loads StateDir off the host thread
// and e.marks remains nil until e.ready closes. Wait on r2.ed.ready (bounded)
// instead of r2.settle() before reading r2.ed.marks.
func TestZZHydEmbedRestateSecondNewBeforeFirstCloseFinished(t *testing.T) {
	root, dir := stateRoot(t)
	marksPath := resolvedMarksPath(t, dir)

	r1 := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 50 * time.Millisecond})

	inWrite := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var hooked sync.Once
	h := func(p string) error {
		if filepath.Clean(p) == filepath.Clean(marksPath) {
			hooked.Do(func() { close(inWrite) })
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

	mk := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x54}, Title: "from-first"}
	if err := r1.ed.marks.Put(mk); err != nil {
		t.Fatal(err)
	}
	select {
	case <-inWrite:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for marks write hook")
	}

	if err := closeEd(r1.ed); err != nil {
		t.Fatal(err)
	}
	// Start second New immediately before first Close finishes (release after 150ms).
	go func() {
		time.Sleep(150 * time.Millisecond)
		once.Do(func() { close(release) })
	}()

	r2 := newRig(t, Options{Root: root, StateDir: dir})
	select {
	case <-r2.ed.ready:
	case <-time.After(20 * time.Second):
		t.Fatal("r2.ed.ready did not close within bound")
	}
	got, err := r2.ed.marks.Marks("s")
	if err != nil {
		t.Fatalf("r2.marks.Marks: %v", err)
	}
	if len(got) != 1 || got[0].Title != "from-first" {
		t.Fatalf("r2.marks.Marks = %+v, want %q", got, mk.Title)
	}
}

// TestZZHydEmbedRestateNoOpenShowAsTextNonReview restates
// TestZZHydMailboxRestatedNoOpenShowAsTextNonReview/show_refs: give each Show
// call its own fresh kgzWait context instead of sharing one 3s deadline across
// subtest setup.
func TestZZHydEmbedRestateNoOpenShowAsTextNonReview(t *testing.T) {
	t.Run("show_refs", func(t *testing.T) {
		root := localRoot(t)
		r1, l1 := serveNoFile(t, Options{Root: root})
		c1, err := dial(t, l1, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		r2, l2 := serveNoFile(t, Options{Root: root})
		c2, err := dial(t, l2, "ws-1", kgzWait)
		if err != nil {
			t.Fatal(err)
		}
		r2.open("b.go", Lines{})

		ctx1, cancel1 := context.WithTimeout(context.Background(), kgzWait)
		_, earlyErr := c1.Show(ctx1, wire.ShowRequest{Kind: wire.ShowRefs, AsText: true, Text: "plain prose without refs"})
		cancel1()

		ctx2, cancel2 := context.WithTimeout(context.Background(), kgzWait)
		_, lateErr := c2.Show(ctx2, wire.ShowRequest{Kind: wire.ShowRefs, AsText: true, Text: "plain prose without refs"})
		cancel2()

		if !errors.Is(earlyErr, wire.ErrBadRequest) || !errors.Is(lateErr, wire.ErrBadRequest) {
			t.Errorf("Show(ShowRefs, AsText: true): before = %v, after = %v (want both ErrBadRequest)", earlyErr, lateErr)
		}
		if ws := r1.ed.cl.ws.Load(); ws == nil || ws.HasFile() || r1.ed.State().Path != "" {
			t.Errorf("Show(ShowRefs, AsText: true) opened a file tab: %q", r1.ed.State().Path)
		}
	})
}
