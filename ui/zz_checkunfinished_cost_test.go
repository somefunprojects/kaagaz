package ui

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Reviewer (Gemini Neon), 2026-12-12, on t3/check-unfinished-look (ui/reviewtree.go, runCheck).
//
// BIG: runCheck now sets res.took only when err == nil, so EVERY unfinished
// whole look leaves res.took == 0 and sets rv.fullNext to now + 10 s with no
// backoff. On editor before this change, a persistent slow failure or a look
// hitting its 60 s bound (a dead mount, hung git, or huge slow tree) still
// honored the 50x spacing (<= 2% duty cycle: 60 s every 50 min). With this
// change, repeated slow failures or 60 s timeouts run a new 60 s whole look
// 10 s after the previous one ended, forever while the pane is shown (up to
// 60 s / 70 s = 85.7% duty cycle, breaking the 2% bound).
func TestZZCheckUnfinishedRepeatedSlowFailuresBreakCostBound(t *testing.T) {
	r := idleOpen(t)
	r.frames(5*time.Second, func() bool { return !r.w.LookingAtTree() }) // landing look done

	const took = 400 * time.Millisecond // 50x = 20 s > 10 s floor
	rm := reviewMoved
	var failed atomic.Int32
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		select {
		case <-time.After(took):
		case <-ctx.Done():
			return "", ctx.Err()
		}
		failed.Add(1)
		return "", errors.New("git hung on dead mount")
	}
	t.Cleanup(func() { reviewMoved = rm })
	r.sf.Frame(time.Now()) // poll hands the hook to shownCheck

	// Drive 3 consecutive slow failing whole looks (like a persistent dead mount
	// or a tree whose git listing repeatedly hits the 60 s bound).
	for want := int32(1); want <= 3; want++ {
		r.wholeSoon()
		if _, ok := r.frames(8*time.Second, func() bool {
			r.w.mu.Lock()
			idle := r.w.chk.stop == nil && r.w.treeRes == nil
			r.w.mu.Unlock()
			return failed.Load() >= want && idle
		}); !ok {
			t.Fatalf("premise: consecutive slow failing whole check %d did not complete (failed=%d cov=%q)", want, failed.Load(), r.cov())
		}
	}

	r.w.mu.Lock()
	next := time.Until(r.w.rv.fullNext)
	r.w.mu.Unlock()
	if next <= 10*time.Second+500*time.Millisecond {
		t.Errorf("after %d consecutive slow failing whole looks (%v each), fullNext is still only %v away (want backoff past 10 s floor, e.g. toward 50x=%v to hold the 2%% cost bound; at the 60 s bound this runs 60 s out of every 70 s forever)",
			failed.Load(), took, next.Round(100*time.Millisecond), 50*took)
	}
}
