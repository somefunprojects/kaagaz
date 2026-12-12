package interleave

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/yield"
)

// When a run times out in around("before"), runner.run marks cur.abandoned
// and skips w.Op, yet still executes around("after") and w.Check() once
// before unblocks (interleave.go:399-402). If w.Check() passes a tracked
// yield point (as text/buffer's interleaveBufferWorld.Check does via
// b.Snapshot()), the abandoned run hits r.hit on its own goroutine while the
// next order's Op holds r.cur, causing the innocent next order to fail falsely.
func TestZZTgrev4AbandonedBeforeDoesNotRunCheckOrPoisonNextOrder(t *testing.T) {
	was := hang
	hang = 40 * time.Millisecond
	t.Cleanup(func() { hang = was })

	var (
		hungOnce     atomic.Bool
		unblockSlow  = make(chan struct{})
		unblockOnce  sync.Once
		slowClosed   = make(chan struct{})
		slowCloseEnd sync.Once
		checkRan     atomic.Bool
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
						unblockOnce.Do(func() { close(unblockSlow) })
						<-slowClosed
					}
					yield.Point("zz.z")
				},
				Events: []Event{
					{Name: "slow", Do: func() {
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
				Check: func() error {
					if isSlowBefore {
						checkRan.Store(true)
					}
					// Mirror real worlds (e.g. buffer.Snapshot) that read via a
					// tracked yield point in Check.
					yield.Point("zz.z")
					return nil
				},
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

	for _, f := range res.Fails {
		if f.Order.String() == "good@before" {
			t.Fatalf("abandoned slow@before ran Check (checkRan=%v) during good@before and poisoned it: %v (%s)",
				checkRan.Load(), f.Err, res.Summary())
		}
	}
	if checkRan.Load() {
		t.Fatalf("Check ran on abandoned slow@before run whose Op never started (%s)", res.Summary())
	}
}

// A hang in around("after") or w.Check() occurs after w.Op returns
// (cur.opEnded == true), so runner.run does not join errLeftRunning
// (interleave.go:415-417) and Explore keeps running subsequent orders while
// the hung run is still running.
func TestZZTgrev4HangInAfterStopsExplore(t *testing.T) {
	was := hang
	hang = 40 * time.Millisecond
	t.Cleanup(func() { hang = was })

	var (
		runs            atomic.Int32
		stuckAfterStart = make(chan struct{})
		stuckStartOnce  sync.Once
		unblockStuck    = make(chan struct{})
		unblockOnce     sync.Once
		stuckDone       = make(chan struct{})
		stuckDoneOnce   sync.Once
		ranAfterHang    atomic.Bool
	)
	t.Cleanup(func() {
		unblockOnce.Do(func() { close(unblockStuck) })
	})

	res := Explore(t, Scenario{
		Setup: func(testing.TB) World {
			runID := runs.Add(1)
			var isStuck bool
			return World{
				Op: func() {
					yield.Point("zz.after")
					select {
					case <-stuckAfterStart:
						// A subsequent order's Op is running while stuck@after
						// is still hung.
						if !isStuck {
							ranAfterHang.Store(true)
						}
					default:
					}
				},
				Events: []Event{
					{Name: "stuck", Do: func() {
						// Step 2 tries: stuck@before (run 3), good@before (4),
						// stuck@zz.after#1 (5), good@zz.after#1 (6), stuck@after (7).
						if runID == 7 {
							isStuck = true
							stuckStartOnce.Do(func() { close(stuckAfterStart) })
							<-unblockStuck
							stuckDoneOnce.Do(func() { close(stuckDone) })
						}
					}},
					{Name: "good", Do: func() {}},
				},
				Check: func() error { return nil },
			}
		},
		Points:  []string{"zz.after"},
		MaxFail: 10,
	})

	unblockOnce.Do(func() { close(unblockStuck) })
	<-stuckDone

	if ranAfterHang.Load() {
		t.Fatalf("Explore continued running orders while stuck@after was still hung (%+v; %s)", res.Fails, res.Summary())
	}
}
