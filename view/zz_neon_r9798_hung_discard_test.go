package view

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// holdFirstReplaceStore wraps filestore.Local and holds the first Replace call
// until release is closed.
type holdFirstReplaceStore struct {
	filestore.Local
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (s *holdFirstReplaceStore) Replace(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	held := false
	s.once.Do(func() { held = true })
	if held {
		close(s.entered)
		<-s.release
	}
	return s.Local.Replace(ctx, name, expect, hash, data, opt)
}

// Promise (R97): Text typed after a Discard is new unsaved text. No earlier
// save, hung or not, may swallow it or overwrite a newer file.
//
// view/document.go:630 checks d.textDropped() -> d.discardingLocked(snap) in
// write()'s ErrChanged retry loop, claiming a discarded hung save never
// overwrites a newer file. Typing after Discard clears d.discard = nil, so
// textDropped() returns false and the hung save retries and overwrites the
// newer file on disk with the stale discarded text.
func TestZZNeonR9798HungSaveAfterDiscardAndTypingOverwritesNewerDisk(t *testing.T) {
	p := t.TempDir() + "/a.go"
	writeFile(t, p, "v0\n", 0o644)

	st := &holdFirstReplaceStore{
		Local:   filestore.Local{},
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(st.release) }) }
	t.Cleanup(release)

	doc, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(doc.Close)
	x := &harness{doc: doc}

	// 1. Type discarded text and start a save that hangs in Store.Replace.
	revh8Type(t, x, "// discarded\n")
	if !doc.Save(false) {
		t.Fatal("premise: Save did not start")
	}
	select {
	case <-st.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: hung save never reached Store.Replace")
	}

	// 2. Discard the text, then type new unsaved text.
	doc.Discard()
	revh8Type(t, x, "// new-after-discard\n")

	// 3. A newer file lands on disk meanwhile (e.g. another editor or agent).
	const newer = "// newer-on-disk\nv0\n"
	writeFile(t, p, newer, 0o644)

	// 4. Release the earlier hung save. Its first Replace sees ErrChanged;
	// it must NOT retry and overwrite the newer file with discarded text.
	release()
	doc.WaitSave()

	got := readFile(t, p)
	if got != newer {
		t.Fatalf("hung save after Discard+typing overwrote newer file on disk:\n got: %q\nwant: %q", got, newer)
	}
	if strings.Contains(got, "// discarded") {
		t.Fatalf("discarded text reached newer file on disk: %q", got)
	}
}

// Same class of bug via Undiscard (e.g. reopening a file still held by a
// multibuffer/review after Discard over a hung save): Undiscard clears
// d.discard = nil, so textDropped() returns false and the hung save overwrites
// a newer file on disk with the stale discarded text.
func TestZZNeonR9798HungSaveAfterDiscardAndUndiscardOverwritesNewerDisk(t *testing.T) {
	p := t.TempDir() + "/a.go"
	writeFile(t, p, "v0\n", 0o644)

	st := &holdFirstReplaceStore{
		Local:   filestore.Local{},
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(st.release) }) }
	t.Cleanup(release)

	doc, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(doc.Close)
	x := &harness{doc: doc}

	revh8Type(t, x, "// discarded\n")
	if !doc.Save(false) {
		t.Fatal("premise: Save did not start")
	}
	select {
	case <-st.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: hung save never reached Store.Replace")
	}

	doc.Discard()
	doc.Undiscard()

	const newer = "// newer-on-disk\nv0\n"
	writeFile(t, p, newer, 0o644)

	release()
	doc.WaitSave()

	got := readFile(t, p)
	if got != newer {
		t.Fatalf("hung save after Discard+Undiscard overwrote newer file on disk:\n got: %q\nwant: %q", got, newer)
	}
}
