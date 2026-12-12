//go:build linux && !android && giosurface_xtest

package giosurface

// Linux review 8 (2026-11-20, d-rev8 at 7ec2dde): the cause of a host Focus
// with no window manager (dtx_active_unowned beside activeSeen). Helpers:
// zz_linuxreview1 and zz_linuxfix5. Run in the guest:
//
//	testrig/vm/embed.sh -c nowm,wm 'go test -tags "nowayland giosurface_xtest" -count=1 -run ZZLinuxReview8 -v ./backend/giosurface'

import (
	"testing"
	"time"
)

// MEDIUM (sessions without a window manager): the other half of review 7.
// 7ec2dde reads "nobody owns the keyboard" from the server when Focus asks,
// because the parent reaches that state with no FocusIn. It also LEAVES it
// with no FocusOut: when another window takes the focus from PointerRoot,
// the parent is sent nothing (only NotifyPointer events, skipped). And
// activeSeen starts true there (watch: dtx_watch_parent says active while
// nobody owns the keyboard). So with the focus on another client's window,
// activeSeen still says the parent is active, and the Focus a toolkit calls
// as its window comes back (handled before the FocusIn: review 6's order,
// forced here the same way) is told FocusHost, not FocusReactivate: the
// pane then lets the view's retake beat a press on a host widget. Review
// 6's test does not see it because it first clicks into the view, which
// sends the parent a FocusIn and so a FocusOut later.
func TestZZLinuxReview8FocusOnActivationAfterFocusLeftUnowned(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	a := zcNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a.zview)
	if ztHasWM() {
		t.Skip("with a window manager the focus leaves the host window by a FocusOut: not this case")
	}
	if f := ztFocus(); f == host || f == a.win() {
		t.Skipf("rig: the session did not start with the keyboard unowned (X focus %s): NOT run", zName(f, host, a.zview))
	}
	time.Sleep(200 * time.Millisecond) // watch's first answer is in
	// Another client's window takes the keyboard from nobody.
	other := ztWindow(900, 40, 200, 200)
	defer ztDestroy(other)
	zWait(3*time.Second, func() bool { return ztViewable(other) })
	ztSetFocus(other)
	if !zWait(3*time.Second, func() bool { return ztFocus() == other }) {
		t.Fatalf("rig: the other window did not get the keyboard (X focus %s)", zName(ztFocus(), host, a.zview))
	}
	time.Sleep(300 * time.Millisecond) // whatever the parent is sent has been handled
	n := len(a.gains())

	held, gate := make(chan struct{}), make(chan struct{})
	postMain(func() { close(held); <-gate })
	<-held
	a.Focus()        // the toolkit's Focus for this activation, ahead of the FocusIn
	ztSetFocus(host) // GLFW's glfwFocusWindow without a window manager
	back := zWait(3*time.Second, func() bool { return ztFocus() == host })
	close(gate)
	if !back {
		t.Skipf("the host window was not activated again (X focus %s): NOT run", zName(ztFocus(), host, a.zview))
	}
	if c := a.gain(t, n, "back to the host window", host); c != FocusReactivate {
		t.Errorf("the view took the keyboard as its window became active again (another client had it; no press, no host call that moved the keyboard by itself): cause %v, want reactivate", c)
	}
}
