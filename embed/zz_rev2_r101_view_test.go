package embed

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Reviewer 2, R101 round 1 (b02445ac).

// A view call that panics must not stop Close's work: the view's Close is
// made, and Done closes (at the latest after CloseWait), whoever's call
// panicked. Here the view's own Close panics on the caller that drains the
// queue, which is Close itself: callSurface raises the panic again inside
// close(), before finish and Done's waiter are started, so Done never
// closes and the StateDir and the Book are never let go.
func TestRev2R101PanickingViewCloseStillEndsDone(t *testing.T) {
	h := &host{t: t}
	m := &fakeMaker{}
	o := Options{Root: localRoot(t), StateDir: t.TempDir(), CloseWait: 200 * time.Millisecond, Deliver: h.deliver, OnEvent: h.onEvent}
	ed, err := newEditor(o, m.make)
	if err != nil {
		t.Fatal(err)
	}
	h.ed.Store(ed)
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	sf := m.last()
	defer sf.once.Do(func() { close(sf.quit) }) // the fake's loop, whatever happens
	hook := func(method string) {
		if method == "Close" {
			panic("rev2: the view's Close panics")
		}
	}
	sf.hook.Store(&hook)

	func() {
		defer func() { _ = recover() }() // a panic out of Close is R100's to end; Done is this test's
		closeOK(t, ed)
	}()
	select {
	case <-ed.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("Done did not close within 3s of Close (CloseWait 200ms) after the view's Close panicked: Close's work was never started")
	}
}

// Coalescing must not move a frame behind a later show. The host hides
// the view, moves it to a, shows it, then moves it to b, while another
// goroutine is making a view call. The queue was [hide, frame a, show];
// frame b deletes frame a and goes last: [hide, show, frame b]. The view
// is shown at the frame it had before it was hidden, which the host never
// asked for at that point (one frame drawn in the old place).
func TestRev2R101CoalescedFrameNotMovedPastShow(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), StateDir: t.TempDir()})
	sf := r.sf
	r.ed.SetFrame(1, 1, 1, 1) // the old place

	entered := make(chan struct{})
	release := make(chan struct{})
	var blocked atomic.Bool
	var mu sync.Mutex
	var hides int
	var atShow [4]float32
	shown := false
	hook := func(method string) {
		switch method {
		case "Blur":
			if blocked.CompareAndSwap(false, true) {
				close(entered)
				select {
				case <-release:
				case <-time.After(5 * time.Second):
				}
			}
		case "SetHidden":
			sf.mu.Lock()
			fr := sf.frame
			sf.mu.Unlock()
			mu.Lock()
			hides++
			if hides == 2 { // the show (the hook runs before the call's effect)
				atShow, shown = fr, true
			}
			mu.Unlock()
		}
	}
	sf.hook.Store(&hook)
	defer sf.hook.Store(nil)

	done := make(chan struct{})
	go func() { defer close(done); r.ed.Blur() }() // makes the queue's calls
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Blur never reached the view")
	}
	r.ed.SetHidden(true)
	r.ed.SetFrame(2, 2, 2, 2) // a
	r.ed.SetHidden(false)
	r.ed.SetFrame(3, 3, 3, 3) // b
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Blur did not return")
	}
	waitFor(t, "the view shown", func() bool { mu.Lock(); defer mu.Unlock(); return shown })
	waitFor(t, "the view at b", func() bool { sf.mu.Lock(); defer sf.mu.Unlock(); return sf.frame == [4]float32{3, 3, 3, 3} })
	mu.Lock()
	defer mu.Unlock()
	if atShow != [4]float32{2, 2, 2, 2} && atShow != [4]float32{3, 3, 3, 3} {
		t.Errorf("the view was shown at %v, the frame it had before it was hidden; the host had moved it to {2 2 2 2} before showing it (calls must keep their order: frame a came before the show)", atShow)
	}
}
