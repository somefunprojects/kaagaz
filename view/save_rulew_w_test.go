package view

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Rule W (the fallback on today's machine, t3/save-rulew; ported from the
// parked rebuild's save_looks_w_test.go), tested on its own: a save
// writes bytes to a path only if, at the moment of writing, that path is
// still the file the document last read its text from or wrote. For each
// state of the note's state table a save's write is made to meet, at the
// write, (a) a document whose base is not the one the save started under
// (enterStore, under d.mu), and separately (b) a base whose directory
// entry is not the one the store finds under its lock. Either way no byte
// reaches any path, and the person is asked.

// wStore is the local disk with two seams on Replace: hold one call, and
// force one (it runs force, writes nothing and answers ErrChanged, so the
// save tries again through R39's loop: the retry meets the forced state).
// wrote counts the calls that reached the disk and were taken after the
// force was armed.
type wStore struct {
	filestore.Local
	mu       sync.Mutex
	calls    int
	holdAt   int // the call to hold (1-based; 0: none)
	held     chan struct{}
	release  chan struct{}
	forceAt  int // the call to force (1-based; 0: none)
	force    func()
	forced   bool
	wrote    int
	readHold chan struct{} // the next Read waits for it (nil: none)
	readIn   chan struct{}
}

func newWStore() *wStore {
	return &wStore{Local: filestore.Local{Poll: time.Hour}, held: make(chan struct{}), release: make(chan struct{})}
}

func (s *wStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	h, in := s.readHold, s.readIn
	s.readHold = nil
	s.mu.Unlock()
	if h != nil {
		close(in)
		<-h
	}
	return s.Local.Read(ctx, name)
}

func (s *wStore) Replace(ctx context.Context, name string, expect filestore.Expect, hash filestore.Hash, data []byte, opt filestore.Options) (filestore.Result, error) {
	s.mu.Lock()
	s.calls++
	n, f := s.calls, s.force
	hold, force := n == s.holdAt, n == s.forceAt
	if force {
		s.forced = true
	}
	counting := s.forced
	s.mu.Unlock()
	if hold {
		close(s.held)
		<-s.release
	}
	if force {
		f()
		return filestore.Result{}, filestore.ErrChanged
	}
	res, err := s.Local.Replace(ctx, name, expect, hash, data, opt)
	if err == nil && counting {
		s.mu.Lock()
		s.wrote++
		s.mu.Unlock()
	}
	return res, err
}

func (s *wStore) armForce(at int, f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forceAt, s.force = s.calls+at, f
}

func (s *wStore) armHold(at int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdAt = s.calls + at
}

func (s *wStore) holdNextRead() (in, release chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readIn, s.readHold = make(chan struct{}), make(chan struct{})
	return s.readIn, s.readHold
}

func (s *wStore) wroteAfterForce() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wrote
}

// wTree is every file under top and its bytes.
func wTree(t *testing.T, top string) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := filepath.WalkDir(top, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		m[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The two ways the write is made to meet another file.
var wForces = []struct {
	name string
	mk   func(d *Document) func()
}{
	// (a) the document half: its base is not the save's
	{"base moved", func(d *Document) func() {
		return func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.base.entry.Name += ".moved"
		}
	}},
	// (b) the disk half: the entry the store must find is not the folder's
	// (the save's record and the base move together, so only the store
	// can tell)
	{"entry differs", func(d *Document) func() {
		return func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.base.entry.Ino++
			for _, r := range d.recs {
				if r.outcome == SaveRunning {
					r.entry.Ino++
				}
			}
		}
	}},
}

// wState brings a fresh document to one state of the table and arms the
// force for the save that state's cmd-S starts; it returns the save to
// make (nil: the state started it already) and whether a question is
// owed (a closed document has nobody to ask).
type wState struct {
	name  string
	setup func(t *testing.T, top, p string, d *Document, st *wStore, force func()) (save func(), asks bool)
}

func wDir(t *testing.T) (top, dir, p string) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(top, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p = filepath.Join(dir, "a.go")
	writeAside(t, p, "base\n")
	return top, dir, p
}

