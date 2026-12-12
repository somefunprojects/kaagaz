package giosurface

// The wake gate's promises without a display (wakegate.go): wakes before
// the close all pass, wakes after it are no-ops (no panic), the close
// waits for nothing but calls in flight, timed wakes go through the gate.

import (
	"os"
	"regexp"
	"sync"
	"testing"
	"time"

	"gioui.org/app"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

// A wake asked while the gate is open is made: none is lost while the view
// lives. Close is fine more than once and from many goroutines at once.
func TestWakeGateOpenPassesEveryWake(t *testing.T) {
	g := newWakeGate()
	n := 0
	for range 100 {
		if !g.do(func() { n++ }) {
			t.Fatal("an open gate refused a wake")
		}
	}
	if n != 100 || g.calls.Load() != 100 {
		t.Fatalf("an open gate made %d of 100 wakes (calls %d)", n, g.calls.Load())
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); g.close() }()
	}
	wg.Wait()
	g.close()
	if g.do(func() { t.Fatal("a wake ran after close") }) {
		t.Fatal("do reported a wake after close")
	}
}

// R101: the gate's lock is never held while the wake runs: a second wake
// starts, and a close starts (and waits), while the first is still inside.
func TestWakeGateLockNotHeldInCall(t *testing.T) {
	loadbudget.Watch(t) // the "not yet returned" wait below is a budget (scripts/check.serial)
	g := newWakeGate()
	inside := make(chan struct{})
	release := make(chan struct{})
	go g.do(func() { close(inside); <-release })
	<-inside
	second := make(chan struct{})
	go g.do(func() { close(second) })
	select {
	case <-second:
	case <-time.After(5 * time.Second):
		t.Fatal("a second wake waited for the first: the gate's lock is held during the call")
	}
	closed := make(chan struct{})
	go func() { g.close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("close returned while a wake was still inside")
	case <-time.After(loadbudget.Budget(50 * time.Millisecond)):
	}
	if g.do(func() { t.Error("a wake started after close began") }) {
		t.Fatal("do went through after close began")
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("close never returned after the last wake left")
	}
}

// The close waits for calls in flight only, never for the main queue: in
// the model of Gio's loop, with wakes racing and nobody running the main
// queue, close returns; the queue is run only after.
func TestWakeGateCloseNeedsNoMainThread(t *testing.T) {
	m := newGioModel()
	close(m.hold)
	m.inside = make(chan struct{}, 1<<20)
	g := newWakeGate()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				g.do(m.invalidate)
			}
		}()
	}
	time.Sleep(time.Millisecond)
	closed := make(chan struct{})
	go func() { g.close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("close waited with the main queue not running")
	}
	close(stop)
	wg.Wait()
	m.post(func() { m.destroyed.Store(true) })
	m.runMain()
	if m.hung.Load() {
		t.Fatal("a wakeup ran after the DestroyEvent")
	}
}

// Timed wakes go through the gate, inside a frame too (never Gio's
// InvalidateCmd with At, whose timer goroutine calls Invalidate outside
// it); one that falls due after the gate closed is a no-op, no panic.
func TestWakeGateTimedWakes(t *testing.T) {
	g := newWakeGate()
	s := &surface{w: new(app.Window), inval: g}
	s.InvalidateAt(time.Now().Add(2 * time.Millisecond))
	s.inFrame = true // in a frame: still our timer (no gtx is needed)
	s.InvalidateAt(time.Now().Add(3 * time.Millisecond))
	s.inFrame = false
	if !waitForNoDisplay(2*time.Second, func() bool { return g.calls.Load() == 2 }) {
		t.Fatalf("timed wakes made %d of 2 through the gate", g.calls.Load())
	}
	s.InvalidateAt(time.Now().Add(20 * time.Millisecond)) // asked before the close, due after it
	g.close()
	time.Sleep(60 * time.Millisecond)
	if c := g.calls.Load(); c != 2 {
		t.Fatalf("a timed wake due after the close ran: %d calls", c)
	}
	s.invalidate() // a wake after the close: a no-op
	if c := g.calls.Load(); c != 2 {
		t.Fatalf("a wake after the close ran: %d calls", c)
	}
}

func waitForNoDisplay(d time.Duration, cond func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if cond() {
			return true
		}
	}
	return cond()
}

// The gate's close waits for calls inside Gio's Window.Invalidate, from the
// main thread; that is safe only because in Gio v0.10.3 Invalidate never
// waits for the main thread (wakegate.go). A Gio upgrade must read
// app/window.go Invalidate, app/os.go eventLoop.Invalidate and
// app/os_darwin.go runOnMain/wakeup again, then move this pin.
func TestWakeGateGioVersionPinned(t *testing.T) {
	b, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^\s*gioui\.org (v\S+)`).FindSubmatch(b)
	if m == nil {
		t.Fatal("go.mod names no gioui.org version")
	}
	if got := string(m[1]); got != "v0.10.3" {
		t.Fatalf("Gio is %s: re-check that Window.Invalidate never waits for the main thread (wakegate.go), and that a wakeup run after DestroyEvent still needs the gate, then change this pin", got)
	}
}
