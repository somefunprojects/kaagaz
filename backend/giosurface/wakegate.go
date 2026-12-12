package giosurface

import (
	"sync"
	"sync/atomic"
)

// wakeGate is the one way our goroutines call a Gio window's Invalidate.
//
// Gio v0.10.3 on macOS: Window.Invalidate, from a goroutine, leaves a
// wakeup queued on the main thread (eventLoop.Invalidate: an item in its
// invalidates channel and a gio_runOnMain block). When that wakeup runs
// after Gio has delivered the window's DestroyEvent, Gio queues a
// wakeupEvent and its FlushEvents waits on the main thread for a loop that
// has already returned (os.go deliverEvent): the host's main thread hangs
// for good (guest display runs 2 and 6 of 10, 2026-11-26: TestViewDisplay
// waiting in dthControl, the main thread in deliverEvent under
// gio_runFunc or gio_onDestroy). The same holds for an invalidate Gio
// takes while it is delivering the DestroyEvent itself.
//
// So before the view's last reference is dropped (dtvLetGo), the main
// thread closes the gate: no Invalidate starts after it, and close waits
// for the ones already in Window.Invalidate. Their wakeups are then queued
// ahead of the block that drops the view, and run while the loop still
// reads.
//
// Why the main thread may wait here (R101: no call out under a lock, and
// no wait for anything that waits for the waiter). g.mu is held only to
// count; never while f runs. close waits only for calls already in f, and
// f is Window.Invalidate, which in Gio v0.10.3 never waits for the main
// thread: it takes invMu (which the main thread holds only inside
// nextEvent, never while it waits), makes a non-blocking select
// (eventLoop.Invalidate), and dispatch_async's the wakeup (gio_runOnMain).
// TestWakeGateLockNotHeldInCall and TestWakeGateCloseNeedsNoMainThread
// show the gate's half; TestWakeGateGioVersionPinned stops a Gio upgrade
// until someone has read Gio's half again.
type wakeGate struct {
	mu     sync.Mutex
	idle   sync.Cond
	closed bool
	n      int          // calls in f now
	calls  atomic.Int64 // calls made, ever (tests read it)
}

func newWakeGate() *wakeGate {
	g := &wakeGate{}
	g.idle.L = &g.mu
	return g
}

// do calls f unless the gate is closed, and reports whether it did.
func (g *wakeGate) do(f func()) bool {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return false
	}
	g.n++
	g.mu.Unlock()
	g.calls.Add(1)
	defer func() {
		g.mu.Lock()
		g.n--
		if g.n == 0 {
			g.idle.Broadcast()
		}
		g.mu.Unlock()
	}()
	f()
	return true
}

// close stops later calls and returns once no call is in f. More than once
// is fine.
func (g *wakeGate) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = true
	for g.n > 0 {
		g.idle.Wait()
	}
}

// wakeGates: each live embedded view's gate, by view id, for the platform
// to close before it lets Gio destroy the view (quiesceView).
var wakeGates sync.Map // uint64 -> *wakeGate

// quiesceView closes the gate of view id, if it has one. Main thread on
// macOS (dtvGoQuiesce); any goroutine.
func quiesceView(id uint64) {
	if g, ok := wakeGates.Load(id); ok {
		g.(*wakeGate).close()
	}
}
