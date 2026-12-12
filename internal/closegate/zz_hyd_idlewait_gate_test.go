package closegate

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestZZHydIdlewaitManyWaitersOneIdle: multiple LookOrWait callers share the
// pending wake channel, all wake on the single Leave, and as one wins Look and
// ends via Unlook or Decide the rest are woken in turn without deadlock.
func TestZZHydIdlewaitManyWaitersOneIdle(t *testing.T) {
	g := New()
	if !g.Enter() {
		t.Fatal("initial Enter refused")
	}

	const waiters = 16
	ready := make(chan struct{}, waiters)
	done := make(chan error, waiters)
	var wg sync.WaitGroup
	for i := range waiters {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			signaled := false
			for {
				n, ok, moved := g.LookOrWait()
				if ok {
					if id == 0 {
						g.Decide(n)
					} else {
						g.Unlook()
					}
					done <- nil
					return
				}
				if !signaled {
					signaled = true
					ready <- struct{}{}
				}
				if g.ClosedForGood() || g.Decided() {
					done <- nil
					return
				}
				select {
				case <-moved:
				case <-time.After(2 * time.Second):
					t.Errorf("waiter %d hung waiting for moved", id)
					done <- nil
					return
				}
			}
		}(i)
	}

	for range waiters {
		<-ready
	}
	g.Leave()

	// Once id==0 (or whoever wins first) decides, state may be gateShut;
	// CloseForGood wakes any remaining waiters checking ClosedForGood/Decided.
	deadline := time.After(3 * time.Second)
	finished := 0
	for finished < waiters {
		select {
		case <-done:
			finished++
			if g.Decided() && !g.ClosedForGood() {
				g.CloseForGood()
			}
		case <-deadline:
			t.Fatalf("only %d/%d waiters finished", finished, waiters)
		}
	}
	wg.Wait()
}

// TestZZHydIdlewaitBusyAgainAfterWake: when a delivery enters right after
// Leave woke LookOrWait, the next LookOrWait returns a fresh open channel that
// closes on the next Leave.
func TestZZHydIdlewaitBusyAgainAfterWake(t *testing.T) {
	g := New()
	if !g.Enter() {
		t.Fatal("Enter 1 refused")
	}
	_, ok, moved1 := g.LookOrWait()
	if ok || moved1 == nil {
		t.Fatal("expected refused LookOrWait")
	}
	g.Leave()
	if !isClosed(moved1) {
		t.Fatal("moved1 was not closed on Leave")
	}
	// Become busy again right after wake.
	if !g.Enter() {
		t.Fatal("Enter 2 refused")
	}
	_, ok, moved2 := g.LookOrWait()
	if ok || moved2 == nil {
		t.Fatal("expected refused LookOrWait on second busy")
	}
	if moved2 == moved1 || isClosed(moved2) {
		t.Fatal("expected a fresh open wake channel after re-busy")
	}
	g.Leave()
	if !isClosed(moved2) {
		t.Fatal("moved2 was not closed on second Leave")
	}
	n, ok, moved3 := g.LookOrWait()
	if !ok || moved3 != nil {
		t.Fatal("expected idle LookOrWait to succeed")
	}
	if !g.Decide(n) {
		t.Fatal("Decide failed on idle gate")
	}
}

// TestZZHydIdlewaitConcurrentSeamAndAdmission: concurrent Enter/Leave against
// LookOrWait/Unlook/Decide never misses a wake and never admits a delivery after
// Decide returns true.
func TestZZHydIdlewaitConcurrentSeamAndAdmission(t *testing.T) {
	for iter := range 100 {
		g := New()
		var decided atomic.Bool
		var late atomic.Int64
		var stopWriters atomic.Bool
		var writers sync.WaitGroup
		for range 3 {
			writers.Add(1)
			go func() {
				defer writers.Done()
				for !stopWriters.Load() {
					if g.Enter() {
						if decided.Load() {
							late.Add(1)
						}
						runtime.Gosched()
						g.Leave()
					}
					runtime.Gosched()
				}
			}()
		}

		var waiters sync.WaitGroup
		for w := range 3 {
			waiters.Add(1)
			go func(id int) {
				defer waiters.Done()
				dl := time.Now().Add(2 * time.Second)
				for time.Now().Before(dl) {
					if g.Decided() {
						return
					}
					n, ok, moved := g.LookOrWait()
					if ok {
						if id == 0 {
							if g.Decide(n) {
								decided.Store(true)
								return
							}
						} else {
							g.Unlook()
						}
						continue
					}
					if g.Decided() {
						return
					}
					select {
					case <-moved:
					case <-time.After(500 * time.Millisecond):
						if !g.Decided() {
							t.Errorf("iter %d waiter %d timed out with gate state=%d busy=%d", iter, id, g.State(), g.InFlight())
						}
						return
					}
				}
			}(w)
		}

		// Ensure waiter 0 eventually gets a clean shot if writers keep churning.
		time.AfterFunc(10*time.Millisecond, func() { stopWriters.Store(true) })
		waiters.Wait()
		stopWriters.Store(true)
		writers.Wait()
		if late.Load() > 0 {
			t.Fatalf("iter %d: %d deliveries admitted after Decide", iter, late.Load())
		}
	}
}

// TestZZHydIdlewaitNoGoroutineLeak10k: 10,000 LookOrWait refusal/wake/Decide/Reset
// cycles must not leak goroutines.
func TestZZHydIdlewaitNoGoroutineLeak10k(t *testing.T) {
	runtime.GC()
	before := runtime.NumGoroutine()
	g := New()
	for range 10000 {
		if !g.Enter() {
			t.Fatal("Enter refused")
		}
		_, ok, moved := g.LookOrWait()
		if ok || moved == nil {
			t.Fatal("expected refused LookOrWait")
		}
		g.Leave()
		<-moved
		n, ok, moved2 := g.LookOrWait()
		if !ok || moved2 != nil {
			t.Fatal("expected idle LookOrWait")
		}
		if !g.Decide(n) {
			t.Fatal("Decide failed")
		}
		g.Reset()
	}
	runtime.GC()
	after := runtime.NumGoroutine()
	if after > before+4 {
		t.Fatalf("goroutine count grew from %d to %d over 10,000 cycles", before, after)
	}
}
