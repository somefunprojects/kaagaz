package giosurface

import "testing"

// TestWakeNeverCallsGioOnCaller: wakeUp only signals the goroutine that
// invalidates (run); it never touches the Gio window on the caller's
// thread, where Window.Invalidate on the macOS main thread deadlocks. A
// nil window proves it: a call into it would panic.
func TestWakeNeverCallsGioOnCaller(t *testing.T) {
	s := &surface{wake: make(chan struct{}, 1)}
	s.wakeUp()
	s.wakeUp() // folds into the pending one; never blocks
	if !s.asked.Load() || len(s.wake) != 1 {
		t.Fatalf("asked %v, pending wakes %d; want true, 1", s.asked.Load(), len(s.wake))
	}
}
