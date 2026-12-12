package giosurface

import (
	"sync/atomic"
	"testing"
	"time"
)

// The clean exits of Main (quit.go) without a window: what is under test
// is who runs OnClose, how often, and that it does not run beside an event
// (R30: no display needed for that).

func TestCloserRunsOnCloseOnceWhoeverAsks(t *testing.T) {
	var n atomic.Int32
	c := newCloser(func() { time.Sleep(10 * time.Millisecond); n.Add(1) })
	done := make(chan struct{})
	for range 4 {
		go func() { c.run(); done <- struct{}{} }()
	}
	for range 4 {
		<-done
		if n.Load() != 1 {
			t.Fatalf("run returned with OnClose having run %d times", n.Load())
		}
	}
	newCloser(nil).run() // no OnClose: nothing to do, and no hang
}

// The application terminates while the window's goroutine is in the middle
// of an event: OnClose waits for that event, and no event is handled after
// it (eventMu stays taken; the process is ending).
func TestWillTerminateRunsOnCloseAfterTheEventInHand(t *testing.T) {
	var order []string
	c := newCloser(func() { order = append(order, "close") })
	mainCloser.Store(c)
	defer mainCloser.Store(nil)
	eventMu.Lock() // an event is being handled
	go func() {
		time.Sleep(30 * time.Millisecond)
		order = append(order, "event")
		eventMu.Unlock()
	}()
	willTerminate()
	if len(order) != 2 || order[0] != "event" || order[1] != "close" {
		t.Fatalf("order %v, want the event in hand, then OnClose", order)
	}
	if eventMu.TryLock() {
		t.Fatal("after the termination an event could still be handled")
	}
	eventMu.Unlock() // for the tests that follow
	willTerminate()  // a second notification: nothing more
	if len(order) != 2 {
		t.Fatalf("OnClose ran again: %v", order)
	}
	eventMu.Unlock()
}

func TestQuitWithoutAWindow(t *testing.T) {
	if Quit() {
		t.Fatal("Quit says a window was asked to close; Main is not running")
	}
}
