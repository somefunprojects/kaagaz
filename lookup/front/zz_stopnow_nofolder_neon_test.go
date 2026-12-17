package front

// Reviewer tests (Gemini Neon, t3/open-two-editors 1ba243e89, the 5-line mend
// in Handle.StopNow): failing tests only.

import (
	"context"
	"testing"
	"time"
)

// Gap in the mend's promise (red on 1ba243e89 and also red on 4d86cbb32):
// Handle.StopNow falls back to setStatusLocked(&folder{root: h.root},
// StatusStopped) only when fr.folders[h.root] is already nil under fr.mu.
// When f is still present under fr.mu, StopNow releases fr.mu and calls
// stopRepo(f.r, nil, StatusStopped, nil). If a background forget(r) (from
// another editor's Release, reap, or dropFolder) deletes f from r.folders
// between StopNow's fr.mu unlock and stopRepo's r.mu lock, stopRepo clones an
// empty r.folders and tells no editor at h.root "stopped". Those editors stay
// at their prior status (here StatusFailed; the same holds for StatusStarting
// or StatusIdle), from which openFunc's next open starts gopls after StopNow.
func TestZZStopNowNoFolderNeonRacingForgetLeavesEditorNotStopped(t *testing.T) {
	fk := newFake(t)
	fk.set("failinit", "")
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	h1 := fr.Handle(root, ModeGopls, nil)
	h2 := fr.Handle(root, ModeGopls, nil)
	h3 := fr.Handle(root, ModeGopls, nil)
	t.Cleanup(h2.Release)
	t.Cleanup(h3.Release)

	snap := snapOf(t, atCall(root).Path)
	_, _ = h1.Definition(context.Background(), atCall(root), snap)
	if st := h2.Status(); st != StatusFailed {
		t.Fatalf("premise: h2 status = %q, want %q", st, StatusFailed)
	}
	if st := h3.Status(); st != StatusFailed {
		t.Fatalf("premise: h3 status = %q, want %q", st, StatusFailed)
	}

	var f *folder
	withLock(&fr.mu, func() { f = fr.folders[root] })
	if f == nil {
		t.Fatal("premise: expected folder record while h1 still holds it")
	}
	r := f.r

	// Hold r.mu so h1.Release()'s background forget(r) parks on r.mu.Lock().
	r.mu.Lock()
	rHeld := true
	defer func() {
		if rHeld {
			r.mu.Unlock()
		}
	}()
	h1.Release()

	// Hold fr.mu (valid order: r.mu -> fr.mu) and park h2.StopNow() as the
	// first waiter on fr.mu.
	fr.mu.Lock()
	frHeld := true
	defer func() {
		if frHeld {
			fr.mu.Unlock()
		}
	}()

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		h2.StopNow()
	}()
	// Wait until h2.StopNow() has passed its h2.mu section and reached fr.mu.Lock().
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		var gen uint64
		withLock(&h2.mu, func() { gen = h2.stopGen })
		if gen > 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("premise: h2.StopNow did not reach fr.mu")
		}
	}
	time.Sleep(15 * time.Millisecond)

	// Release r.mu so forget(r) takes r.mu and parks behind h2.StopNow() on fr.mu.
	rHeld = false
	r.mu.Unlock()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if !r.mu.TryLock() {
			break
		}
		r.mu.Unlock()
		if time.Now().After(end) {
			t.Fatal("premise: forget(r) did not acquire r.mu")
		}
	}
	time.Sleep(15 * time.Millisecond)

	// Release fr.mu: h2.StopNow() wakes first, sees f != nil, drops fr.mu, and
	// blocks on r.mu inside stopRepo while forget(r) deletes f from r.folders.
	frHeld = false
	fr.mu.Unlock()

	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("h2.StopNow did not return")
	}

	if h2.Status() != StatusStopped || h3.Status() != StatusStopped {
		t.Fatalf("after h2.StopNow racing forget(r): h2.Status=%q h3.Status=%q, want both %q (folder forgotten=%v)",
			h2.Status(), h3.Status(), StatusStopped, func() bool {
				var gone bool
				withLock(&fr.mu, func() { gone = fr.folders[root] == nil })
				return gone
			}())
	}
}

// Pre-existing gap (red on 1ba243e89 and also red on 4d86cbb32): forget(r)
// deletes an orphaned folder from fr.folders and r.folders without checking
// r.up == nil. When editor 1 closes during a slow/hung start, forget deletes
// the folder while gopls is still starting in initialize; editor 2's StopNow
// then sees fr.folders[root] == nil, tells editor 2 "stopped", and never
// cancels r.startCancel, leaving the gopls start running uncancelled.
func TestZZStopNowNoFolderNeonDoesNotCutStartAfterOrphanForget(t *testing.T) {
	fk := newFake(t)
	fk.set("holdinit", "")
	t.Cleanup(func() { fk.unset("holdinit") })
	fr := newHooked(t, fk.options())
	root := newRepo(t)
	h1 := fr.Handle(root, ModeGopls, nil)
	h2 := fr.Handle(root, ModeGopls, nil)
	t.Cleanup(h2.Release)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	snap := snapOf(t, atCall(root).Path)
	qDone := make(chan struct{})
	go func() {
		defer close(qDone)
		_, _ = h1.Definition(ctx, atCall(root), snap)
	}()

	eventually(t, "h2 sees starting and gopls is alive", func() bool {
		return h2.Status() == StatusStarting && alive(fk) == 1
	})

	// Editor 1 closes while initialize is still held: f.inflight drops to 0,
	// f.users drops to 0, and forget(r) deletes f while r.up != nil.
	cancel()
	<-qDone
	h1.Release()

	eventually(t, "folder forgotten while start still in flight", func() bool {
		var gone bool
		withLock(&fr.mu, func() { gone = fr.folders[root] == nil })
		return gone
	})
	if alive(fk) != 1 {
		t.Fatalf("premise: expected gopls still alive in initialize, got alive=%d", alive(fk))
	}

	h2.StopNow()

	// StopNow must cut the start under way even while holdinit stays set
	// (compare TestH4StopNowWhileStarting).
	for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		if alive(fk) == 0 {
			return
		}
	}
	t.Fatalf("h2.StopNow left gopls start uncancelled while holdinit held (alive=%d, h2.Status=%q)", alive(fk), h2.Status())
}
