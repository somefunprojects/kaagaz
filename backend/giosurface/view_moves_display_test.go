//go:build darwin && !ios && giosurface_display

package giosurface

// While an embedded view is the window's first responder, AppKit sends it
// every mouseMoved:. A move outside it must reach the host's content view
// too (the host routes its wheel and hover by it), and nothing else may:
// not a move inside it, over the other view, outside the window, nor a
// drag that began in it. Needs a display (a window and Gio's Metal view):
//
//	go test -tags giosurface_display -run TestViewMovesOut -v ./backend/giosurface

import (
	"fmt"
	"testing"
	"time"
)

func TestViewMovesOut(t *testing.T) {
	if !dthDisplayOK() || dthScreenLocked() {
		t.Skip("no usable display (asleep or locked): the moves test was NOT run")
	}
	check := func(name string, ok bool, detail string, args ...any) {
		t.Helper()
		tag := "PASS"
		if !ok {
			tag = "FAIL"
			t.Errorf("%s: %s", name, fmt.Sprintf(detail, args...))
		}
		fmt.Printf("%s %-34s %s\n", tag, name, fmt.Sprintf(detail, args...))
	}
	const sec = time.Second
	var win uintptr
	onMainWait(func() { win = dthWindowNew(900, 600) })
	defer onMainWait(func() { dthWindowClose(win) })

	host := &hostSide{focus: map[string][]bool{}}
	pa, pb := newProbe("A"), newProbe("B")
	a := NewView(pa, host.options("A", win))
	b := NewView(pb, host.options("B", win))
	defer a.Close()
	defer b.Close()
	a.SetFrame(100, 0, 400, 600)
	b.SetFrame(500, 0, 300, 600) // the host's own: x < 100 and x >= 800
	if !waitFor(5*sec, func() bool { return pa.snap().frames > 0 && pb.snap().frames > 0 }) {
		t.Fatalf("no frames: A err %v, B err %v", a.Err(), b.Err())
	}
	na := nativePtr(a)
	var installed bool
	onMainWait(func() { installed = dthMovesOutInstalled() })
	check("moves-out installed", installed, "GioView's mouseMoved: wrapped")

	a.Focus()
	var fr uintptr
	ok := waitFor(2*sec, func() bool { onMainWait(func() { fr = dthFirstResponder(win) }); return fr == na })
	check("A has the keyboard", ok, "first responder is A=%v", fr == na)

	type hm struct {
		moves, drags int
		x, y         float64
	}
	hostNow := func() (h hm) {
		onMainWait(func() { h.moves, h.drags, h.x, h.y = dthHostMoves(win) })
		return
	}
	send := func(kind int, x, y float64) {
		onMainWait(func() { dthMouse(win, kind, x, y) })
		time.Sleep(30 * time.Millisecond)
	}

	h0, p0 := hostNow(), pa.snap().pointers
	send(0, 50, 300)
	h1 := hostNow()
	waitFor(sec, func() bool { return pa.snap().pointers > p0 })
	check("move over the host", h1.moves == h0.moves+1 && h1.x == 50 && h1.y == 300,
		"host got %d mouseMoved: at (%.0f, %.0f) (want 1 at 50, 300); Gio saw it too: %v", h1.moves-h0.moves, h1.x, h1.y, pa.snap().pointers > p0)
	send(0, 850, 120)
	h2 := hostNow()
	check("move over the host, right", h2.moves == h1.moves+1 && h2.x == 850 && h2.y == 120, "host got %d at (%.0f, %.0f)", h2.moves-h1.moves, h2.x, h2.y)

	send(0, 300, 300)
	h3 := hostNow()
	check("move inside A stays in A", h3.moves == h2.moves, "host got %d", h3.moves-h2.moves)
	send(0, 600, 300)
	h4 := hostNow()
	check("move over B: not the host's", h4.moves == h3.moves, "host got %d", h4.moves-h3.moves)
	send(0, -30, 300)
	send(0, 300, 700)
	h5 := hostNow()
	check("move outside the window", h5.moves == h4.moves, "host got %d", h5.moves-h4.moves)

	// A selection drag that leaves A stays A's.
	send(1, 300, 300)
	p1 := pa.snap().pointers
	send(2, 200, 300)
	send(2, 50, 300)
	send(2, 850, 300)
	send(3, 850, 300)
	h6 := hostNow()
	waitFor(sec, func() bool { return pa.snap().pointers >= p1+3 })
	check("drag out of A stays in A", h6.moves == h5.moves && h6.drags == h5.drags && pa.snap().pointers >= p1+3,
		"host moves %d drags %d; A pointer events %d", h6.moves-h5.moves, h6.drags-h5.drags, pa.snap().pointers-p1)
	onMainWait(func() { fr = dthFirstResponder(win) })
	if fr == na {
		send(0, 50, 300)
		h7 := hostNow()
		check("move over the host after the drag", h7.moves == h6.moves+1, "host got %d", h7.moves-h6.moves)
	}

	// The host has the keyboard: AppKit sends it the move itself, once.
	onMainWait(func() { dthHostFocus(win) })
	waitFor(2*sec, func() bool { onMainWait(func() { fr = dthFirstResponder(win) }); return fr != na })
	h8 := hostNow()
	send(0, 60, 310)
	h9 := hostNow()
	check("host has the keyboard: once", h9.moves == h8.moves+1, "host got %d (want 1)", h9.moves-h8.moves)
	check("host calls on the main thread", host.offMain == 0, "%d off the main thread", host.offMain)
}
