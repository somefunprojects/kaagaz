package ui

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Reviewer (Fable), 2026-12-12, on the shown review's own check (F2(ii),
// runCheck).
//
// The bound F2(ii) set: a listed file's change within about 2 s, any other
// within max(10 s, 50x the last whole look). runCheck (and takeTreeLook,
// for a look that was asked for) sets the next whole look from the time
// the last one TOOK, whether or not it finished. A whole look that did not
// finish took as long as whatever stopped it: at its own 60 s bound (git
// hung once: a sleeping disk, a cold cache) that is 50 minutes in which the
// shown review runs no whole look of its own. All that time the head says
// "not checked", only the rows' stats are looked at, and a new file, a
// removal or a first write to a tracked file is not noticed until the
// person acts (focus, a mark, the reload key).
//
// A look that did not finish found out nothing about how long a look
// takes: the next whole look must come no later than a finished cheap
// look's would (10 s). The test's look fails after 0.4 s, which already
// puts the next whole look 20 s away.
func TestZZFableUnfinishedWholeCheckDelaysNextWhole(t *testing.T) {
	r := idleOpen(t)
	r.frames(5*time.Second, func() bool { return !r.w.LookingAtTree() }) // the load's own look landed

	const took = 400 * time.Millisecond
	rm := reviewMoved
	var failed atomic.Int32
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		if failed.CompareAndSwap(0, 1) {
			select {
			case <-time.After(took):
			case <-ctx.Done():
			}
			return "", errors.New("git did not answer") // a look that did not finish
		}
		return rm(ctx, cs)
	}
	t.Cleanup(func() { reviewMoved = rm })
	r.sf.Frame(time.Now()) // poll hands the check the look (pollCheck)
	r.wholeSoon()

	if _, ok := r.frames(8*time.Second, func() bool { return failed.Load() == 1 && r.w.rv.unchecked }); !ok {
		t.Fatalf("premise: the whole check that did not finish was not taken in (failed=%d unchecked=%v unsure=%v cov=%q)",
			failed.Load(), r.w.rv.unchecked, r.w.rv.unsure, r.cov())
	}
	r.w.mu.Lock()
	next := time.Until(r.w.rv.fullNext)
	r.w.mu.Unlock()
	if next > 10*time.Second+500*time.Millisecond {
		t.Errorf("a whole check that did not finish (it failed after %v) put the next whole look %v away, past the 10 s a finished look sets: "+
			"at a look's 60 s bound that is 50 minutes of %q with no whole look of its own, and a new or removed file goes unnoticed until the person acts",
			took, next.Round(100*time.Millisecond), r.cov())
	}
}
