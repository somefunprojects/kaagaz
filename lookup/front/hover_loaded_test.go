package front

// SetLoaded (handle.go): each handle on a folder's root is told when
// recheck sweeps gopls's load of it (the CAS that clears f.load), once per
// sweep, never for a sweep another load already replaced, and not after
// SetLoaded(nil) or Release. ui's rest answered "gopls loading" asks once
// more at the tell (ui/hoverpop.go HoverAgain).

import (
	"context"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
)

// loadedCount gives h a SetLoaded func that counts its tells.
func loadedCount(h *Handle) *atomic.Int32 {
	n := new(atomic.Int32)
	h.SetLoaded(func() { n.Add(1) })
	return n
}

// told waits until ok holds (a tell runs on its own goroutine), then lets a
// moment pass so a tell that should not come would have, and checks ok again.
func told(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s: never", what)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if !ok() {
		t.Fatalf("%s: a tell more", what)
	}
}

// folderOf is fr's folder for root and the gopls it was added to.
func folderOf(t *testing.T, fr *Front, root string) *folder {
	t.Helper()
	var f *folder
	withLock(&fr.mu, func() { f = fr.folders[root] })
	if f == nil {
		t.Fatalf("no folder for %s", root)
	}
	return f
}

func TestSetLoadedToldOncePerSweepOnEveryHandleOfTheRoot(t *testing.T) {
	fk := newFake(t)
	root, other := newRepo(t), newRepo(t)
	fr := newHooked(t, fk.options())
	h1, h2, h3 := fr.Handle(root, ModeGopls, nil), fr.Handle(root, ModeGopls, nil), fr.Handle(root, ModeGopls, nil)
	ho := fr.Handle(other, ModeGopls, nil)
	n1, n2, n3, no := loadedCount(h1), loadedCount(h2), loadedCount(h3), loadedCount(ho)
	def := func(h *Handle, root string) {
		t.Helper()
		if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go"))); err != nil {
			t.Fatalf("Definition: %v", err)
		}
	}
	def(h1, root) // the first question loads the folder; its recheck sweeps the load
	told(t, "after the load's sweep: told 1 1 1, other root 0", func() bool {
		return n1.Load() == 1 && n2.Load() == 1 && n3.Load() == 1 && no.Load() == 0
	})
	def(h2, root) // no load left: no sweep, no tell
	told(t, "a question with no load tells no one", func() bool { return n1.Load() == 1 && n2.Load() == 1 && n3.Load() == 1 })
	h2.SetLoaded(nil)
	h3.Release()
	f := folderOf(t, fr.Front, root)
	f.mu.Lock()
	if f.loaded == nil {
		f.mu.Unlock()
		t.Fatal("folder not loaded")
	}
	f.load.Store(&loadRec{cl: f.loaded, since: math.MaxInt64, table: map[string]workspace.Blob{}}) // a later load of the same gopls
	f.mu.Unlock()
	def(h1, root)
	told(t, "second sweep: told 2, 1 (SetLoaded(nil)), 1 (released)", func() bool { return n1.Load() == 2 && n2.Load() == 1 && n3.Load() == 1 })
	if f.load.Load() != nil {
		t.Fatal("the second load was not swept")
	}
}

// A recheck whose load another replaced before its CAS tells no one: the
// later load's own sweep will.
func TestSetLoadedNotToldWhenALaterLoadReplacedIt(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fr := newHooked(t, fk.options())
	h := fr.Handle(root, ModeGopls, nil)
	if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go"))); err != nil {
		t.Fatalf("Definition: %v", err)
	}
	n := loadedCount(h)
	f := folderOf(t, fr.Front, root)
	f.mu.Lock()
	cl := f.loaded
	f.mu.Unlock()
	blob := snapOf(t, filepath.Join(root, "a.go")).Files["a.go"]
	ld := &loadRec{cl: cl, since: 0, table: map[string]workspace.Blob{"a.go": blob}} // since 0: a.go goes again, so recheck queues under pmu
	f.load.Store(ld)
	f.pmu.Lock() // recheck stops at its queue, after it read ld
	done := make(chan struct{})
	go func() { defer close(done); fr.recheck(f, cl, nil, true) }()
	for end := time.Now().Add(20 * time.Second); !inQueue(); {
		if time.Now().After(end) {
			f.pmu.Unlock()
			t.Fatal("recheck never reached its queue")
		}
		time.Sleep(time.Millisecond)
	}
	later := &loadRec{cl: cl, since: math.MaxInt64, table: map[string]workspace.Blob{}}
	f.load.Store(later)
	f.pmu.Unlock()
	<-done
	told(t, "no tell for a load a later one replaced", func() bool { return n.Load() == 0 })
	if f.load.Load() != later {
		t.Fatal("the later load was cleared")
	}
	fr.recheck(f, cl, nil, true) // the later load's own sweep tells
	told(t, "the later load's sweep tells once", func() bool { return n.Load() == 1 })
}

// inQueue: a goroutine waits in folder.queue (for pmu).
func inQueue() bool {
	buf := make([]byte, 1<<20)
	return strings.Contains(string(buf[:runtime.Stack(buf, true)]), "front.(*folder).queue")
}
