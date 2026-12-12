package view

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// A cmd-S queued behind what runs on the document is never dropped
// without a reason said (front's ruling, 2026-11-26, after the
// TestR39DeletedOrBinaryAsks flake): asked while the question about the
// file on disk is up, it is the answer and writes the person's text; asked
// before the question, it is refused and says why, and the next cmd-S
// answers. These force the window the flake needed (a merge in flight
// that has already asked), with a store that holds a read.

// holdStore is the local store with no watching (nothing autonomous) and
// one read held: the first that comes once when(d) is true.
type holdStore struct {
	filestore.Local
	d       atomic.Pointer[Document]
	when    atomic.Pointer[func(d *Document) bool]
	reached chan struct{}
	release chan struct{}
}

func (s *holdStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if fn, d := s.when.Load(), s.d.Load(); fn != nil && d != nil && (*fn)(d) && s.when.CompareAndSwap(fn, nil) {
		close(s.reached)
		<-s.release
	}
	return s.Local.Read(ctx, name)
}

func (s *holdStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

func queuedSaveSetup(t *testing.T) (*Document, *holdStore, string) {
	t.Helper()
	oldRead, oldCut := settleRead, settleCut
	settleRead, settleCut = time.Millisecond, 0
	t.Cleanup(func() { settleRead, settleCut = oldRead, oldCut })
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\n")
	st := &holdStore{reached: make(chan struct{}), release: make(chan struct{})}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	st.d.Store(d)
	t.Cleanup(d.Close)
	r39Type(t, d, "two", "mine ")
	if err := os.WriteFile(p, []byte("\x7fELF\x00\x01\x02\xff\xfe\x00rest\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.CheckDisk() // the change is seen: a merge is due
	if !d.CanMergeDisk() {
		t.Fatal("premise: no merge due after the file became binary")
	}
	return d, st, p
}

func waitReached(t *testing.T, st *holdStore) {
	t.Helper()
	select {
	case <-st.reached:
	case <-time.After(5 * time.Second):
		close(st.release)
		t.Fatal("premise: the held read never came")
	}
}

// The merge has asked (the file is not text) and is still in flight (its
// closing look reads the file): the person's cmd-S then is the answer.
func TestQueuedSaveAfterTheQuestionAnswersIt(t *testing.T) {
	d, st, p := queuedSaveSetup(t)
	held := func(d *Document) bool { return d.DiskConflict() } // the look after the merge's question
	st.when.Store(&held)
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: the merge did not start")
	}
	waitReached(t, st)
	if !d.DiskConflict() || !d.Busy() {
		t.Fatalf("premise: the question is up (%v) with the merge in flight (%v)", d.DiskConflict(), d.Busy())
	}
	if !d.Save(false) { // cmd-S, the answer: queued behind the merge
		t.Fatal("cmd-S refused")
	}
	close(st.release)
	d.WaitSave()
	if got := readFile(t, p); got != "one\nmine two\n" {
		t.Fatalf("cmd-S after the question was dropped: the file holds %q, SaveFailure %q", got, d.SaveFailure())
	}
	if st, why := d.Status(); st != SaveSaved {
		t.Errorf("state %d %q", st, why)
	}
}

// The cmd-S came before the question (the merge had not read the file
// yet): it does not answer a question the person never saw, and it is
// not dropped silently either: it says why, and the next cmd-S answers.
func TestQueuedSaveBeforeTheQuestionSaysWhy(t *testing.T) {
	d, st, p := queuedSaveSetup(t)
	held := func(d *Document) bool { return !d.DiskConflict() } // the merge's first read
	st.when.Store(&held)
	if !d.MergeDisk(Agent) {
		t.Fatal("premise: the merge did not start")
	}
	waitReached(t, st)
	if !d.Save(false) {
		t.Fatal("cmd-S refused")
	}
	close(st.release)
	d.WaitSave()
	if !d.DiskConflict() {
		t.Fatal("premise: the merge did not ask")
	}
	if got := readFile(t, p); got == "one\nmine two\n" {
		t.Fatal("a cmd-S from before the question wrote over the non-text file the person had not seen")
	}
	why := d.SaveFailure()
	if !strings.Contains(why, "Not saved") || !d.CloseState().Unsaved() {
		t.Fatalf("the queued cmd-S was dropped without a word: SaveFailure %q, close state %+v", why, d.CloseState())
	}
	if _, s := d.Status(); s == "" {
		t.Error("Status says nothing")
	}
	d.Save(false) // the answer
	d.WaitSave()
	if got := readFile(t, p); got != "one\nmine two\n" {
		t.Fatalf("cmd-S after the question wrote %q", got)
	}
}

// replaceHoldStore is the local store with no watching and the first
// Replace held until release.
type replaceHoldStore struct {
	filestore.Local
	held    atomic.Bool
	reached chan struct{}
	release chan struct{}
}

func (s *replaceHoldStore) Replace(ctx context.Context, name string, e filestore.Expect, h filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	if s.held.CompareAndSwap(false, true) {
		close(s.reached)
		<-s.release
	}
	return s.Local.Replace(ctx, name, e, h, b, o)
}

func (s *replaceHoldStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

// A save hangs, the person discards the text, and the file is written by
// someone else meanwhile (another document of the file, opened fresh after
// the discard let this one go; an agent). When the hung save comes back,
// its conditional write fails (the file moved on) and it never retries
// over the newer text: the person dropped this text (h13 seed 1, step 321:
// an old hung save of a.go overwrote the newer a.go holding a typed word).
func TestDiscardedSaveNeverWritesOverANewerFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\n")
	st := &replaceHoldStore{reached: make(chan struct{}), release: make(chan struct{})}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	r39Type(t, d, "one", "mine ")
	if !d.Save(false) {
		t.Fatal("premise: no save")
	}
	select {
	case <-st.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: the save never reached the store")
	}
	d.Discard()
	writeAside(t, p, "one\nnewer, someone else's\n")
	close(st.release)
	d.WaitSave()
	if got := readFile(t, p); got != "one\nnewer, someone else's\n" {
		t.Fatalf("the discarded save wrote over the newer file: %q", got)
	}
}

// R106, the front's ruling on H8: the outside-change path's general rule,
// with no save involved. Another program writes exactly the buffer's text:
// the document is clean; nothing is asked and nothing claimed (not
// "saved").
func TestOutsideChangeHoldingTheBuffersTextMakesItClean(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\n")
	d := r39Open(t, p)
	r39Type(t, d, "two", "mine ")
	if !d.Modified() {
		t.Fatal("premise: the typing is not unsaved")
	}
	writeAside(t, p, "one\nmine two\n") // another program, exactly the buffer's text
	d.CheckDisk()
	r39Until(t, d, "clean", func() bool { return !d.Modified() && !d.Busy() })
	if d.DiskConflict() {
		t.Error("asked about a file that holds exactly the buffer's text")
	}
	st, why := d.Status()
	if st == SaveSaved {
		t.Errorf("claimed saved (%q): no save of ours wrote it", why)
	}
	if cs := d.CloseState(); cs.Kept != KeptClean || cs.Flight != FlightNone {
		t.Errorf("close state %+v, want clean", cs)
	}
	if got := r39Text(d); got != "one\nmine two\n" {
		t.Errorf("buffer %q", got)
	}
}

// ghostStore is the local store with no watching whose first Replace is
// held twice: before it writes (until write) and before it answers (until
// answer). wrote is closed once the bytes are on disk.
type ghostStore struct {
	filestore.Local
	held    atomic.Bool
	reached chan struct{}
	write   chan struct{}
	wrote   chan struct{}
	answer  chan struct{}
}

func (s *ghostStore) Replace(ctx context.Context, name string, e filestore.Expect, h filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	if !s.held.CompareAndSwap(false, true) {
		return s.Local.Replace(ctx, name, e, h, b, o)
	}
	close(s.reached)
	<-s.write
	res, err := s.Local.Replace(ctx, name, e, h, b, o)
	close(s.wrote)
	<-s.answer
	return res, err
}

func (s *ghostStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

// ghostEntry is the ghost book's entry for ticket t of the document's
// store and file (white box): whether it is in the book, its store call
// has answered, its bytes were asked about.
func ghostEntry(d *Document, t uint64) (in, returned, asked bool) {
	ghosts.Lock()
	defer ghosts.Unlock()
	for _, g := range ghosts.m[ghostKeyOf(d.Store, d.Path, d.entry)] {
		if g.rec.ticket == t {
			return true, g.returned, g.asked
		}
	}
	return false, false, false
}

// R106, the front's ruling (ii): a retired save's bytes landing late (a
// ghost) are recognised by its retired record (ticket, store, file) and
// asked about by the merge, never brought in; and the record stands for
// one landing: once that is asked about and its store call has answered,
// in either order, the record leaves the book, and the same bytes written
// again later are someone else's (an agent's), merged as any change. The
// save is held inside the store, the person discards, then the store
// writes the discarded text.
func TestGhostIsAskedOnceThenTheSameBytesAreAnAgentsChange(t *testing.T) {
	for _, askedFirst := range []bool{false, true} {
		name := "answered, then asked"
		if askedFirst {
			name = "asked, then answered"
		}
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "f.txt")
			writeAside(t, p, "one\ntwo\n")
			st := &ghostStore{reached: make(chan struct{}), write: make(chan struct{}), wrote: make(chan struct{}), answer: make(chan struct{})}
			d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			r39Type(t, d, "two", "mine ")
			tk, ok := d.SaveTicket(false)
			if !ok {
				t.Fatal("premise: no save")
			}
			select {
			case <-st.reached:
			case <-time.After(5 * time.Second):
				t.Fatal("premise: the save never reached the store")
			}
			d.Discard()
			d.WaitSave()
			if got := r39Text(d); got != "one\ntwo\n" {
				t.Fatalf("premise: discard left %q", got)
			}
			if in, _, _ := ghostEntry(d, tk); !in {
				t.Fatal("premise: the discarded save under way is not a ghost")
			}
			close(st.write)
			<-st.wrote // the discarded text is on disk
			merge := func() {
				d.CheckDisk()
				if d.MergeDisk(Agent) {
					d.WaitSave()
				}
			}
			if !askedFirst {
				close(st.answer)
				r39Until(t, d, "the store's answer recorded", func() bool { _, ret, _ := ghostEntry(d, tk); return ret })
			}
			merge()
			if !d.DiskConflict() {
				_, why := d.Status()
				t.Fatalf("the ghost was not asked about (%q)", why)
			}
			if _, why := d.Status(); !strings.Contains(why, "discarded or superseded") {
				t.Errorf("the question does not say what the file holds: %q", why)
			}
			if got := r39Text(d); got != "one\ntwo\n" {
				t.Fatalf("the discarded text came back: buffer %q", got)
			}
			if st, _ := d.Status(); st == SaveSaved {
				t.Fatal("a retired save's landing was called saved")
			}
			if askedFirst {
				if in, _, asked := ghostEntry(d, tk); !in || !asked {
					t.Fatalf("asked before its call answered: in the book %v, asked %v (want kept, marked asked)", in, asked)
				}
				close(st.answer)
			}
			r39Until(t, d, "the record leaves the book", func() bool { in, _, _ := ghostEntry(d, tk); return !in })
			// The person takes the file's text; then an agent writes
			// something else, and later the very bytes of the ghost.
			if !d.Reload() {
				t.Fatal("premise: no reload")
			}
			d.WaitSave()
			writeAside(t, p, "one\n")
			merge()
			r39Until(t, d, "the agent's first write", func() bool { return r39Text(d) == "one\n" && !d.Busy() })
			writeAside(t, p, "one\nmine two\n")
			merge()
			r39Until(t, d, "the agent's second write merged", func() bool { return r39Text(d) == "one\nmine two\n" && !d.Busy() })
			if d.DiskConflict() {
				t.Error("an agent's write of an old ghost's bytes was asked about after the ghost's one landing was")
			}
		})
	}
}

