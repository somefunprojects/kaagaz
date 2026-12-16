package front

// Review tests for hover-loading-again (Handle.SetLoaded / recheckCtx):
//
// 1. BIG (TestZZRevHoverLoadedRenameTellsBeforeReady):
//    lookup/front/rename.go calls fr.recheckCtx BEFORE fr.answered(f, cl),
//    unlike queryNow (where defer recheckCtx runs after answered). When Rename
//    is the first answered query that loads the worktree (e.g. idle-stopped
//    gopls restarted by Rename, or NoStartOnOpen, or a second editor on the
//    worktree), recheckCtx clears f.load and fires SetLoaded while f.status is
//    still StatusLoading. At the moment SetLoaded fires, HoverReady() and
//    Hover() still return "gopls loading", burning the rest's single extra ask
//    (ui/hoverpop.go hp.again=true) so the hover never appears once answered
//    sets StatusReady.
//
// 2. BIG (TestZZRevHoverLoadedDeadOrStoppedGoplsDuringSweepDoesNotTell):
//    recheckCtx clears f.load and calls SetLoaded without checking whether cl
//    is still the live gopls holding f (f.r.cl == cl && f.in). If cl dies or
//    is stopped (StopNow) while its recheck sweep is in flight, the dead
//    client's sweep still fires SetLoaded (HoverReady is "gopls not running").
//    Worse, if a replacement gopls is already starting (StatusStarting, before
//    send replaces f.load), the dead client's sweep fires SetLoaded during the
//    new start, burning a waiting rest's one extra ask while HoverReady is
//    still "gopls loading", so the real load's sweep never shows the hover.
//
// 3. SMALL (TestZZRevHoverLoadedModeOffAndIndexNotTold):
//    recheckCtx notifies every handle in fr.handles on f.root without checking
//    h.feeds() (!h.released && h.mode == ModeGopls), unlike setStatusLocked /
//    push. A second editor on the same worktree in ModeOff or ModeIndex is
//    still told on every load sweep (and if a rest waited before switching to
//    ModeOff, HoverAgain wakes the window and reads ctl.Unsaved() in ModeOff).
//
// 4. SMALL (TestZZRevHoverLoadedBlockingCallbackDoesNotBlockRecheck):
//    recheckCtx invokes each handle's SetLoaded callback synchronously on the
//    querying goroutine (holding f.inflight > 0 and r.inflight > 0), unlike
//    Handle.notify which runs on its own goroutine. A slow or blocking
//    SetLoaded callback stalls Definition/References/Rename from returning and
//    starves sibling handles on the same worktree.

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

func TestZZRevHoverLoadedRenameTellsBeforeReady(t *testing.T) {
	script, _ := renameFakeGopls(t)
	root := newRepo(t)
	fr := newHooked(t, Options{Binary: script})
	h1 := fr.Handle(root, ModeGopls, nil)
	h2 := fr.Handle(root, ModeGopls, nil)
	t.Cleanup(func() {
		h1.Release()
		h2.Release()
	})

	snap := snapOf(t, filepath.Join(root, "a.go"))
	at := atCall(root)

	var (
		told1, told2   atomic.Int32
		ready1, ready2 atomic.Value
		hoverErr2      atomic.Value
		statusAtTell1  atomic.Value
	)
	done1, done2 := make(chan struct{}, 2), make(chan struct{}, 2)
	h1.SetLoaded(func() {
		told1.Add(1)
		ready1.Store(h1.HoverReady())
		statusAtTell1.Store(h1.Status())
		done1 <- struct{}{}
	})
	h2.SetLoaded(func() {
		told2.Add(1)
		ready2.Store(h2.HoverReady())
		_, err := h2.Hover(context.Background(), at, snap)
		if err != nil {
			hoverErr2.Store(err)
		}
		done2 <- struct{}{}
	})

	if _, err := h1.Rename(context.Background(), at, snap, "NewName"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	for i, ch := range []chan struct{}{done1, done2} {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("h%d SetLoaded was not called", i+1)
		}
	}
	if told1.Load() != 1 || told2.Load() != 1 {
		t.Fatalf("SetLoaded called h1=%d h2=%d, want 1 1", told1.Load(), told2.Load())
	}
	if got := ready1.Load().(string); got != "" {
		t.Fatalf("BIG: at h1 SetLoaded during Rename, HoverReady()=%q (status=%q), want \"\" (ready)", got, statusAtTell1.Load())
	}
	if got := ready2.Load().(string); got != "" {
		t.Fatalf("BIG: at h2 SetLoaded during Rename, HoverReady()=%q, want \"\"", got)
	}
	if v := hoverErr2.Load(); v != nil {
		err := v.(error)
		var na *lookup.NotAsIs
		if errors.As(err, &na) && na.Why == "gopls loading" {
			t.Fatalf("BIG: at h2 SetLoaded during Rename, Hover() refused NotAsIs{%q}; burns the rest's single extra ask", na.Why)
		}
	}
}

