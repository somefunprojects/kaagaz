package view

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// (e) of the dot look (t3/dot-look): after the document is closed (R100),
// a late discard (a host still holding the *Document) and a late look of
// the file, now holding exactly the buffer's text, ask no frame and panic
// nothing. The dot's wakes (Discard, a look that changed Saved) are for a
// document someone shows.
func TestZZDotLookClosedAsksNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(path, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := OpenDocument(context.Background(), filestore.Local{Poll: 20 * time.Millisecond}, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var wakes atomic.Int32
	d.SetWake(func() { wakes.Add(1) })
	sfSet(t, d, "one\ntwo\n")
	if !d.Modified() {
		t.Fatal("premise: the edit made the document unsaved")
	}
	d.Close()
	wakes.Store(0)

	d.Discard()
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.look(onEvent)
	time.Sleep(200 * time.Millisecond) // ten polls of a watcher that must be stopped
	if n := wakes.Load(); n != 0 {
		t.Fatalf("(e) a closed document asked %d frames (a late discard, a late look)", n)
	}
}

// A quiet watcher poll runs no look, so it computes no closeStateLocked
// and asks no frame. There is no test hook on the look or on
// closeStateLocked, so the look is counted by its read: every event look
// reads the file through the document's store (lookOnce), while the
// watcher polls by its own stat (Local.Watch), never through the store.
// The second half proves the watcher is live: a real change is read.
func TestZZDotLookQuietPollRunsNoLook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(path, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &revDotStore{Local: filestore.Local{Poll: 20 * time.Millisecond}, name: "a.go"}
	d, err := OpenDocument(context.Background(), st, path, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var wakes atomic.Int32
	d.SetWake(func() { wakes.Add(1) })
	sfSet(t, d, "one\ntwo\n") // unsaved: the dot shows
	time.Sleep(100 * time.Millisecond)
	st.mu.Lock()
	st.reads = 0
	st.mu.Unlock()
	wakes.Store(0)

	time.Sleep(500 * time.Millisecond) // 25 polls, the file untouched
	st.mu.Lock()
	reads := st.reads
	st.mu.Unlock()
	if reads != 0 || wakes.Load() != 0 {
		t.Fatalf("25 quiet polls ran %d looks (reads through the store) and asked %d frames; want 0 and 0", reads, wakes.Load())
	}

	if err := os.WriteFile(path, []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		st.mu.Lock()
		reads = st.reads
		st.mu.Unlock()
		if reads > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("premise: the watcher never saw a real change (no look read the file in 2s)")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