// The ghost book takes any store: one whose type is comparable but whose
// value is not (a wrapper holding, in an interface field, a store with a
// func field, as embed's hostStore holds a Local with OnPanic set) keys it
// without a panic (it did: "hash of unhashable type: filestore.Local",
// embed's TestG84HookNeverSaves).
func TestGhostBookTakesAnyStore(t *testing.T) {
	type wrap struct{ filestore.Store }
	s := wrap{filestore.Local{OnPanic: func(string, any, []byte) {}}}
	const p = "/nowhere/ghost-book-any-store"
	r := &saveRec{ticket: 1, outcome: SaveRetired, left: true, hash: filestore.Hash{1}}
	ghostAdd(s, p, r, false)
	if ghostOf(s, p, filestore.Entry{}, r.hash) != r {
		t.Fatal("the ghost was not found by its store and file")
	}
	ghostReturned(s, p, r, false) // refused: not on disk, out of the book
	if ghostOf(s, p, filestore.Entry{}, r.hash) != nil {
		t.Fatal("a refused ghost stayed in the book")
	}
}

// R106, map path 4: a file whose last write was a retired save's (a ghost)
// is never taken in silently. When a document takes the file's text whole
// (reopened after a dropping close; a discard whose reload finds the
// discarded save already on disk), there is nothing to choose between (the
// buffer is the file), so it says plainly that this file was last written
// by a save the person discarded, until a save of theirs lands.
func TestGhostTakenInWholeIsSaid(t *testing.T) {
	for _, reopen := range []bool{true, false} {
		name := "discard after the bytes landed"
		if reopen {
			name = "reopened after a dropping close"
		}
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "f.txt")
			writeAside(t, p, "one\ntwo\n")
			st := &ghostStore{reached: make(chan struct{}), write: make(chan struct{}), wrote: make(chan struct{}), answer: make(chan struct{})}
			d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			r39Type(t, d, "two", "mine ")
			tk, ok := d.SaveTicket(false)
			if !ok {
				t.Fatal("premise: no save")
			}
			select {
			case <-st.reached:
			case <-time.After(5 * time.Second):
				t.Fatal("premise: the save never reached the store")
			}
			if d.GhostNote() != "" {
				t.Fatal("a note before any ghost")
			}
			if !reopen {
				close(st.write)
				<-st.wrote // the save's bytes are on disk; its answer waits
			}
			d.Discard()
			d.WaitSave()
			if reopen {
				d.Close() // the discarded document is let go
				close(st.write)
				<-st.wrote
			}
			close(st.answer)
			r39Until(t, d, "the store's answer recorded", func() bool { in, ret, _ := ghostEntry(d, tk); return !in || ret })
			x := d
			if reopen {
				x, err = OpenDocument(context.Background(), st, p, buffer.Options{})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(x.Close)
			}
			if got := r39Text(x); got != "one\nmine two\n" {
				t.Fatalf("premise: the document holds %q, not the file's (the ghost's) text", got)
			}
			if n := x.GhostNote(); !strings.Contains(n, "save you discarded") {
				t.Fatalf("the discarded save on disk is taken in silently (note %q)", n)
			}
			if in, _, _ := ghostEntry(x, tk); in {
				t.Error("the ghost's one landing was said and answered, yet its record stays in the book")
			}
			if x.Modified() || x.DiskConflict() {
				t.Errorf("Modified %v, DiskConflict %v: the buffer is the file; nothing to choose", x.Modified(), x.DiskConflict())
			}
			r39Type(t, x, "one", "fresh ")
			if !x.Save(false) {
				t.Fatal("premise: no save")
			}
			x.WaitSave()
			if n := x.GhostNote(); n != "" {
				t.Errorf("a save of the person's landed, yet the note stays: %q", n)
			}
		})
	}
}

