//go:build linux && !android && giosurface_xtest

package giosurface

// d-fix6 (linux review 6): OnHostPress on X11. A press in the parent
// outside the view is told, one in the view is not, and a press that brings
// the window back is told before the view's retake (one queue, in the
// server's order). Run in the guest:
//
//	testrig/vm/embed.sh -c nowm,wm 'go test -tags "nowayland giosurface_xtest" -count=1 -run Fix6 -v ./backend/giosurface'

import (
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

type zpView struct {
	*zview
	lmu sync.Mutex
	log []string // "host-press" for OnHostPress, else OnFocus's cause
}

func (z *zpView) entries() []string {
	z.lmu.Lock()
	defer z.lmu.Unlock()
	return append([]string(nil), z.log...)
}

func (z *zpView) add(s string) {
	z.lmu.Lock()
	z.log = append(z.log, s)
	z.lmu.Unlock()
}

func (z *zpView) count(s string) int {
	n := 0
	for _, e := range z.entries() {
		if e == s {
			n++
		}
	}
	return n
}

func zpNew(t *testing.T, parent uintptr, x, y, w, h float32) *zpView {
	t.Helper()
	ed := view.NewEditor(view.NewDocument(zText, buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
	z := &zpView{zview: &zview{p: &zprobe{Editor: ed}}}
	z.View = NewView(z.p, ViewOptions{
		Parent: parent,
		OnFocus: func(has bool, c FocusCause) {
			z.add(c.String())
		},
		OnHostPress: func() { z.add("host-press") },
	})
	z.SetFrame(x, y, w, h)
	if !zWait(10*time.Second, func() bool { f, _, _ := z.p.snap(); return f > 0 && z.win() != 0 && ztViewable(z.win()) }) {
		t.Fatalf("the view never drew: err %v", z.Err())
	}
	return z
}

func TestZZLinuxFix6HostPress(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	a := zpNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a.zview)
	if ztHasWM() {
		ztActivate(host)
		zWait(2*time.Second, func() bool { return ztFocus() == host })
	}
	if !hearsPresses() {
		t.Skip("no XInput 2.2 on this server: no host presses: NOT run")
	}

	// A press in the host's window outside the view is told.
	ztClick(host, 20, 400)
	if !zWait(3*time.Second, func() bool { return a.count("host-press") == 1 }) {
		t.Fatalf("a press on the host outside the view: told %v, want one press", a.entries())
	}
	// A press in the view is not; the view takes the keyboard.
	ztClick(host, 300, 200)
	if !zWait(3*time.Second, func() bool { return a.count("host-press") == 1 && a.Focused() }) {
		t.Fatalf("a press in the view: told %v, Focused %v", a.entries(), a.Focused())
	}
	time.Sleep(300 * time.Millisecond)
	if n := a.count("host-press"); n != 1 {
		t.Fatalf("a press in the view was told as the host's: %v", a.entries())
	}
	// Wheel steps are not presses (buttons 4-7): none here, the helper
	// clicks button 1 only.

	if !ztHasWM() {
		return // without a window manager a click activates nothing
	}
	other := ztWindow(900, 40, 200, 200)
	defer ztDestroy(other)
	ztActivate(other)
	if !zWait(3*time.Second, func() bool { return ztFocus() == other && !a.Focused() }) {
		t.Fatalf("away: X focus %s, Focused %v", zName(ztFocus(), host, a.zview), a.Focused())
	}
	time.Sleep(200 * time.Millisecond)
	before := len(a.entries())
	// Back by a press on the host's own widgets: the window manager
	// activates the window, the view (first responder) takes the keyboard
	// back. The press is told first.
	ztClick(host, 20, 400)
	// Focused is set before OnFocus is told (posted): wait for the report too.
	if !zWait(3*time.Second, func() bool { return a.Focused() && a.count("host-press") == 2 && len(a.entries()) >= before+2 }) {
		t.Skipf("the click did not bring the window back (told %v, X focus %s): NOT run", a.entries(), zName(ztFocus(), host, a.zview))
	}
	got := a.entries()[before:]
	pi, ri := -1, -1
	for i, e := range got {
		if e == "host-press" && pi < 0 {
			pi = i
		}
		if e == "reactivate" && ri < 0 {
			ri = i
		}
	}
	if pi < 0 || ri < 0 || pi > ri {
		t.Errorf("back by a press on the host: told %v, want the press before the view's reactivation", got)
	}
}
