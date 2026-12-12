package front

// Review 2 of t3/def-byname-loading (46b16cef8): acquire's new ctx check
// ("never a start for a question already ended") returns before
// acquireStep counts the question in flight, but queryNow's deferred
// release uncounts it all the same. One question cancelled between its
// routing and acquire leaves r.inflight and f.inflight at -1 for good, and
// every stop whose condition is "r.inflight == 0" (idle, memory, an
// editor gone during the start) never fires: gopls is held until the
// process exits.

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestZZByNameReview2CancelBeforeAcquireKeepsInflightBalanced(t *testing.T) {
	fk := newFake(t)
	o := fk.options()
	o.Idle = time.Hour // idleness is set below, not waited for
	fr := newHooked(t, o)
	root := newRepo(t)
	h := fr.Handle(root, ModeGopls, nil)
	snap := snapOf(t, filepath.Join(root, "a.go"))
	if _, err := h.Definition(context.Background(), atCall(root), snap); err != nil { // gopls up, the folder loaded
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var once sync.Once
	fr.onRouted = func(*folder) { once.Do(cancel) } // the click moved on just after routing
	if _, err := h.Definition(ctx, atCall(root), snap); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled question: %v", err)
	}
	fr.onRouted = nil

	var f *folder
	withLock(&fr.mu, func() { f = fr.folders[root] })
	var rin, fin int
	withLock(&f.r.mu, func() { rin, fin = f.r.inflight, f.inflight })
	if rin != 0 || fin != 0 {
		t.Errorf("after one cancelled question, nothing in flight: repo %d, folder %d, want 0 and 0", rin, fin)
	}

	// What the user meets: gopls idle past Idle is never stopped.
	withLock(&f.r.mu, func() {
		f.lastAsked = time.Now().Add(-2 * o.Idle)
		f.r.lastUse = f.lastAsked
	})
	select {
	case fr.kick <- struct{}{}:
	default:
	}
	select {
	case got := <-fr.stop:
		if got != "idle" {
			t.Fatalf("stop %q, want idle", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("gopls idle for 2x Idle was not stopped in 5 s (%d alive): the uncounted release holds it", alive(fk))
	}
}