// The ghost book is process-wide per store and file: a next Editor (a new
// wrapper of the same host's store, as embed makes one per Editor) finds an
// earlier one's ghost, and so does a document of the same file under
// another spelling (a link) when the store gives directory entries.
func TestGhostBookFindsAGhostThroughAnotherWrapperOrSpelling(t *testing.T) {
	host := &replaceHoldStore{}
	a, b := wrapperOf(host, new(int)), wrapperOf(host, new(int))
	r := &saveRec{ticket: 1, outcome: SaveRetired, left: true, hash: filestore.Hash{7}}
	const p = "/nowhere/next-editor/a.go"
	ghostAdd(a, p, r, false)
	if ghostOf(b, p, filestore.Entry{}, r.hash) != r {
		t.Fatal("a next Editor's wrapper of the same store does not find the ghost")
	}
	ghostReturned(a, p, r, false)

	e := filestore.Entry{Dev: 1, Ino: 2, Name: "a.go", Path: "/real/a.go"}
	r2 := &saveRec{ticket: 2, outcome: SaveRetired, left: true, hash: filestore.Hash{8}, entry: e}
	ghostAdd(a, "/nowhere/link-to-a.go", r2, false)
	if ghostOf(b, "/real/a.go", e, r2.hash) != r2 {
		t.Fatal("the same file under another spelling (its directory entry) does not find the ghost")
	}
	if ghostOf(b, "/real/a.go", filestore.Entry{Dev: 1, Ino: 3, Name: "a.go"}, r2.hash) != nil {
		t.Fatal("another file (another folder) found the ghost")
	}
	ghostReturned(a, "/nowhere/link-to-a.go", r2, false)
}

