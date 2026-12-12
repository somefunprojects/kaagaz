//go:build linux && !android && giosurface_xtest

package giosurface

// Linux fix 9 (2026-11-21): no call uses Gio's display after Gio closed it.
// Helpers: zz_linuxreview1, zz_linuxreview3. Run in the guest:
//
//	testrig/vm/embed.sh -c nowm,wm,wayland 'go test -tags "nowayland giosurface_xtest" -count=1 -run ZZLinuxFix9 -v ./backend/giosurface'

import (
	"sync/atomic"
	"testing"
	"time"
)

// Gio v0.10.3 closes its display (destroy, XCloseDisplay) before the view
// reads the invalid ViewEvent that says so (shutdown queues it first, the
// app reads it after). Until then the view is alive to the host: a Blur or
// Focus, or the package's own key selection and close request from
// postMain, ran Xlib on the freed Display* the view had remembered. Here
// the view's goroutine is stopped as it reads that event (testInvalidView),
// which is the widest such window: every call made then does nothing on
// Gio's display, and the process survives.
func TestZZLinuxFix9NoCallOnClosedGioDisplay(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	a := zNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a)
	a.Focus()
	if !zWait(3*time.Second, func() bool { return ztFocus() == a.win() }) {
		t.Fatalf("Focus: X focus %s", zName(ztFocus(), host, a))
	}
	n := a.native.(*linuxView)
	main := func(f func()) {
		ran := make(chan struct{})
		postMain(func() { f(); close(ran) })
		<-ran
	}
	var before bool
	main(func() { before = n.gioKeys(true) })
	if !before {
		t.Fatal("the key selection did nothing while Gio's display was open")
	}

	type after struct{ keysOn, keysOff, closed bool }
	got := make(chan after, 1)
	var calls atomic.Int32
	hook := func(m *linuxView) {
		if m != n {
			return
		}
		calls.Add(1)
		time.Sleep(50 * time.Millisecond) // the invalid event delivered late
		a.Blur()                          // the host's acts, while the view lives
		a.Focus()
		a.Blur()
		var r after
		main(func() {
			r.keysOn = n.gioKeys(true)
			r.keysOff = n.gioKeys(false)
			r.closed = n.closeGio()
		})
		got <- r
	}
	testInvalidView.Store(&hook)
	defer testInvalidView.Store(nil)

	z3Delete(a.win()) // Gio closes its window, and its display, by itself
	var r after
	select {
	case r = <-got:
	case <-time.After(10 * time.Second):
		t.Fatalf("Gio never reported its window gone (hook ran %d times)", calls.Load())
	}
	if r.keysOn || r.keysOff || r.closed {
		t.Errorf("after Gio's XCloseDisplay: key selection on %v, off %v, close request %v; want all not done", r.keysOn, r.keysOff, r.closed)
	}
	select {
	case <-a.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the view did not end after Gio closed its window")
	}
}

// The same window without the hook, as the race it is: postMain asks the
// key selection over and over while Gio closes its window by itself. A call
// either runs before Gio's XCloseDisplay (which waits for it) or finds the
// display gone; none touches freed memory (a crash or an X error here).
func TestZZLinuxFix9KeysRaceGioClose(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	for i := range 10 {
		a := zNew(t, host, 100, 50, 400, 300)
		n := a.native.(*linuxView)
		var stop atomic.Bool
		done := make(chan struct{})
		go func() {
			defer close(done)
			for !stop.Load() {
				ran := make(chan struct{})
				postMain(func() { n.gioKeys(true); n.gioKeys(false); close(ran) })
				<-ran
			}
		}()
		time.Sleep(10 * time.Millisecond)
		z3Delete(a.win())
		select {
		case <-a.Done():
		case <-time.After(5 * time.Second):
			stop.Store(true)
			<-done
			t.Fatalf("view %d did not end after Gio closed its window", i)
		}
		stop.Store(true)
		<-done
		ran := make(chan bool)
		postMain(func() { ran <- n.gioKeys(true) })
		if <-ran {
			t.Fatalf("view %d: the key selection ran on Gio's display after the view ended", i)
		}
	}
}
