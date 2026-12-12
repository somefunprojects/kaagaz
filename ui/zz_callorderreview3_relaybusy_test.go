package ui

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

// SMALL (busy-false-while-load-waiting-on-relayout): When a reload is asked
// while a relayout is in flight (rv.relaying == true), poll() clears
// w.reviewDirty before checking rv.relaying and calls loadReview(), which
// converts it into rv.again = true. When fitLayout()'s posted callback runs
// in runJobs() later in the same frame, it clears rv.relaying = false without
// starting the queued load. Because Workspace.Busy() checks reviewDirty and
// againNext but omits rv.again, Busy() (and Queued()) both return false at
// the end of that frame even though a reload for the shown review is still
// owed and has not started.
func TestZZCallOrderReview3BusyFalseWhileReloadQueuedBehindRelayout(t *testing.T) {
	h := &heldLoads{}
	w, s := newRemoteLayoutWS(t, func(ctx context.Context, server, b string, o changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
		return h.load(ctx, server, b, o)
	})
	loadsBefore := w.rv.loads

	// Start a relayout (sets rv.relaying = true, spawns relayout goroutine),
	// and before any frame runs, also ask for a review reload.
	w.Run(s.h, CmdOrderByCalls)
	if !w.rv.relaying {
		t.Fatal("premise: CmdOrderByCalls did not start a relayout")
	}
	w.Run(s.h, CmdReviewReload)

	// Wait for the background relayout goroutine to finish and enqueue its
	// completion job in w.jobs, without running a frame yet.
	deadline := time.Now().Add(5 * time.Second)
	for !w.Queued() {
		if time.Now().After(deadline) {
			t.Fatal("premise: relayout did not post completion job")
		}
		time.Sleep(time.Millisecond)
	}

	// Run one frame: poll() runs first (while rv.relaying is still true,
	// clearing reviewDirty and setting rv.again = true), then runJobs() runs
	// fitLayout's posted callback (clearing rv.relaying = false).
	s.frame()

	if w.rv.loads != loadsBefore || w.rv.loading || w.rv.relaying || !w.rv.again {
		t.Fatalf("premise: expected relayout finished with reload still pending in rv.again (loads=%d/%d, loading=%v, relaying=%v, again=%v, dirty=%v)",
			w.rv.loads, loadsBefore, w.rv.loading, w.rv.relaying, w.rv.again, w.reviewDirty.Load())
	}
	if !w.Busy() && !w.Queued() {
		t.Fatalf("Busy() and Queued() are both false while a CmdReviewReload is still pending behind relayout (again=%v, loading=%v, relaying=%v, dirty=%v, loads=%d)",
			w.rv.again, w.rv.loading, w.rv.relaying, w.reviewDirty.Load(), w.rv.loads)
	}
}
