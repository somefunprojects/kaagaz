package embed

import (
	"testing"
	"time"
)

// TestIdleWaitInputEndingBeforeTheWaitWakesItAtOnce (promise 2 of the
// idle wait): the input under way ends after Close's look refused and
// before Close waits (the seam, idleWaitHook). Close must still decide at
// once, not sleep to its bound (here a minute). A wake channel taken
// apart from the look would be a new one that nothing closes: Close would
// hang until the bound and this test fails at its own 20 s. No sleeps:
// the outcome never depends on timing.
func TestIdleWaitInputEndingBeforeTheWaitWakesItAtOnce(t *testing.T) {
	was := inputWait.Load()
	inputWait.Store(int64(time.Minute))
	defer inputWait.Store(was)
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	end := r105Input(t, r)
	seams := 0
	idleWaitHook = func() {
		seams++
		end() // the input ends unseen: after the look, before the wait
	}
	defer func() { idleWaitHook = nil }()

	done := make(chan error, 1)
	go func() { done <- r.ed.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Close slept past the input's end: the wake made between its look and its wait was lost")
	}
	if seams == 0 {
		t.Fatal("Close's look was never refused: the seam was not reached (the test proves nothing)")
	}
	if !r.ed.isClosed() {
		t.Error("not closed")
	}
}

// TestIdleWaitSaveAllWaitsWithoutPolling: while input is held, the wait
// looks once per move of the gate, not per tick: SaveAll held 300 ms by
// one input looks a handful of times (the spin it replaces looked ~300).
func TestIdleWaitSaveAllWaitsWithoutPolling(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.open("a.go", Lines{})
	end := r105Input(t, r)
	waits := 0
	idleWaitHook = func() { waits++ }
	defer func() { idleWaitHook = nil }()
	timer := time.AfterFunc(300*time.Millisecond, end)
	defer timer.Stop()
	if err := r.ed.inputEnded(); err != nil {
		t.Fatalf("waiting for input: %v", err)
	}
	if waits == 0 || waits > 5 {
		t.Errorf("waited %d times for one input to end: want 1 to a few (a wait per gate move)", waits)
	}
}
