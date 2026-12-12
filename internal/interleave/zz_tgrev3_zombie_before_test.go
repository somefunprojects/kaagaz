package interleave

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/yield"
)

// When a run times out in around("before"), runner.run marks cur.g (= 0) and
// cur.rg in r.dead and moves on to the next order. The timed-out goroutine
// never checks whether it was abandoned: once its "before" event unblocks, it
// spawns its Op goroutine, unconditionally overwrites r.cur = cur (clobbering
// the active next order), and then clears r.cur = nil when its zombie Op ends.
// Any off-goroutine yield pass in the next order is then silently dropped and
// that order passes falsely.
func TestZZTgrev3TimedOutBeforeDoesNotClobberNextRun(t *testing.T) {
	was := hang
	hang = 40 * time.Millisecond
	t.Cleanup(func() { hang = was })

	var (
		hungOnce     atomic.Bool
		unblockSlow  = make(chan struct{})
		unblockOnce  sync.Once
		slowClosed   = make(chan struct{})
		slowCloseEnd sync.Once
	)
	t.Cleanup(func() {
		unblockOnce.Do(func() { close(unblockSlow) })
	})

	res := Explore(t, Scenario{
		Setup: func(testing.TB) World {
			var isSlowBefore, isGoodBefore bool
			return World{
				Op: func() {
					if isGoodBefore {
						// Wake the timed-out slow@before run and wait until its
						// deferred Close has run (after any zombie Op it spawned
						// has overwritten and cleared r.cur).
						unblockOnce.Do(func() { close(unblockSlow) })
						<-slowClosed
						// Now pass the tracked point on a non-Op goroutine: by
						// the harness's promise this order MUST fail.
						var wg sync.WaitGroup
						wg.Add(1)
						go func() {
							defer wg.Done()
							yield.Point("zz.z")
						}()
						wg.Wait()
						return
					}
					yield.Point("zz.z")
				},
				Events: []Event{
					{Name: "slow", Do: func() {
						// Only block on the first call (slow@before).
						if hungOnce.CompareAndSwap(false, true) {
							isSlowBefore = true
							<-unblockSlow
						}
					}},
					{Name: "good", Do: func() {
						if hungOnce.Load() {
							isGoodBefore = true
						}
					}},
				},
				Check: func() error { return nil },
				Close: func() {
					if isSlowBefore {
						slowCloseEnd.Do(func() { close(slowClosed) })
					}
				},
			}
		},
		Points:  []string{"zz.z"},
		MaxFail: 10,
	})

	var goodBeforeFailed bool
	for _, f := range res.Fails {
		if f.Order.String() == "good@before" {
			goodBeforeFailed = true
		}
	}
	if !goodBeforeFailed {
		t.Fatalf("good@before passed an off-goroutine yield point, but timed-out slow@before clobbered r.cur and let good@before pass (%+v; %s)",
			res.Fails, res.Summary())
	}
}
