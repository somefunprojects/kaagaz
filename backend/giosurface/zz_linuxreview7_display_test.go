//go:build linux && !android && giosurface_xtest

package giosurface

// Linux review 7 (2026-11-20, d-rev7 at 038d2b6): OnHostPress from XInput
// raw presses, and the cause of a host Focus read from activeSeen. Probed
// and sound in nowm and wm (not kept as tests): the wheel (4-7) is not
// told, buttons 2 and 3 are, a press on another client's window lying over
// the host or on the root is not, a press where a hidden view was is.
// FAILS at 038d2b6 (nowm only):
//
//	testrig/vm/embed.sh -c nowm,wm 'go test -tags "nowayland giosurface_xtest" -count=1 -run Review7 -v ./backend/giosurface'

import (
	"testing"
	"time"
)

func z7Rig(t *testing.T) (host uintptr, a *zpView) {
	t.Helper()
	zNeedDisplay(t)
	host = zHost(t, 40, 40)
	a = zpNew(t, host, 100, 50, 400, 300)
	if ztHasWM() {
		ztActivate(host)
		zWait(2*time.Second, func() bool { return ztFocus() == host })
	}
	if !hearsPresses() {
		t.Skip("no XInput 2.2 on this server: NOT run")
	}
	return
}

// MEDIUM (sessions without a window manager). activeSeen is "the host
// connection read the parent's FocusIn". Without a window manager the
// parent is active when nobody has the focus to itself (PointerRoot, the
// root: dtx_parent_active), and it gets there with no FocusIn the loop
// keeps (NotifyPointer is skipped; a revert to the root sends the parent
// nothing). So once any other window has had the focus and let it go (a
// second window of the host's, opened and closed), activeSeen stays false
// for good, and every host Focus that takes the keyboard at once is
// reported FocusReactivate. With the pane that is the row "reactivate
// loses to a host press": after a click on a host widget, Tab or a
// shortcut into the editor is given back (keys go nowhere).
func TestZZLinuxReview7HostFocusCauseAfterFocusCameBackWithoutFocusIn(t *testing.T) {
	host, a := z7Rig(t)
	defer ztDestroy(host)
	defer zClose(t, a.zview)
	if ztHasWM() {
		t.Skip("with a window manager the focus comes back by a FocusIn: not this case")
	}
	// The host Focus now is a host call.
	// Focused is set before OnFocus is told (posted): wait for the report too.
	n := len(a.entries())
	a.Focus()
	if !zWait(3*time.Second, func() bool { return a.Focused() && len(a.entries()) > n }) {
		t.Fatalf("rig: Focus did not take the keyboard: %v", a.entries())
	}
	if e := a.entries(); e[len(e)-1] != "host" {
		t.Fatalf("rig: first Focus told %v, want host", e)
	}
	a.Blur()
	zWait(3*time.Second, func() bool { return !a.Focused() })
	// Another window has the keyboard for a while, then lets it go.
	other := ztWindow(900, 40, 200, 200)
	zWait(3*time.Second, func() bool { return ztViewable(other) })
	ztSetFocus(other)
	time.Sleep(300 * time.Millisecond)
	ztDestroy(other) // RevertToPointerRoot: nobody has it, as before
	time.Sleep(300 * time.Millisecond)
	ztPointer(host, 20, 400)
	time.Sleep(200 * time.Millisecond)
	before := len(a.entries())
	a.Focus()
	if !zWait(3*time.Second, func() bool { return a.Focused() && len(a.entries()) > before }) {
		t.Fatalf("Focus after the other window went did not take the keyboard: %v (X focus %s)", a.entries(), zName(ztFocus(), host, a.zview))
	}
	got := a.entries()[before:]
	if len(got) == 0 || got[len(got)-1] != "host" {
		t.Errorf("a host Focus that took the keyboard at once, in an active window, was told %v, want host", got)
	}
}
