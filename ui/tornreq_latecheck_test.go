package ui

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// A CheckDisk during a load sets again (the owed load) and starts a disk
// check off the UI goroutine (checkTabDisk, checkReviewDisk). When that
// check lands after the owed load began, its dirty mark starts one more
// load. That load is kept on purpose (front, 2026-12-09: never trade a
// missed change for a saved load): with no target sum to compare (a torn or
// remote load), the check cannot tell whether the owed load read the bytes
// it found. These tests hold the check's read to show the change it finds
// is loaded.

// lateGate holds the loads (n > 1) while closed; open lets them through
// and frees every held one. The look at open and the making of a load's
// channels are one lock.
type lateGate struct {
	mu      sync.Mutex
	open    bool
	entered map[int32]chan struct{}
	release map[int32]chan struct{}
	freed   map[int32]bool
}

func newLateGate(t *testing.T) *lateGate {
	g := &lateGate{entered: map[int32]chan struct{}{}, release: map[int32]chan struct{}{}, freed: map[int32]bool{}}
	t.Cleanup(func() { g.setOpen(true) })
	return g
}

func (g *lateGate) chansLocked(n int32) (chan struct{}, chan struct{}) {
	if g.entered[n] == nil {
		g.entered[n], g.release[n] = make(chan struct{}), make(chan struct{})
	}
	return g.entered[n], g.release[n]
}

