// Package loadbudget gives a wall-clock test a time budget that grows with
// how slow the machine is while the test runs, so that load from other
// processes (other agents' builds and checks) does not fail it, while a real
// regression still does.
//
// The ruling (front, 2026-11-26): a test the check depends on must not fail
// from machine load. A test that must measure time runs in
// scripts/check.serial and takes its budget from this package, never a
// fixed number of milliseconds.
//
// How: a calibration run is a fixed amount of CPU work cut into 20 pieces
// with a 50 µs sleep after each, so it pays what a loaded machine charges a
// UI-thread call: losing the CPU, and waiting for it again after every wake
// (a call that reads files or hands work to goroutines wakes many times; a
// pure CPU loop scaled 1.3x under burners where New scaled up to 9x, a run
// with wakes 2.5-4x). It takes about Ref on a quiet machine. Watch takes
// four runs and then one every 100 ms for as long as the test lives; Budget
// first tops the runs up to eight (so a single short call has four runs
// before it and four after it), then is
//
//	max(quiet, quiet * slowest / Ref)
//
// where slowest is the slowest run since the first live Watch began. K =
// quiet/Ref is the multiple of the calibration the budget is: 50 ms / 6.5 ms
// = 7.7 for the frame budget. On a quiet machine the budget is about the
// quiet budget; on a loaded one, an OS delay D on the measured call lands on
// the calibration runs too and adds about K*D. A real regression (a 2.8 s
// frame) stays several times over the budget of the most loaded machine
// measured (see below).
//
// Measured on the owner's 12-core Apple machine (2026-11-26), 100 runs each:
// quiet (load ~18), median 6.5 ms, max 8.7 ms; with 24 `yes` burners (load
// 40-70 with the other agents' work), median 17 ms, p90 28 ms, max 47 ms,
// so the 50 ms budget becomes ~130-360 ms.
//
// **Doubt**: work the test itself runs on every core (a build that
// saturates the machine) slows the calibration too and widens the budget;
// what these tests guard is the UI thread being held, which that does not
// excuse, but a budget here is lenient under load by design.
//
// Only tests import this package.
package loadbudget

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Ref is what one calibration run takes on a quiet machine.
const Ref = 6500 * time.Microsecond

const (
	work    = 3_250_000 // the run's CPU part: about 5 ms on a quiet machine
	pieces  = 20        // it is cut into, each followed by a wake
	nap     = 50 * time.Microsecond
	period  = 100 * time.Millisecond // how often Watch samples
	atStart = 4                      // runs Watch takes before the measured work
	atLeast = 8                      // runs a budget is taken from
)

var sink atomic.Uint64

// bufLen is 32 KiB of uint64: stays in L1, so the run is CPU, not memory.
const bufLen = 1 << 12

// Sample runs the calibration once and returns its wall time.
func Sample() time.Duration {
	// Each run has its own buffer: the sampler goroutine and the test's own
	// Watch/Budget calls run Sample at the same time.
	var buf [bufLen]uint64
	start := time.Now()
	x := uint64(0x9e3779b97f4a7c15)
	for p := 0; p < pieces; p++ {
		for i := 0; i < work/pieces; i++ {
			x ^= x << 13
			x ^= x >> 7
			x ^= x << 17
			buf[x&(uint64(len(buf))-1)] += x
		}
		time.Sleep(nap)
	}
	sink.Add(x)
	return time.Since(start)
}

var st struct {
	mu      sync.Mutex
	live    int           // Watches alive
	stop    chan struct{} // closes the sampler when live drops to 0
	slowest time.Duration // since the epoch began
	n       int           // runs since the epoch began
	last    time.Time     // when the last run ended
}

func record(d time.Duration) {
	st.mu.Lock()
	st.slowest = max(st.slowest, d)
	st.n++
	st.last = time.Now()
	st.mu.Unlock()
}

// Watch samples the calibration from now until tb ends (four runs now, then
// one every 100 ms). Call it at the start of the test, before what it
// measures, so the budget sees the load the measurement saw. Watches of
// tests running together share one sampler.
func Watch(tb testing.TB) {
	st.mu.Lock()
	st.live++
	if st.live == 1 { // a new epoch: forget the load before it
		st.slowest, st.n = 0, 0
		st.stop = make(chan struct{})
		go sampler(st.stop)
	}
	st.mu.Unlock()
	for range atStart {
		record(Sample())
	}
	tb.Cleanup(func() {
		st.mu.Lock()
		st.live--
		if st.live == 0 {
			close(st.stop)
		}
		st.mu.Unlock()
	})
}

func sampler(stop chan struct{}) {
	tk := time.NewTicker(period)
	defer tk.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tk.C:
			record(Sample())
		}
	}
}

// Budget is quiet scaled by how slow the machine has been: max(quiet,
// quiet * slowest / Ref). Once eight runs are in (the first call may take
// the missing ones, about 6.5 ms each) it is a lock and a read, so it may
// be called per measured call. With no Watch live and no run in the last
// 100 ms, it starts a new epoch of eight runs taken now.
func Budget(quiet time.Duration) time.Duration {
	st.mu.Lock()
	if st.live == 0 && time.Since(st.last) >= period {
		st.slowest, st.n = 0, 0
	}
	missing := atLeast - st.n
	st.mu.Unlock()
	for range missing {
		record(Sample())
	}
	st.mu.Lock()
	slowest := st.slowest
	st.mu.Unlock()
	return max(quiet, time.Duration(float64(quiet)*float64(slowest)/float64(Ref)))
}

// Factor is slowest / Ref, for a test's log line.
func Factor() float64 {
	st.mu.Lock()
	defer st.mu.Unlock()
	return float64(st.slowest) / float64(Ref)
}
