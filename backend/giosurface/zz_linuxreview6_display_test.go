//go:build linux && !android && giosurface_xtest

package giosurface

// Linux review 6 (2026-11-20, d-rev6 at f40dd85): the causes of R46 on
// X11. Helpers: zz_linuxreview1/2 and zz_linuxfix5. Run in the guest:
//
//	testrig/vm/embed.sh -c nowm,wm 'go test -tags "nowayland giosurface_xtest" -count=1 -run ZZLinuxReview6 -v ./backend/giosurface'

import (
	"testing"
	"time"
)

// LOW (a narrow race on X11; the same question on macOS is decided by the
// order of two NSWindowDidBecomeKey observers, not tested: screen locked).
// "A Focus applied only as the window becomes active is a reactivation"
// (view.go FocusHost, README) holds only if the host connection's FocusIn
// (focusIn: take(FocusReactivate)) is handled before the Focus. The two
// come from different X connections. A toolkit host calls Focus because
// of that same activation: embed/fyne's FocusGained does (onPaneGained:
// actFocusView) when the window comes back with Fyne's focus on the pane.
// If that Focus is handled first, with the window already active and the
// view not yet given the X focus, take(FocusHost) notes host and the
// reactivation after it cannot replace the note: the view's retake is
// reported as a host call. embed/fyne lets a host call win over a press on
// a host widget and end Fyne's held press (R45), so the person who came
// back by clicking the terminal gets the editor and the terminal's Tapped
// never comes: linux review 3's failure, by timing (Fyne polls X at 60 Hz,
// which is what makes it rare). Here the order is forced: the package's
// goroutine is held while the window is activated, the Focus queued before
// the FocusIn can be.
func TestZZLinuxReview6FocusOnActivationReportedAsHost(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	a := zcNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a.zview)
	if ztHasWM() {
		ztActivate(host)
		zWait(2*time.Second, func() bool { return ztFocus() == host })
	}
	ztClick(host, 300, 200)
	if c := a.gain(t, 0, "click into the view", host); c != FocusPress {
		t.Fatalf("click into the view: cause %v, want press", c)
	}
	other := ztWindow(900, 40, 200, 200)
	defer ztDestroy(other)
	if ztHasWM() {
		ztActivate(other)
	} else {
		ztSetFocus(other)
	}
	if !zWait(3*time.Second, func() bool { return ztFocus() == other && !a.Focused() }) {
		t.Fatalf("away: X focus %s, Focused %v", zName(ztFocus(), host, a.zview), a.Focused())
	}
	time.Sleep(200 * time.Millisecond) // the host connection's FocusOut is handled
	n := len(a.gains())

	held, gate := make(chan struct{}), make(chan struct{})
	postMain(func() { close(held); <-gate })
	<-held
	a.Focus() // the toolkit's Focus for this activation, ahead of the FocusIn
	if ztHasWM() {
		ztActivate(host)
	} else {
		ztSetFocus(host)
	}
	back := zWait(3*time.Second, func() bool { return ztFocus() == host })
	close(gate)
	if !back {
		t.Skipf("the host window was not activated again (X focus %s): NOT run", zName(ztFocus(), host, a.zview))
	}
	if c := a.gain(t, n, "back to the host window", host); c != FocusReactivate {
		t.Errorf("the view, first responder, took the keyboard as its window became active (no press in it, no host call that moved the keyboard by itself): cause %v, want reactivate", c)
	}
}
