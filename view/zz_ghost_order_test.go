package view

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// R106 (a): any reload that brings in a ghost save's bytes says so, and a
// fresh open of a file a discarded Overwrite wrote says so too
// (GhostNote), whichever came first: the write's return or the discard
// reload's merge. Plain fsync (Linux) lets the write return before the
// discard reload's merge; F_FULLFSYNC (macOS) usually does not. Each order
// is forced here by store seams, never by sleeps.

// ghostOrderStore is clashStore with hooks before and after Read: the
// discard reload's read is held there.
type ghostOrderStore struct {
	clashStore
	rdMu       sync.Mutex
	onBeforeRd func()
	onAfterRd  func()
}

func (s *ghostOrderStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.rdMu.Lock()
	bef, aft := s.onBeforeRd, s.onAfterRd
	s.rdMu.Unlock()
	if bef != nil {
		bef()
	}
	data, id, err := s.clashStore.Read(ctx, name)
	if aft != nil {
		aft()
	}
	return data, id, err
}

// ghostOrderTab is clashOpenTab on a ghostOrderStore: a tab typed on
// ("MINE one\ntwo\n") whose folder was removed and made again with theirs.
func ghostOrderTab(t *testing.T, theirs string) (d *Document, st *ghostOrderStore, p string) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p = filepath.Join(dir, "a.go")
	writeAside(t, p, "one\ntwo\n")
	st = &ghostOrderStore{clashStore: clashStore{Local: filestore.Local{Poll: time.Hour}}}
	d, err = OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	r39Type(t, d, "one", "MINE ")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, theirs)
	return d, st, p
}

// holdOnce is a hook that blocks its first caller until release is called,
// and closes held as it does; later callers pass. A test that stops early
// releases it at cleanup (before the document's Close, registered earlier).
func holdOnce(t *testing.T) (hook func(), held chan struct{}, release func()) {
	var fired atomic.Bool
	var once sync.Once
	held, rel := make(chan struct{}), make(chan struct{})
	release = func() { once.Do(func() { close(rel) }) }
	t.Cleanup(release)
	return func() {
		if fired.CompareAndSwap(false, true) {
			close(held)
			<-rel
		}
	}, held, release
}

// ghostOrderReturned: the book holds a record of st whose bytes hash h and
// whose store call has answered (ghostReturned ran).
func ghostOrderReturned(st filestore.Store, h filestore.Hash) bool {
	ghosts.Lock()
	defer ghosts.Unlock()
	for k, gs := range ghosts.m {
		if k.store != storeKey(st) {
			continue
		}
		for _, g := range gs {
			if g.rec.hash == h && g.returned {
				return true
			}
		}
	}
	return false
}

func ghostOrderLookOwed(d *Document) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lookOwed
}

func TestGhostNoteAfterDiscardedOverwriteLandsInEitherOrder(t *testing.T) {
	const theirs, mine = "ONE\ntwo\n", "MINE one\ntwo\n"
	mineHash := filestore.Hash(sha256.Sum256([]byte(mine)))

	// start: Overwrite armed, its save held inside Store.Replace. The
	// returned release lets the write go on.
	start := func(t *testing.T) (d *Document, st *ghostOrderStore, p string, relRep func()) {
		t.Helper()
		d, st, p = ghostOrderTab(t, theirs)
		reopenLook(t, d, true)
		if asked, why := reopenSave(d); !asked || !d.ClashOverwriteOffered() {
			t.Fatalf("premise: cmd-S #1 arms Overwrite: asked=%v offered=%v why=%q", asked, d.ClashOverwriteOffered(), why)
		}
		hook, inRep, rel := holdOnce(t)
		st.mu.Lock()
		st.onBeforeRep = func(context.Context, string) { hook() }
		st.mu.Unlock()
		d.Save(false) // the answer: Overwrite
		s3fWait(t, inRep, "Overwrite inside Store.Replace")
		return d, st, p, rel
	}

	// landed: the write returned and its detached end looked (it gave way
	// to the discard reload's flight, or looked by itself after it).
	landed := func(t *testing.T, d *Document, st *ghostOrderStore, p string) {
		t.Helper()
		r39Until(t, d, "the discarded Overwrite's write returned", func() bool {
			return readFile(t, p) == mine && ghostOrderReturned(st, mineHash)
		})
	}

	// check: the file holds the Overwrite's text, and a fresh open on the
	// same store says it was written by a save the person discarded.
	check := func(t *testing.T, d *Document, st *ghostOrderStore, p string) {
		t.Helper()
		d.WaitSave()
		if got := readFile(t, p); got != mine {
			t.Fatalf("file = %q, want the discarded Overwrite's %q", got, mine)
		}
		d2, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d2.Close)
		if n := d2.GhostNote(); n == "" {
			_, why := d.Status()
			t.Fatalf("a fresh open of the file the discarded Overwrite wrote shows no GhostNote (R106 (a)); the discarded tab: text %q, status %q", r39Text(d), why)
		}
	}

	t.Run("write lands after the discard reload's merge", func(t *testing.T) {
		d, st, p, relRep := start(t)
		d.Discard()
		d.WaitSave() // the discard reload, its look and its merge: all done
		if got := readFile(t, p); got != theirs {
			t.Fatalf("premise: the write is still held: file %q", got)
		}
		relRep()
		landed(t, d, st, p)
		check(t, d, st, p)
	})

	t.Run("write lands before the discard reload's merge", func(t *testing.T) {
		d, st, p, relRep := start(t)
		hook, inRd, relRd := holdOnce(t)
		st.rdMu.Lock()
		st.onAfterRd = hook // the discard reload's read: theirs, then held
		st.rdMu.Unlock()
		d.Discard()
		s3fWait(t, inRd, "the discard reload's read")
		relRep()
		landed(t, d, st, p)
		r39Until(t, d, "the write's look gave way to the discard reload", func() bool { return ghostOrderLookOwed(d) })
		relRd() // the reload commits theirs; its end looks and merges
		check(t, d, st, p)
	})

	// A third order, the same promise: the write lands before the discard
	// reload reads, so the reload takes the ghost's bytes in whole.
	t.Run("write lands before the discard reload's read", func(t *testing.T) {
		d, st, p, relRep := start(t)
		hook, inRd, relRd := holdOnce(t)
		st.rdMu.Lock()
		st.onBeforeRd = hook // the discard reload, held before its read
		st.rdMu.Unlock()
		d.Discard()
		s3fWait(t, inRd, "the discard reload, before its read")
		relRep()
		landed(t, d, st, p)
		r39Until(t, d, "the write's look gave way to the discard reload", func() bool { return ghostOrderLookOwed(d) })
		relRd() // the reload reads the ghost's bytes and takes them whole
		d.WaitSave()
		if d.GhostNote() == "" {
			t.Errorf("the discarded tab took the ghost's bytes in whole and shows no GhostNote: text %q", r39Text(d))
		}
		check(t, d, st, p)
	})
}
