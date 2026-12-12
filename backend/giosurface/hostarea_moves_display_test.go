//go:build darwin && !ios && giosurface_display

package giosurface

// A host whose content view has its own tracking area for moves gets each
// move over its part of the window once: from AppKit's area, never a second
// time from the embedded view (dtvHostTracksMoves), and never not at all.
// AppKit gives an area moves only after the area's mouseEntered:, and a
// move dispatched before that enter is dropped for the area (seen in the
// macOS guest just after a boot, where the pointer starts outside the
// window and its enter comes late). So the test puts the pointer over the
// host's part, waits for that enter, and only then posts moves: every move
// it posts is counted. Restates TestZZHydroMovesDisplayTrackingAreaDoubleDelivery.

import (
	"testing"
	"time"
)

func TestDisplayHostAreaHearsEachMoveOnce(t *testing.T) {
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): NOT run")
	}
	const sec = time.Second
	var win uintptr
	onMainWait(func() { win = dthWindowNew(900, 600) })
	defer onMainWait(func() {
		hydroRemoveHostMoveTracking(win)
		dthWindowClose(win)
	})

	host := &hostSide{focus: map[string][]bool{}}
	pa := newProbe("A")
	a := NewView(pa, host.options("A", win))
	defer a.Close()
	a.SetFrame(100, 0, 400, 600)
	if !waitFor(5*sec, func() bool { return pa.snap().frames > 0 }) {
		t.Fatalf("no frames: A err %v", a.Err())
	}
	na := nativePtr(a)
	a.Focus()
	if !waitFor(2*sec, func() bool {
		var fr uintptr
		onMainWait(func() { fr = dthFirstResponder(win) })
		return fr == na
	}) {
		t.Fatalf("A did not become first responder")
	}

	moves := func() (n int) {
		onMainWait(func() { n, _, _, _ = dthHostMoves(win) })
		return n
	}
	enters := func() (e, x int) {
		onMainWait(func() { e, x = dthHostEnters(win) })
		return e, x
	}
	// still waits until the move count has not changed for 150 ms (an
	// absence, so a quiet stretch rather than a poll), at most 3 s.
	still := func() int {
		n, since := moves(), time.Now()
		for end := time.Now().Add(3 * sec); time.Now().Before(end); {
			time.Sleep(10 * time.Millisecond)
			if m := moves(); m != n {
				n, since = m, time.Now()
			} else if time.Since(since) >= 150*time.Millisecond {
				break
			}
		}
		return n
	}

	heard0 := moves()
	onMainWait(func() { hydroAddHostMoveTracking(win) })
	// Live is AppKit's enter for the area: pointer in over the host's part
	// (no move is posted), and if no enter comes, out and in again.
	entered := func() bool { e, _ := enters(); return e > 0 }
	for end := time.Now().Add(5 * sec); !entered() && time.Now().Before(end); {
		onMainWait(func() { dthWarp(win, 50, 300) })
		if waitFor(sec, entered) {
			break
		}
		_, x0 := enters()
		onMainWait(func() { dthWarp(win, -60, 300) }) // left of the window
		waitFor(500*time.Millisecond, func() bool { _, x := enters(); return x > x0 })
	}
	if !entered() {
		var key bool
		onMainWait(func() { key = dthIsKey(win) })
		t.Fatalf("the host's tracking area got no mouseEntered: in 5 s with the pointer over the host (window key %v)", key)
	}
	if n := still() - heard0; n != 0 {
		t.Fatalf("host heard %d mouseMoved: calls before any move was posted (want 0)", n)
	}

	// Every posted move is counted: each gives exactly 1, and in all the
	// host hears as many moves as were posted.
	const posted = 3
	for i := 1; i <= posted; i++ {
		before := moves()
		onMainWait(func() { hydroPostMove(win, 50, 300) })
		waitFor(2*sec, func() bool { return moves() > before })
		if got := still() - before; got != 1 {
			t.Errorf("move %d of %d over the host, its area entered: host contentView with NSTrackingMouseMoved got %d mouseMoved: calls (want 1)", i, posted, got)
		}
	}
	if heard := still() - heard0; heard != posted {
		t.Errorf("host heard %d mouseMoved: calls for %d moves posted (want %d)", heard, posted, posted)
	}
}
