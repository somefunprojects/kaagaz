package embed

import (
	"errors"
	"testing"
	"time"
)

// deepPanic panics n frames down: the report's debug.Stack then takes
// milliseconds, a window in which a goroutine marked done before its report
// lets Close's teardown (its e.wg.Wait) and Done go ahead of the stop.
//
//go:noinline
func deepPanic(n int, v string) int {
	if n == 0 {
		panic(v)
	}
	return deepPanic(n-1, v) + 1
}

// Once Done is closed, Err has the panic of an Editor goroutine (spawn,
// e.wg) that panicked during Close: Close's teardown waits for those
// goroutines, and a goroutine is marked done only after its report (the
// stop that Err says). The goroutine panics from Close's unsubscribe, the
// step right before that wait. Red when it is marked done first.
func TestPanicDuringCloseIsInErrOnceDone(t *testing.T) {
	hcLax(t)
	r := newRig(t, Options{Root: localRoot(t)})
	ed := r.ed
	t.Cleanup(func() { // before hcLax's: a late report must not meet strict again
		for end := time.Now().Add(5 * time.Second); ed.fault.Load() == nil && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
	})
	const boom = "simulated panic in an Editor goroutine during Close"
	goPanic := make(chan struct{})
	ed.mu.Lock()
	ed.unsubRemote = func() { close(goPanic) } // Close's teardown calls it just before e.wg.Wait
	ed.mu.Unlock()
	if !ed.spawn(func() {
		<-goPanic
		deepPanic(4000, boom)
	}) {
		t.Fatal("premise: spawn refused before Close")
	}
	closeOK(t, ed)
	select {
	case <-ed.Done():
	case <-time.After(closeWait(ed.opts.CloseWait) + releaseWait + 10*time.Second):
		t.Fatal("Done never closed")
	}
	var pe *PanicError
	if err := ed.Err(); !errors.Is(err, ErrStopped) || !errors.As(err, &pe) || pe.Value != boom {
		t.Fatalf("Done closed and Err does not have the goroutine's panic: %v", err)
	}
}
