//go:build darwin && !ios && giosurface_display

package giosurface

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

type cursorProbe struct {
	*dprobe
	inView bool
}

func (c *cursorProbe) Event(h port.Host, e port.Event) {
	c.dprobe.Event(h, e)
	if pe, ok := e.(port.PointerEvent); ok {
		switch pe.Kind {
		case port.PointerMove:
			c.inView = true
			h.SetCursor(port.CursorText)
		case port.PointerLeave:
			c.inView = false
			h.SetCursor(port.CursorDefault)
		}
	}
}

func (c *cursorProbe) Frame(h port.Host, f port.FrameInfo, cv port.Canvas, s port.Shaper) {
	c.dprobe.Frame(h, f, cv, s)
	if c.inView {
		h.SetCursor(port.CursorText)
	} else {
		h.SetCursor(port.CursorDefault)
	}
}

// TestZZHydroMovesDisplayRecursion checks that if a host contentView forwards
// unhandled mouseMoved: events to firstResponder (standard AppKit responder
// forwarding), dtvPassMoveOut does not infinitely recurse back into contentView.
func TestZZHydroMovesDisplayRecursion(t *testing.T) {
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): NOT run")
	}
	const sec = time.Second
	var win uintptr
	onMainWait(func() {
		hydroResetProbes()
		win = hydroWindowForwardingHost(900, 600)
	})
	defer onMainWait(func() { dthWindowClose(win) })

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

	onMainWait(func() {
		hydroResetProbes()
		dthMouse(win, 0, 50, 300)
	})
	var maxDepth, moves int
	onMainWait(func() {
		maxDepth = hydroMaxDepth()
		moves, _, _, _ = dthHostMoves(win)
	})
	if maxDepth > 1 {
		t.Errorf("contentView forwarding mouseMoved: to firstResponder recursed into contentView %d times (infinite recursion without test depth cap); host moves=%d", maxDepth, moves)
	}
}

// TestZZHydroMovesDisplayTrackingAreaDoubleDelivery checks whether a host
// contentView that uses an NSTrackingArea with NSTrackingMouseMoved receives
// a move outside the embedded GioView twice (once from AppKit's tracking area,
// once from dtvPassMoveOut).
func TestZZHydroMovesDisplayTrackingAreaDoubleDelivery(t *testing.T) {
	t.Skip("front's word 2026-12-12: restated as TestDisplayHostAreaHearsEachMoveOnce: AppKit drops a move for a tracking area dispatched before the area's mouseEntered:; in the guest's first run after a boot the pointer warps in from outside and the move posted at 100 ms beat the enter (shown 2026-12-12, t3/guest-trackarea-live)")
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

	onMainWait(func() { hydroAddHostMoveTracking(win) })
	time.Sleep(100 * time.Millisecond)

	var m0 int
	onMainWait(func() { m0, _, _, _ = dthHostMoves(win) })
	onMainWait(func() { hydroPostMove(win, 50, 300) })
	time.Sleep(150 * time.Millisecond)
	var m1 int
	onMainWait(func() { m1, _, _, _ = dthHostMoves(win) })
	if got := m1 - m0; got != 1 {
		t.Errorf("host contentView with NSTrackingMouseMoved got %d mouseMoved: calls for 1 move over host (want 1)", got)
	}
}

// TestZZHydroMovesDisplayCursorClobberedOnExit checks whether moving the
// pointer out of an editor (where cursor is I-beam) onto a host region
// (which sets pointingHandCursor in its mouseMoved:) gets overwritten back
// to arrowCursor when Gio's async frame processes the out-of-bounds move.
func TestZZHydroMovesDisplayCursorClobberedOnExit(t *testing.T) {
	t.Skip("manager ruling 2026-11-26: stand-in host has no cursorUpdate: area; real host (GLFW) does; covered by TestViewMovesOutHostCursor")
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): NOT run")
	}
	const sec = time.Second
	var win uintptr
	onMainWait(func() { win = dthWindowNew(900, 600) })
	defer onMainWait(func() { dthWindowClose(win) })

	host := &hostSide{focus: map[string][]bool{}}
	pa := &cursorProbe{dprobe: newProbe("A")}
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

	// Move over text inside A so Gio sets IBeamCursor.
	onMainWait(func() { dthMouse(win, 0, 300, 100) })
	if !waitFor(2*sec, func() bool {
		var ib bool
		onMainWait(func() { ib = hydroCursorIsIBeam() })
		return ib
	}) {
		t.Fatalf("cursor inside editor text did not become IBeamCursor")
	}

	// Move out of A over the host, and suppose the host sets pointingHandCursor
	// synchronously during its mouseMoved: handling.
	onMainWait(func() {
		dthMouse(win, 0, 50, 300)
		hydroSetPointingCursor()
	})
	time.Sleep(250 * time.Millisecond)
	var stillPointing bool
	onMainWait(func() { stillPointing = hydroCursorIsPointing() })
	if !stillPointing {
		t.Errorf("after moving out of editor onto host and host setting pointingHandCursor, Gio's async frame overwrote NSCursor")
	}
}