func (g *lateGate) holdUnlessOpen(ctx context.Context, n int32) error {
	g.mu.Lock()
	if g.open {
		g.mu.Unlock()
		return nil
	}
	in, out := g.chansLocked(n)
	g.mu.Unlock()
	close(in)
	select {
	case <-out:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *lateGate) setOpen(open bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.open = open
	if open {
		for n, c := range g.release {
			if !g.freed[n] {
				g.freed[n] = true
				close(c)
			}
		}
	}
}

func (g *lateGate) free(n int32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, out := g.chansLocked(n)
	if !g.freed[n] {
		g.freed[n] = true
		close(out)
	}
}

func (g *lateGate) waitIn(r *xfamRig, n int32) {
	g.mu.Lock()
	in, _ := g.chansLocked(n)
	g.mu.Unlock()
	r.s.until("a held load begun", func() bool {
		select {
		case <-in:
			return true
		default:
			return false
		}
	})
}

// holdStore is the local store whose Read of one name can be held.
type holdStore struct {
	filestore.Local
	name  string // the full path held
	mu    sync.Mutex
	armed bool
	out   chan struct{} // closed to let the held read go on
	freed bool
}

func (s *holdStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	s.mu.Lock()
	held := s.armed && name == s.name
	if held {
		s.armed = false
	}
	out := s.out
	s.mu.Unlock()
	if held {
		select {
		case <-out:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return s.Local.Read(ctx, name)
}

// arm holds the next read of the name.
func (s *holdStore) arm() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.armed, s.out, s.freed = true, make(chan struct{}), false
}

// lateRig is xfamRig's tree with a holdStore and a loader that reads
// m/a.go from disk when it returns (the load's read of it).
func lateRig(t *testing.T, g *lateGate) (*xfamRig, *holdStore) {
	t.Helper()
	var r *xfamRig
	var hs *holdStore
	r = newLateXfamRig(t, func(st *holdStore) { hs = st }, func(ctx context.Context, n int32, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error) {
		if n > 1 {
			if err := g.holdUnlessOpen(ctx, n); err != nil {
				return nil, err
			}
		}
		now, err := os.ReadFile(filepath.Join(dir, "m/a.go"))
		if errors.Is(err, fs.ErrNotExist) {
			now, err = nil, nil // deleted: read as no bytes
		}
		if err != nil {
			return nil, err
		}
		out := append([]*changeset.FileChange{}, peers[:10]...)
		out = append(out, xfamFileChange("m/a.go", oldA, string(now)))
		out = append(out, peers[10:]...)
		return xfamCS(dir, tornReqBase, tornReqBase, false, out...), nil
	})
	// Document.CheckDisk reads with context.Background() and w.Close waits
	// for it: a held read is let go before the rig closes (cleanups run
	// last first: this one before w.Close)
	t.Cleanup(hs.free)
	return r, hs
}

// newLateXfamRig is newXfamRig with a holdStore (its poll an hour: no
// watch sees a write, only CheckDisk's check).
func newLateXfamRig(t *testing.T, got func(*holdStore), loadFn func(ctx context.Context, n int32, dir, oldA string, peers []*changeset.FileChange) (*changeset.ChangeSet, error)) *xfamRig {
	t.Helper()
	dir := t.TempDir()
	oldA := xfamBodyA(0, 0)
	writeF := func(rel, body string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeF("m/a.go", xfamBodyA(1, 1))
	var peers []*changeset.FileChange
	for _, pref := range []string{"aa", "zz"} {
		for i := 0; i < 10; i++ {
			pkg := pref + string(rune('0'+i/10)) + string(rune('0'+i%10))
			rel := pkg + "/f.go"
			oldB := "package " + pkg + "\n\n" + gfunc("G00000", 8, 0, rel)
			newB := "package " + pkg + "\n\n" + gfunc("G00000", 8, 1, rel)
			writeF(rel, newB)
			peers = append(peers, xfamFileChange(rel, oldB, newB))
		}
	}
	st := &holdStore{Local: filestore.Local{Poll: time.Hour}, name: filepath.Join(dir, "m/a.go")}
	got(st)
	var loadN atomic.Int32
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	w, err := New(Config{
		Root: dir, Base: "HEAD", Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(), Font: testFont(), Strict: true, Store: st,
		ReviewLoad: func(ctx context.Context, _ string, _ changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			cs, err := loadFn(ctx, loadN.Add(1), dir, oldA, peers)
			return cs, nil, err
		},
	}, "aa00/f.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	s := newSurface(t, w)
	s.settle()
	w.Run(s.h, CmdReviewPane)
	return &xfamRig{w: w, s: s, dir: dir, oldA: oldA, peers: peers, loadN: &loadN}
}

// free lets a held read go on; idempotent, and a no-op before arm.
func (st *holdStore) free() {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.out != nil && !st.freed {
		st.freed = true
		close(st.out)
	}
}

// lateQuiet opens the gate and waits for rest with nothing owed.
func lateQuiet(r *xfamRig, g *lateGate) int32 {
	g.setOpen(true)
	r.s.until("quiet", func() bool { return xfamRest(r.w) && !r.w.reviewDirty.Load() && !r.w.Busy() })
	r.s.settle()
	return r.loadN.Load()
}

// lateChange runs a load with CheckDisk during it (its disk check's read
// held), lets the owed load read m/a.go, then makes change on disk, lets
// the check read, and waits for the loads to stop: it returns the review's
// m/a.go bytes then.
func lateChange(t *testing.T, change func(a string)) (string, int32, int32) {
	t.Helper()
	g := newLateGate(t)
	g.setOpen(true)
	r, st := lateRig(t, g)
	a := filepath.Join(r.dir, "m/a.go")
	s0 := lateQuiet(r, g)
	if _, ok := r.w.tabs["m/a.go"]; !ok {
		t.Fatal("premise: the review holds m/a.go in a tab (checkTabDisk's path)")
	}
	g.setOpen(false)
	r.w.reviewDirty.Store(true)
	g.waitIn(r, s0+1)
	st.arm()
	r.w.CheckDisk(a) // a load in flight: again, and a disk check (held)
	r.s.until("again", func() bool { return r.w.rv.again })
	// the disk check's read, whenever it comes, waits for st.free
	g.free(s0 + 1)
	g.waitIn(r, s0+2) // the owed load began
	g.free(s0 + 2)    // and reads m/a.go as it is
	r.s.until("the owed load landed", func() bool { return r.w.rv.loads >= int(s0+2) })
	change(a) // after the owed load's read
	g.setOpen(true)
	st.free() // the check reads what is on disk now
	r.s.until("the change loaded", func() bool {
		return r.loadN.Load() >= s0+3 && xfamRest(r.w) && !r.w.Busy()
	})
	n := lateQuiet(r, g)
	cs := r.w.rv.shown.Ledger.ChangeSet
	if cs == nil {
		t.Fatal("no change set shown")
	}
	return string(lateNew(cs, "m/a.go")), s0, n
}

// (i) A write between the owed load's read and the disk check's read is
// loaded: the late check's finding is kept (a clean tab: merged, then
// pollTab loads).
func TestLateDiskCheckWriteAfterOwedLoadIsLoaded(t *testing.T) {
	got, _, n := lateChange(t, func(a string) {
		if err := os.WriteFile(a, []byte(xfamBodyA(5, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if got != xfamBodyA(5, 1) {
		t.Errorf("the write after the owed load's read is not in the review (loads %d)", n)
	}
}

// A delete between the owed load's read and the disk check's read is
// loaded: nothing merges it into the tab, so it is the check's own dirty
// mark (checkTabDisk's in-review branch) that loads it.
func TestLateDiskCheckDeleteAfterOwedLoadIsLoaded(t *testing.T) {
	got, _, n := lateChange(t, func(a string) {
		if err := os.Remove(a); err != nil {
			t.Fatal(err)
		}
	})
	if got != "" {
		t.Errorf("the delete after the owed load's read is not in the review (loads %d)", n)
	}
}

// The same timing with no write: the late check still costs one load (the
// kept second load), and then the loads stop.
func TestLateDiskCheckNoWriteLoadsOnceMoreThenStops(t *testing.T) {
	g := newLateGate(t)
	g.setOpen(true)
	r, st := lateRig(t, g)
	a := filepath.Join(r.dir, "m/a.go")
	s0 := lateQuiet(r, g)

	g.setOpen(false)
	r.w.reviewDirty.Store(true)
	g.waitIn(r, s0+1)
	st.arm()
	r.w.CheckDisk(a)
	r.s.until("again", func() bool { return r.w.rv.again })
	// the disk check's read, whenever it comes, waits for st.free
	g.free(s0 + 1)
	g.waitIn(r, s0+2)
	g.free(s0 + 2)
	r.s.until("the owed load landed", func() bool { return r.w.rv.loads >= int(s0+2) })
	g.setOpen(true)
	st.free()
	n := lateQuiet(r, g)
	if n > s0+3 {
		t.Errorf("loads = %d after one CheckDisk, want at most %d (the owed load and the late check's)", n, s0+3)
	}
	tornStill(t, r, n)
}

func lateNew(cs *changeset.ChangeSet, path string) []byte {
	for _, f := range cs.Files {
		if f.NewPath == path {
			return f.New.Data
		}
	}
	return nil
}