var wStates = []wState{
	{"clean", func(t *testing.T, top, p string, d *Document, st *wStore, force func()) (func(), bool) {
		st.armForce(1, force)
		return func() { d.Save(false) }, true
	}},
	{"dirty", func(t *testing.T, top, p string, d *Document, st *wStore, force func()) (func(), bool) {
		r39Type(t, d, "base", "mine ")
		st.armForce(1, force)
		return func() { d.Save(false) }, true
	}},
	{"pending", func(t *testing.T, top, p string, d *Document, st *wStore, force func()) (func(), bool) {
		r39Type(t, d, "base", "mine ")
		writeAside(t, p, "outside\n")
		d.CheckDisk()
		if !d.CanMergeDisk() {
			t.Fatal("premise: a change on disk is pending")
		}
		st.armForce(1, force)
		return func() { d.Save(false) }, true
	}},
	{"asked deleted (the answer)", func(t *testing.T, top, p string, d *Document, st *wStore, force func()) (func(), bool) {
		r39Type(t, d, "base", "mine ")
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		d.CheckDisk()
		if !d.DiskConflict() {
			t.Fatal("premise: asked about the deletion")
		}
		st.armForce(1, force)
		return func() { d.Save(false) }, true
	}},
	{"asked away and armed (the answer)", func(t *testing.T, top, p string, d *Document, st *wStore, force func()) (func(), bool) {
		r39Type(t, d, "base", "mine ")
		dir := filepath.Dir(p)
		if err := os.Rename(dir, filepath.Join(top, "dir2")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeAside(t, p, "OTHER\n")
		d.Save(false) // refused: armed
		d.WaitSave()
		if !d.DiskConflict() {
			t.Fatal("premise: the refused save asks")
		}
		st.armForce(1, force)
		return func() { d.Save(false) }, true
	}},
	{"flight: save (a save queued behind it)", func(t *testing.T, top, p string, d *Document, st *wStore, force func()) (func(), bool) {
		r39Type(t, d, "base", "one ")
		st.armHold(1)
		d.Save(false)
		<-st.held
		r39Type(t, d, "one base", "two ")
		d.Save(false) // queued
		st.armForce(1, force)
		close(st.release) // the first lands; the queued one starts and meets the force
		return nil, true
	}},
	{"flight: reload (a save queued behind it)", func(t *testing.T, top, p string, d *Document, st *wStore, force func()) (func(), bool) {
		r39Type(t, d, "base", "mine ")
		in, rel := st.holdNextRead()
		if !d.Reload() {
			t.Fatal("premise: the reload started")
		}
		<-in
		d.Save(false) // queued
		st.armForce(1, force)
		close(rel)
		return nil, true
	}},
	{"flight: merge (a save queued behind it)", func(t *testing.T, top, p string, d *Document, st *wStore, force func()) (func(), bool) {
		r39Type(t, d, "base", "mine ")
		writeAside(t, p, "base\noutside\n")
		d.CheckDisk()
		in, rel := st.holdNextRead()
		if !d.MergeDisk(Agent) {
			t.Fatal("premise: the merge started")
		}
		<-in
		d.Save(false) // queued
		st.armForce(1, force)
		close(rel)
		return nil, true
	}},
	{"closed", func(t *testing.T, top, p string, d *Document, st *wStore, force func()) (func(), bool) {
		r39Type(t, d, "base", "mine ")
		d.Close()
		st.armForce(1, force) // a closed tab saves its own file still (today's machine): forced, nothing is written
		return func() { d.Save(false) }, false
	}},
}

// wOpenUnbound opens p before its folder exists (no identity), then makes
// the folder and the file and brings the file's text in, as a tab restored
// on a branch without that folder would: it has no base (rule W), whatever
// it merged, so its saves go by an exclusive create.
func wOpenUnbound(t *testing.T, st *wStore, p string) *Document {
	t.Helper()
	d, err := OpenDocument(context.Background(), st, p, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if d.HeldAt().Valid() {
		t.Fatal("premise: no identity when the folder does not exist at open")
	}
	if err := os.Mkdir(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	writeAside(t, p, "base\n")
	for end := time.Now().Add(5 * time.Second); ; {
		d.CheckDisk()
		d.MergeDisk(Agent)
		d.WaitSave()
		if d.Buf.Snapshot().Text().String() == "base\n" && !d.Modified() {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("premise: the file's text never came in: %q", d.Buf.Snapshot().Text().String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	return d
}

func TestRuleWNoByteReachesAnotherFile(t *testing.T) {
	for _, unbound := range []bool{false, true} {
		for _, s := range wStates {
			for _, f := range wForces {
				name := s.name + "/" + f.name
				if unbound {
					name = "opened before its folder existed/" + name
				}
				t.Run(name, func(t *testing.T) { wRun(t, s, f.mk, unbound) })
			}
		}
	}
}

func wRun(t *testing.T, s wState, mk func(d *Document) func(), unbound bool) {
	var top, p string
	st := newWStore()
	var d *Document
	if unbound {
		top = t.TempDir()
		if r, err := filepath.EvalSymlinks(top); err == nil {
			top = r
		}
		p = filepath.Join(top, "dir", "a.go")
		d = wOpenUnbound(t, st, p)
	} else {
		top, _, p = wDir(t)
		var err error
		d, err = OpenDocument(context.Background(), st, p, buffer.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
	}
	f := struct{ mk func(d *Document) func() }{mk}
	save, asks := s.setup(t, top, p, d, st, f.mk(d))
	var before map[string]string
	if save != nil {
		before = wTree(t, top)
		save()
	}
	d.WaitSave()
	if before == nil {
		before = wTree(t, top) // the queued save has met the force by now; the first one's bytes are allowed
	}
	if n := st.wroteAfterForce(); n != 0 {
		t.Fatalf("a save wrote %d times after its write met another file: %v", n, wTree(t, top))
	}
	after := wTree(t, top)
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("%s changed: %q -> %q", k, v, after[k])
		}
	}
	if len(after) != len(before) {
		t.Fatalf("files made: %v -> %v", before, after)
	}
	st.mu.Lock()
	forced, calls := st.forced, st.calls
	st.mu.Unlock()
	if asks && !forced && !unbound { // with no base the save refuses before any write it could meet
		t.Fatalf("premise: the save's write never met the force (%d store calls)", calls)
	}
	if asks {
		d.mu.Lock()
		asking := d.askingLocked()
		d.mu.Unlock()
		if !asking || !d.DiskConflict() {
			sv, why := d.Status()
			t.Fatalf("not asked: %v %q", sv, why)
		}
	}
}
