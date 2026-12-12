//go:build linux && !android && giosurface_xtest

package giosurface

// Fixes to review 1 of the X11 view, the case it left unpinned (helpers in
// zz_linuxreview1_display_test.go; run the same way, -run ZZLinuxReview1).

import (
	"testing"
	"time"
)

// No window manager. A focused view's host window is destroyed: the X focus
// reverts to the root (the view's RevertToParent, its parent gone). A view in
// a new host window must still take the keyboard on a click: no other
// application has it.
func TestZZLinuxReview1FixFocusOnRootClickFocuses(t *testing.T) {
	zNeedDisplay(t)
	if ztHasWM() {
		t.Skip("run without a window manager: a window manager gives the focus out itself")
	}
	host := zHost(t, 40, 40)
	a := zNew(t, host, 100, 50, 400, 300)
	a.Focus()
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() }) {
		t.Fatalf("Focus: X focus %s", zName(ztFocus(), host, a))
	}
	ztDestroy(host)
	<-a.Done()
	if f := ztFocus(); f != ztRoot() {
		t.Logf("after the host was destroyed X focus is %#x, not the root (%#x)", f, ztRoot())
	}
	host2 := ztWindow(40, 40, 800, 500)
	defer ztDestroy(host2)
	zWait(5*time.Second, func() bool { return ztViewable(host2) })
	b := zNew(t, host2, 100, 50, 400, 300)
	defer zClose(t, b)
	ztClick(host2, 300, 200)
	if !zWait(2*time.Second, func() bool { return ztFocus() == b.win() && b.Focused() }) {
		t.Errorf("X focus on the root, click into the view: X focus %s, Focused %v (want the view)", zName(ztFocus(), host2, b), b.Focused())
	}
}