func TestZZRevHoverLoadedDeadOrStoppedGoplsDuringSweepDoesNotTell(t *testing.T) {
	t.Run("stop_now_during_sweep", func(t *testing.T) {
		fk := newFake(t)
		root := newRepo(t)
		fr := newHooked(t, fk.options())
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		snap := snapOf(t, filepath.Join(root, "a.go"))
		if _, err := h.Definition(context.Background(), atCall(root), snap); err != nil {
			t.Fatalf("Definition: %v", err)
		}
		f := folderOf(t, fr.Front, root)
		f.mu.Lock()
		cl := f.loaded
		f.mu.Unlock()

		n := loadedCount(h)
		ld := &loadRec{cl: cl, since: 0, table: map[string]workspace.Blob{"a.go": snap.Files["a.go"]}}
		f.load.Store(ld)

		// Pause recheckCtx at f.queue (same seam as TestSetLoadedNotToldWhenALaterLoadReplacedIt).
		f.pmu.Lock()
		done := make(chan struct{})
		go func() { defer close(done); fr.recheck(f, cl, nil, true) }()
		for end := time.Now().Add(20 * time.Second); !inQueue(); {
			if time.Now().After(end) {
				f.pmu.Unlock()
				t.Fatal("recheck never reached f.queue")
			}
			time.Sleep(time.Millisecond)
		}

		// Stop gopls while the sweep is in flight.
		h.StopNow()
		f.pmu.Unlock()
		<-done

		if got := n.Load(); got != 0 {
			t.Fatalf("BIG: SetLoaded told %d time(s) after StopNow killed cl during sweep (HoverReady=%q), want 0", got, h.HoverReady())
		}
	})

	t.Run("crash_and_restart_during_sweep", func(t *testing.T) {
		fk := newFake(t)
		root := newRepo(t)
		fr := newHooked(t, fk.options())
		h := fr.Handle(root, ModeGopls, nil)
		t.Cleanup(h.Release)

		snap := snapOf(t, filepath.Join(root, "a.go"))
		if _, err := h.Definition(context.Background(), atCall(root), snap); err != nil {
			t.Fatalf("Definition: %v", err)
		}
		f := folderOf(t, fr.Front, root)
		f.mu.Lock()
		cl1 := f.loaded
		f.mu.Unlock()

		var told atomic.Int32
		var readyAtTell atomic.Value
		h.SetLoaded(func() {
			told.Add(1)
			readyAtTell.Store(h.HoverReady())
		})

		ld1 := &loadRec{cl: cl1, since: 0, table: map[string]workspace.Blob{"a.go": snap.Files["a.go"]}}
		f.load.Store(ld1)

		f.pmu.Lock()
		done := make(chan struct{})
		go func() { defer close(done); fr.recheck(f, cl1, nil, true) }()
		for end := time.Now().Add(20 * time.Second); !inQueue(); {
			if time.Now().After(end) {
				f.pmu.Unlock()
				t.Fatal("recheck never reached f.queue")
			}
			time.Sleep(time.Millisecond)
		}

		// cl1 crashes, and a new gopls start is already under way (StatusStarting,
		// before cl2 reaches send to replace f.load).
		fr.stopRepo(f.r, cl1, StatusFailed, nil)
		withLock(&f.r.mu, func() {
			f.r.up = &startRec{done: make(chan struct{})}
			fr.setStatus(f, StatusStarting)
		})
		t.Cleanup(func() {
			withLock(&f.r.mu, func() { f.r.up = nil })
		})

		f.pmu.Unlock()
		<-done

		if got := told.Load(); got != 0 {
			t.Fatalf("BIG: dead cl1's sweep told SetLoaded %d time(s) while cl2 is StatusStarting (HoverReady=%q); wastes waiting rest's one extra ask", got, readyAtTell.Load())
		}
	})
}