// unwrapStore is a per-Editor wrapper of a host's store (embed's hostStore
// has the same Unwrap).
type unwrapStore struct {
	filestore.Store
	editor *int
}

func (u unwrapStore) Unwrap() filestore.Store { return u.Store }

func wrapperOf(s filestore.Store, editor *int) filestore.Store { return unwrapStore{s, editor} }

// n4Store is the local store with no watching whose first Replace is
// scripted, writing nothing: unknown (it answers ErrUnknownOutcome), or
// changed (held until release, then refused as changed).
type n4Store struct {
	filestore.Local
	held    atomic.Bool
	unknown bool
	reached chan struct{}
	release chan struct{}
}

func (s *n4Store) Replace(ctx context.Context, name string, e filestore.Expect, h filestore.Hash, b []byte, o filestore.Options) (filestore.Result, error) {
	if !s.held.CompareAndSwap(false, true) {
		return s.Local.Replace(ctx, name, e, h, b, o)
	}
	if s.unknown {
		return filestore.Result{}, fmt.Errorf("%s: %w", name, filestore.ErrUnknownOutcome)
	}
	close(s.reached)
	<-s.release
	return filestore.Result{}, &filestore.ChangedError{Name: name, Note: "scripted"}
}

func (s *n4Store) Watch(string, func(filestore.Identity)) (func(), error) {
	return nil, filestore.ErrNoWatch
}

