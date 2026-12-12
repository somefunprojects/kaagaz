package ui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

// MINOR: In lookAtTreeFor, `res.took = time.Since(start)` runs after look(ctx, cs)
// rather than in the defer. If a slow full look panics (caught by safego per R100
// when Strict is false), res.took stays 0, so takeTreeLook sets rv.fullNext to
// now + max(10s, 0) = 10s instead of 50x its actual elapsed duration.
func TestZZRev1F2iiPanickingFullLookHonors50xBackoff(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w := r.l.W
	w.cfg.Strict = false // production default: R100 catches panics
	w.cfg.OnServiceDown = func(string, string, any, []byte) {}

	const dur = 350 * time.Millisecond // 50x = 17.5 s > 10 s floor
	var calls atomic.Int32
	prevRM := reviewMoved
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		if calls.Add(1) == 1 {
			time.Sleep(dur)
			panic("injected slow full look panic")
		}
		return cs.Moved(ctx)
	}
	t.Cleanup(func() { reviewMoved = prevRM })

	// Trigger a full look via focus return; it runs for dur then panics.
	w.Event(r.s.h, port.FocusEvent{Focused: false})
	r.s.frame()
	w.Event(r.s.h, port.FocusEvent{Focused: true})
	r.s.settle()

	if calls.Load() != 1 {
		t.Fatalf("premise: expected 1 panicking full look, got %d", calls.Load())
	}

	// Drive frames for 14 s (< 17.5 s = 50x dur, > 10 s + 2 s floor).
	// Under 50x backoff, no second full look may start within 14 s.
	for start := time.Now(); time.Since(start) < 14*time.Second; time.Sleep(20 * time.Millisecond) {
		r.s.frame()
		if calls.Load() > 1 {
			t.Fatalf("second full look started %v after a %v panicking look (want >= %v, 50x duration)",
				time.Since(start), dur, 50*dur)
		}
	}
}
