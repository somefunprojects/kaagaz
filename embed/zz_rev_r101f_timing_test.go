package embed

import (
	"sync/atomic"
	"testing"
	"time"
)

// Review of R101's queue-and-drain (callSurface), the timing model itself.
//
// The model: every view call is queued under e.mu; the first caller to
// arrive makes the queued calls with no lock held, and every caller that
// finds it at work returns at once. So the goroutine that happens to be
// draining owns every other caller's calls until the queue is empty.
// These tests inject the two interleavings where that ownership goes wrong.

// r101fOffLoop reports whether the caller is not the fake view's own
// goroutine (the hooks leave that goroutine alone, as the builder's do).
func r101fOffLoop(s *fakeSurface) bool { return goid() != s.loopG.Load() }

// TestZZRevR101fAViewCallThatPanicsStrandsTheViewsClose: Close's promise is
// that the view is closed and Close's work completes. With the queue, the
// view's Close is made by whoever is draining. If a call queued before it
// panics on that goroutine, callSurface puts the rest back "for the next
// caller" and lets the panic go: but Close has already returned to its
// caller, nothing is asked of a closed Editor again, and so there is no
// next caller. The view is never closed, finish waits on its Done for good
// (the StateDir and the Book are never let go), and Done is closed only by
// CloseWait's timer.
//
// Before R101 each caller made its own call: a panic in one caller's Blur
// could not take another caller's Close with it.
func TestZZRevR101fAViewCallThatPanicsStrandsTheViewsClose(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	inside, release := make(chan struct{}), make(chan struct{})
	var first, blown atomic.Bool
	hook := func(m string) {
		if !r101fOffLoop(r.sf) {
			return
		}
		switch {
		case m == "SetFrame" && first.CompareAndSwap(false, true):
			close(inside)
			<-release
		case m == "Blur" && blown.CompareAndSwap(false, true):
			panic("r101f: the view's Blur panicked")
		}
	}
	r.sf.hook.Store(&hook)
	t.Cleanup(func() { // whatever happened: end the fake's loop, so the rig's cleanup can finish
		r.sf.hook.Store(nil)
		r.sf.Close()
	})

	// One caller is inside the view (it is the drainer).
	framed := make(chan any, 1)
	go func() {
		defer func() { framed <- recover() }()
		r.ed.SetFrame(1, 2, 3, 4)
	}()
	<-inside

	// Meanwhile another asks for a Blur, then closes the Editor. Both
	// return at once: their calls are queued behind the drainer.
	asked := make(chan struct{})
	go func() {
		defer close(asked)
		r.ed.Blur()
		r.ed.CloseDiscard()
	}()
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("setup: Blur and Close did not return while another caller was inside the view")
	}

	close(release) // the drainer goes on: Blur panics on its goroutine
	select {
	case p := <-framed:
		if p == nil {
			t.Fatal("setup: the queued Blur did not panic on the draining goroutine")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("setup: the draining SetFrame did not return")
	}

	// Close was asked, and returned nil. The view must be closed.
	select {
	case <-r.sf.Done():
	case <-time.After(5 * time.Second):
		r.sf.mu.Lock()
		closes := r.sf.closes
		r.sf.mu.Unlock()
		t.Errorf("Close returned, but the view was never closed (surface.Close made %d times, its Done still open after 5 s): "+
			"a panic in a call queued before it left the view's Close in the queue with no caller to make it, so Close's work never ends (R101: nothing is lost from the queue; Close and Done complete)", closes)
	}
}

// TestZZRevR101fTheDrainingCallerIsHeldByOthersCalls: "a call never waits
// for another caller's" (callSurface) holds for every caller but the one
// draining. That one (the host's main thread, when its call came first)
// does not return while any other goroutine keeps asking: it makes all of
// their calls, on its own thread, for as long as they come. The queue has
// no bound either: callers are never slowed, however far behind the drain
// is.
//
// Here the main thread's Blur is inside the view while another goroutine
// places the view about once a millisecond (a host animating a split from
// a timer goroutine), each placement taking the view 3 ms. Blur's own call
// is over at once; Blur must return then. It returns only when the other
// goroutine stops.
//
// Before R101 the main thread waited for at most the calls already ahead
// of it on e.mu; a real view applies a call made off the main thread
// later, coalesced (giosurface.View.sync), where made on the main thread
// it runs AppKit there and then, once per call.
func TestZZRevR101fTheDrainingCallerIsHeldByOthersCalls(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	inside, release := make(chan struct{}), make(chan struct{})
	var first, slow atomic.Bool
	var made atomic.Int64
	slow.Store(true)
	hook := func(m string) {
		if !r101fOffLoop(r.sf) {
			return
		}
		switch {
		case m == "Blur" && first.CompareAndSwap(false, true):
			close(inside)
			<-release
		case m == "SetFrame":
			made.Add(1)
			if slow.Load() {
				time.Sleep(3 * time.Millisecond) // the view's work for one placement
			}
		}
	}
	r.sf.hook.Store(&hook)
	t.Cleanup(func() { r.sf.hook.Store(nil) })

	blurred := make(chan struct{})
	go func() { // the host's main thread
		defer close(blurred)
		r.ed.Blur()
	}()
	<-inside

	stop, stopped := make(chan struct{}), make(chan struct{})
	var asked atomic.Int64
	go func() { // another goroutine, placing the view all along
		defer close(stopped)
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-tick.C:
				r.ed.SetFrame(float32(i%200), 0, 300, 200)
				asked.Add(1)
			}
		}
	}()
	for asked.Load() < 20 { // some are queued behind Blur
		time.Sleep(time.Millisecond)
	}

	close(release) // Blur's own call is over
	const bound = 2 * time.Second
	select {
	case <-blurred:
	case <-time.After(bound):
		n, q := made.Load(), asked.Load()
		slow.Store(false)
		close(stop)
		<-stopped
		<-blurred
		t.Fatalf("Editor.Blur had not returned %v after its own view call ended: its goroutine was making another goroutine's calls (%d SetFrame made by it so far, %d asked, %d still queued and growing). "+
			"The caller that drains is held for as long as others keep asking, and the queue is unbounded (R101: no call waits for another caller's; the main thread must come back)", bound, n, q, q-n)
	}
	close(stop)
	<-stopped
}
