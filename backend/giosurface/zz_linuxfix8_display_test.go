//go:build linux && !android && giosurface_xtest

package giosurface

// Linux fix 8 (2026-11-20): a key aimed at the view is never left unread.
// Helpers: zz_linuxreview1. Run in the guest:
//
//	testrig/vm/embed.sh -c nowm,wm,wayland 'go test -tags "nowayland giosurface_xtest" -count=1 -run ZZLinuxFix8 -v ./backend/giosurface'

import (
	"sync/atomic"
	"testing"
	"time"
)

// The flake of TestZZLinuxReview2SixtyFifthViewHasNoKeyHook ("HostKey saw 0
// keys of 1", editor unchanged): the key was in Gio's socket and nobody read
// it. The package calls Xlib on Gio's display from postMain's thread (the
// key selection, take and blur); with XCB's Xlib, XFlush also reads what is
// waiting on the socket into the display's queue (_XFlush ends with
// _XEventsQueued(QueuedAfterReading)). Gio, asleep in poll on that socket,
// then sees nothing to read and sleeps on with the key in its queue until
// something else wakes it. Here the key selection is asked from postMain
// over and over while keys are typed: every key reaches HostKey promptly.
func TestZZLinuxFix8KeyNotStrandedByAnotherThread(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	a := zNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a)
	a.Focus()
	if !zWait(3*time.Second, func() bool { return ztFocus() == a.win() }) {
		t.Fatalf("Focus: X focus %s", zName(ztFocus(), host, a))
	}
	a.setTake(func(KeyPress) bool { return true }) // the editor's text stays as it is
	n := a.native.(*linuxView)
	var stop atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for !stop.Load() {
			ran := make(chan struct{})
			postMain(func() { n.gioKeys(true); close(ran) })
			<-ran
		}
	}()
	defer func() { stop.Store(true); <-done }()
	const keys = 300
	for i := range keys {
		zTap(zKeyA)
		if !zWait(time.Second, func() bool { return len(a.seen()) == i+1 }) {
			t.Fatalf("key %d of %d: HostKey saw %d keys within 1 s (the key sat unread in Gio's queue)", i+1, keys, len(a.seen()))
		}
	}
}