func TestZZRevHoverLoadedModeOffAndIndexNotTold(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fr := newHooked(t, fk.options())

	hGopls := fr.Handle(root, ModeGopls, nil)
	hOff := fr.Handle(root, ModeOff, nil)
	hIndex := fr.Handle(root, ModeIndex, nil)
	hSwitched := fr.Handle(root, ModeGopls, nil)
	t.Cleanup(func() {
		hGopls.Release()
		hOff.Release()
		hIndex.Release()
		hSwitched.Release()
	})

	goplsCh := make(chan struct{}, 4)
	var nGopls atomic.Int32
	hGopls.SetLoaded(func() {
		nGopls.Add(1)
		goplsCh <- struct{}{}
	})
	nOff := loadedCount(hOff)
	nIndex := loadedCount(hIndex)
	nSwitched := loadedCount(hSwitched)

	snap := snapOf(t, filepath.Join(root, "a.go"))
	if _, err := hGopls.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatalf("Definition 1: %v", err)
	}
	select {
	case <-goplsCh:
	case <-time.After(5 * time.Second):
		t.Fatal("hGopls SetLoaded not called on first sweep")
	}
	if nOff.Load() != 0 || nIndex.Load() != 0 {
		t.Errorf("SMALL: ModeOff/ModeIndex handles on same worktree told on sweep: off=%d index=%d, want 0 0", nOff.Load(), nIndex.Load())
	}

	// Switch hSwitched to ModeOff before a second sweep: must not be told.
	hSwitched.SetMode(ModeOff)
	before := nSwitched.Load()
	f := folderOf(t, fr.Front, root)
	f.mu.Lock()
	cl := f.loaded
	f.mu.Unlock()
	f.load.Store(&loadRec{cl: cl, since: math.MaxInt64, table: map[string]workspace.Blob{}})
	if _, err := hGopls.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatalf("Definition 2: %v", err)
	}
	select {
	case <-goplsCh:
	case <-time.After(5 * time.Second):
		t.Fatal("hGopls SetLoaded not called on second sweep")
	}
	if got := nSwitched.Load(); got != before {
		t.Errorf("SMALL: handle switched to ModeOff was still told on later sweep (%d -> %d)", before, got)
	}
}

func TestZZRevHoverLoadedBlockingCallbackDoesNotBlockRecheck(t *testing.T) {
	fk := newFake(t)
	root := newRepo(t)
	fr := newHooked(t, fk.options())

	h := fr.Handle(root, ModeGopls, nil)
	t.Cleanup(h.Release)

	entered := make(chan struct{})
	unblock := make(chan struct{})
	cbDone := make(chan struct{})
	h.SetLoaded(func() {
		defer close(cbDone)
		close(entered)
		<-unblock
	})

	defDone := make(chan error, 1)
	go func() {
		_, err := h.Definition(context.Background(), atCall(root), snapOf(t, filepath.Join(root, "a.go")))
		defDone <- err
	}()

	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("SetLoaded callback never entered")
	}

	var blocked bool
	select {
	case err := <-defDone:
		close(unblock)
		<-cbDone
		if err != nil {
			t.Fatalf("Definition: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		blocked = true
		close(unblock)
		<-cbDone
		if err := <-defDone; err != nil {
			t.Fatalf("Definition: %v", err)
		}
	}

	if blocked {
		t.Fatal("SMALL: SetLoaded callback ran synchronously inside recheckCtx and blocked Definition from returning (and held inflight > 0)")
	}
}