// Review N4: a ghost leaves the book once its one landing is accounted
// for. (a) A save in doubt superseded by a newer save of the person's that
// lands: its call has answered, so the newer landing forgives it; the
// same bytes written later (an agent's) are an ordinary change, merged.
// (b) A save whose first call was refused as changed, retired before its
// retry: the store wrote nothing, so it is no ghost.
func TestGhostLeavesTheBookOnceAccountedFor(t *testing.T) {
	t.Run("in doubt, then a newer save lands", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "f.txt")
		writeAside(t, p, "one\ntwo\n")
		st := &n4Store{unknown: true}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		r39Type(t, d, "two", "doubt ")
		ta, ok := d.SaveTicket(false)
		if !ok {
			t.Fatal("premise: no save")
		}
		d.WaitSave()
		if o, _ := d.Outcome(ta); o != SaveUnknown {
			t.Fatalf("premise: the save is %v, not in doubt", o)
		}
		r39Type(t, d, "one", "newer ")
		if !d.Save(false) {
			t.Fatal("premise: no newer save")
		}
		d.WaitSave()
		if st, why := d.Status(); st != SaveSaved {
			t.Fatalf("premise: the newer save %v %q", st, why)
		}
		if in, _, _ := ghostEntry(d, ta); in {
			t.Fatal("the superseded save in doubt stays in the book after a newer save of the person's landed")
		}
		writeAside(t, p, "one\ndoubt two\n") // an agent writes those very bytes
		d.CheckDisk()
		if d.MergeDisk(Agent) {
			d.WaitSave()
		}
		r39Until(t, d, "the agent's write merged", func() bool { return r39Text(d) == "one\ndoubt two\n" && !d.Busy() })
		if d.DiskConflict() {
			t.Error("an agent's write of a forgiven ghost's bytes was asked about")
		}
	})
	t.Run("refused as changed, retired before its retry", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "f.txt")
		writeAside(t, p, "one\ntwo\n")
		st := &n4Store{reached: make(chan struct{}), release: make(chan struct{})}
		d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		r39Type(t, d, "two", "mine ")
		tk, ok := d.SaveTicket(false)
		if !ok {
			t.Fatal("premise: no save")
		}
		<-st.reached
		d.Discard() // retired while its first call is in the store
		if in, _, _ := ghostEntry(d, tk); !in {
			t.Fatal("premise: the save under way is not a ghost")
		}
		close(st.release) // the store refuses it as changed; the retry finds it retired
		r39Until(t, d, "the refused save leaves the book", func() bool { in, _, _ := ghostEntry(d, tk); return !in })
		if got := readFile(t, p); got != "one\ntwo\n" {
			t.Fatalf("the file holds %q", got)
		}
	})
}

