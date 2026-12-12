//go:build linux && !android && giosurface_xtest

package giosurface

// R46: the X11 view reports why it took the keyboard (OnFocus's cause).
// Helpers in zz_linuxreview1_display_test.go and zz_linuxreview2; run in
// the guest:
//
//	testrig/vm/embed.sh -c nowm,wm 'go test -tags "nowayland giosurface_xtest" -count=1 -run Fix -v ./backend/giosurface'

import (
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

type zcView struct {
	*zview
	cmu    sync.Mutex
	causes []FocusCause // gains only
}

func (z *zcView) gains() []FocusCause {
	z.cmu.Lock()
	defer z.cmu.Unlock()
	return append([]FocusCause(nil), z.causes...)
}

func zcNew(t *testing.T, parent uintptr, x, y, w, h float32) *zcView {
	t.Helper()
	ed := view.NewEditor(view.NewDocument(zText, buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
	z := &zcView{zview: &zview{p: &zprobe{Editor: ed}}}
	z.View = NewView(z.p, ViewOptions{
		Parent: parent,
		OnFocus: func(has bool, c FocusCause) {
			if has {
				z.cmu.Lock()
				z.causes = append(z.causes, c)
				z.cmu.Unlock()
			} else if c != FocusLost {
				t.Errorf("a loss reported with cause %v", c)
			}
		},
	})
	z.SetFrame(x, y, w, h)
	if !zWait(10*time.Second, func() bool { f, _, _ := z.p.snap(); return f > 0 && z.win() != 0 && ztViewable(z.win()) }) {
		t.Fatalf("the view never drew: err %v", z.Err())
	}
	return z
}

// zcGain waits for the view to have the keyboard with a new gain reported
// after n, and returns its cause.
func (z *zcView) gain(t *testing.T, n int, what string, host uintptr) FocusCause {
	t.Helper()
	if !zWait(3*time.Second, func() bool { return z.Focused() && ztFocus() == z.win() && len(z.gains()) > n }) {
		t.Fatalf("%s: X focus %s, Focused %v, gains %v", what, zName(ztFocus(), host, z.zview), z.Focused(), z.gains())
	}
	g := z.gains()
	return g[len(g)-1]
}

func TestZZLinuxFix5FocusCauses(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	a := zcNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a.zview)
	if ztHasWM() {
		ztActivate(host)
		zWait(2*time.Second, func() bool { return ztFocus() == host })
	}

	// A press in the view.
	ztClick(host, 300, 200)
	if c := a.gain(t, 0, "click into the view", host); c != FocusPress {
		t.Errorf("click into the view: cause %v, want press", c)
	}

	// Blur, then the host's Focus with its window active.
	a.Blur()
	zWait(2*time.Second, func() bool { return !a.Focused() })
	n := len(a.gains())
	a.Focus()
	if c := a.gain(t, n, "Focus", host); c != FocusHost {
		t.Errorf("Focus with the window active: cause %v, want host", c)
	}

	// Away to another window and back: the view takes the keyboard back.
	other := ztWindow(900, 40, 200, 200)
	defer ztDestroy(other)
	away := func() {
		if ztHasWM() {
			ztActivate(other)
		} else {
			ztSetFocus(other)
		}
		if !zWait(3*time.Second, func() bool { return ztFocus() == other && !a.Focused() }) {
			t.Fatalf("away: X focus %s, Focused %v", zName(ztFocus(), host, a.zview), a.Focused())
		}
	}
	back := func() {
		if ztHasWM() {
			ztActivate(host)
		} else {
			ztSetFocus(host)
		}
		if !zWait(3*time.Second, func() bool { f := ztFocus(); return f == host || f == a.win() }) {
			// sway does not activate an XWayland window on request.
			t.Skipf("the host window was not activated again (X focus %s): the rest NOT run", zName(ztFocus(), host, a.zview))
		}
	}
	away()
	n = len(a.gains())
	back()
	if c := a.gain(t, n, "back to the host window", host); c != FocusReactivate {
		t.Errorf("the window active again: cause %v, want reactivate", c)
	}

	// Focus asked while the window is inactive is applied when it comes
	// back: the activation moved the keyboard (R46: a reactivation).
	a.Blur()
	zWait(2*time.Second, func() bool { return !a.Focused() })
	away()
	a.Focus()
	time.Sleep(300 * time.Millisecond)
	if a.Focused() {
		t.Fatal("Focus in an inactive window: the view has the keyboard")
	}
	n = len(a.gains())
	back()
	if c := a.gain(t, n, "back after Focus while away", host); c != FocusReactivate {
		t.Errorf("Focus while away, then the window active: cause %v, want reactivate", c)
	}
}
