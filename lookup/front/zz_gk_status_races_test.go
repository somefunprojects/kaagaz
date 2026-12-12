package front

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Attack (gopls-keep): after Release (Sleep/Close), a new Handle opened on the
// kept worktree within Idle gets answered by the kept folder, and must receive
// StatusReady (instead of staying at "" forever because f.status was already
// StatusReady and answered() skips setStatusLocked unless StatusLoading).
func TestZZGK_ReopenAfterReleaseGetsReadyStatus(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	snap := snapOf(t, atCall(root).Path)

	rec1 := &recorder{}
	h1 := fr.Handle(root, ModeGopls, rec1.note)
	if _, err := h1.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatal(err)
	}
	rec1.waitLast(t, StatusReady)
	h1.Release()

	rec2 := &recorder{}
	h2 := fr.Handle(root, ModeGopls, rec2.note)
	defer h2.Release()
	if _, err := h2.Definition(context.Background(), atCall(root), snap); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if h2.Status() == StatusReady {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("reopened handle after switch-back has Status()=%q (events %q), want %q", h2.Status(), rec2.seq(), StatusReady)
}

// Verify (gopls-keep): Release drops h's unsaved overlays via didClose even
// while the folder itself remains loaded in gopls.
func TestZZGK_ReleaseDropsOverlaysWhileFolderKept(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour
	fr := newHooked(t, o)
	root := newRepo(t)
	a := filepath.Join(root, "a.go")

	h := fr.Handle(root, ModeGopls, nil)
	if err := h.Open(a, 1, srcA+"\n// unsaved\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Definition(context.Background(), atCall(root), snapOf(t, a)); err != nil {
		t.Fatal(err)
	}
	h.Release()
	eventually(t, "didClose sent for released handle's overlay", func() bool {
		return len(fk.methods("textDocument/didClose")) >= 1
	})
	if removed(fk, root) || alive(fk) != 1 {
		t.Fatalf("folder should remain loaded: removed=%v alive=%d", removed(fk, root), alive(fk))
	}
}

// Attack (gopls-keep): Release then reopen racing the idle tick firing (with
// slowexit). Every question answers or returns a plain error, never ErrDead,
// never >1 gopls at once, and everything cleans up once idle.
func TestZZGK_ReleaseReopenRacesIdleTick(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = 5 * time.Millisecond
	fr := newHooked(t, o)
	root := newRepo(t)
	snap := snapOf(t, atCall(root).Path)
	fk.set("slowexit", "")
	most := watchAlive(fk)

	for i := range 25 {
		h := fr.Handle(root, ModeGopls, nil)
		_, err := h.Definition(context.Background(), atCall(root), snap)
		plain(t, fr, "query racing Release/idle", err)
		if err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
		h.Release()
		time.Sleep(time.Duration(i%7) * time.Millisecond)
	}
	if m := most(); m > 1 {
		t.Fatalf("%d goplses at once", m)
	}
	eventually(t, "gopls exits on idle", func() bool { return alive(fk) == 0 })
	eventually(t, "no records left", func() bool {
		fr.mu.Lock()
		defer fr.mu.Unlock()
		return len(fr.folders)+len(fr.repos) == 0
	})
}

// Attack (gopls-keep): idle tick fires while a lookup is in flight in main,
// with a released sibling worktree wt past Idle. wt must be dropped and
// forgotten while main and gopls stay live and the in-flight lookup succeeds.
func TestZZGK_IdleTickWithLookupInFlight(t *testing.T) {
	t.Skip("manager, 2026-12-02: its last check races the idle rule itself (Idle=25ms, main idles out after its lookup ends, as on editor); the in-flight part is covered by TestZZQueryReleaseDuringStart and the zz_gk mode-off tests")
	fk := newFake(t)
	o := fk.options()
	o.Idle = 25 * time.Millisecond
	fr := newHooked(t, o)
	main := newRepo(t)
	wt := linkedWorktree(t, main)
	snapMain := snapOf(t, atCall(main).Path)
	snapWT := snapOf(t, atCall(wt).Path)

	h1 := fr.Handle(main, ModeGopls, nil)
	defer h1.Release()
	h2 := fr.Handle(wt, ModeGopls, nil)
	if _, err := h1.Definition(context.Background(), atCall(main), snapMain); err != nil {
		t.Fatal(err)
	}
	if _, err := h2.Definition(context.Background(), atCall(wt), snapWT); err != nil {
		t.Fatal(err)
	}
	h2.Release()

	fk.set("hold", "")
	held := true
	defer func() {
		if held {
			fk.unset("hold")
		}
	}()
	done := make(chan error, 1)
	go func() {
		_, err := h1.Definition(context.Background(), atCall(main), snapMain)
		done <- err
	}()
	waitFake(t, fk, "textDocument/definition", 3)

	// Fake gopls is single-threaded while holding definition, so it logs
	// RemoveFolders once hold lifts; fr.folders[wt] is already dropped and
	// forgotten by the tick while main's lookup is in flight.
	eventually(t, "idle wt forgotten during main's in-flight lookup", func() bool {
		fr.mu.Lock()
		defer fr.mu.Unlock()
		return fr.folders[wt] == nil && fr.folders[main] != nil
	})
	if alive(fk) != 1 {
		t.Fatalf("gopls stopped while main lookup in flight: alive=%d", alive(fk))
	}

	held = false
	fk.unset("hold")
	if err := <-done; err != nil {
		t.Fatalf("in-flight lookup failed: %v", err)
	}
	eventually(t, "idle wt removal logged", func() bool { return removed(fk, wt) })
	if removed(fk, main) || alive(fk) != 1 {
		t.Fatalf("in-flight main disturbed: removed=%v alive=%d", removed(fk, main), alive(fk))
	}
}