// Review N5: once the buffer is typed (or undone) into exactly the text
// the person is asked about, every reader agrees there is nothing to ask:
// Modified and CloseState (clean), and DiskConflict and Status (no
// question), which the strip shows.
func TestBufferTypedIntoTheAskedTextIsCleanEverywhere(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	writeAside(t, p, "one\ntwo\n")
	st := &ghostStore{reached: make(chan struct{}), write: make(chan struct{}), wrote: make(chan struct{}), answer: make(chan struct{})}
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	r39Type(t, d, "two", "mine ")
	if _, ok := d.SaveTicket(false); !ok {
		t.Fatal("premise: no save")
	}
	<-st.reached
	d.Discard()
	d.WaitSave()
	close(st.write)
	<-st.wrote
	close(st.answer)
	d.CheckDisk()
	if d.MergeDisk(Agent) {
		d.WaitSave()
	}
	if !d.DiskConflict() {
		t.Fatal("premise: the ghost is not asked about")
	}
	r39Type(t, d, "two", "mine ") // the buffer now holds exactly the file's text
	if got := r39Text(d); got != "one\nmine two\n" {
		t.Fatalf("premise: buffer %q", got)
	}
	st2, why := d.Status()
	cs := d.CloseState()
	if d.Modified() || cs.Kept != KeptClean || d.DiskConflict() || st2 == SaveDiskChanged {
		t.Fatalf("readers disagree: Modified %v, close state %+v, DiskConflict %v, Status %v %q", d.Modified(), cs, d.DiskConflict(), st2, why)
	}
}
