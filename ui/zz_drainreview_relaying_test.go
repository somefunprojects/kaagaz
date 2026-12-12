package ui

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Known bug guard: ui/control.go's w.drain takes the whole batch (*q = nil)
// and executes each job without per-job recovery; only the outer Frame guard
// (w.guard("frame") under R100 / Strict: false) catches a panic. When an
// earlier job in the same w.jobs batch panics, w.drain unwinds and discards
// the remaining jobs in that batch. A busy flag cleared by a subsequent post
// in the same batch (here w.rv.relaying, set by ui/layout.go fitLayout and
// cleared by its deferred w.post) stays true permanently, leaving
// Workspace.Busy() stuck true on a live editor with no background work or
// queued jobs remaining.
func TestZZDrainReviewEarlierJobPanicLeavesRelayingBusyStuck(t *testing.T) {
	var panics atomic.Int32
	r := newTornRig(t, func(c *Config) {
		c.Strict = false
		c.OnPanic = func(string, any, []byte) { panics.Add(1) }
	})
	w, s := r.w, r.s
	w.bg.Wait()
	s.until("initial review idle", func() bool { return !w.Busy() && !w.Queued() })

	// Enqueue an earlier job in w.jobs that panics when drained.
	w.post(func(port.Host) {
		panic("simulated panic in earlier w.jobs entry")
	})

	// Start a review relayout (sets w.rv.relaying = true and spawns the
	// relayout goroutine), then wait for it to enqueue its deferred post
	// (which clears w.rv.relaying = false) behind the panicking job.
	w.Run(s.h, CmdOrderByCalls)
	if !w.rv.relaying {
		t.Fatal("premise: CmdOrderByCalls did not start a relayout (rv.relaying=false)")
	}
	w.bg.Wait()

	w.mu.Lock()
	batchLen := len(w.jobs)
	w.mu.Unlock()
	if batchLen < 2 || !w.rv.relaying || !w.Busy() {
		t.Fatalf("premise: expected panicking job ahead of relayout post in w.jobs (batch=%d relaying=%v busy=%v)",
			batchLen, w.rv.relaying, w.Busy())
	}

	// Frame drains w.jobs as one batch: the earlier job panics (caught by
	// w.guard("frame") with Strict off) and drops fitLayout's post.
	s.frame()
	if panics.Load() == 0 {
		t.Fatal("premise: expected caught panic from earlier job in w.drain")
	}

	// Drive healthy frames on the live workspace so any post-relayout refresh
	// can settle once w.drain has per-job recovery, while still failing fast
	// when rv.relaying is stuck true.
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); {
		s.frame()
		if !w.Busy() && !w.Queued() {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	w.bg.Wait()

	if w.Queued() {
		t.Fatal("premise: jobs still queued after healthy frames")
	}
	if w.Busy() {
		t.Fatalf("Workspace.Busy() stuck true on live workspace after earlier job panicked in w.drain (rv.relaying=%v, panics=%d)",
			w.rv.relaying, panics.Load())
	}
}
