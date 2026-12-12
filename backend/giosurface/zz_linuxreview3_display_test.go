//go:build linux && !android && giosurface_xtest

package giosurface

// Review 3 of the X11 embedded view: the fixes to review 2 (commit 997d664).
// Helpers are those of reviews 1 and 2 and zz_linuxreview3_help_linux.go.
// Run inside the Linux guest, from the tree's root:
//
//	testrig/vm/embed.sh -c nowm,wm 'go test -tags "nowayland giosurface_xtest" -count=1 -run ZZLinuxReview3 -v ./backend/giosurface'
//
// The tests named ...Sound pass: they record what was checked and held. The
// others each show one finding and FAIL.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"gioui.org/app"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

func z3Child(t *testing.T, name string) (out string, err error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+name+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), "ZZ_LINUXREVIEW3_CHILD=1")
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// z3NeedFocusMoves: the tests move the X focus between top-levels from a
// connection of their own, as a window manager does. Sway's XWayland window
// manager puts it back, so there they show nothing.
func z3NeedFocusMoves(t *testing.T) {
	t.Helper()
	zNeedDisplay(t)
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		t.Skip("XWayland: the compositor undoes a focus set by another client; run with embed.sh -c nowm,wm")
	}
}

// z3Away: the first responder a has the keyboard; the focus goes to the
// host's window and at once on to another top-level (what the view sees: a
// FocusOut to its ancestor, which view_linux.c holds back from Gio; the
// view cannot take the keyboard back, so Gio must be told). Reports whether
// the view said it lost the keyboard within 2 s. (Tried again if the view
// took the keyboard from the other window meanwhile, a race that is
// TestZZLinuxReview3TakeStealsFromAnotherWindow's.)
func z3Away(a *zview, host, other uintptr) bool {
	for range 5 {
		z3Focus2(host, other)
		if zWait(2*time.Second, func() bool { return !a.Focused() }) {
			return true
		}
		if ztFocus() != a.win() {
			return false
		}
	}
	return false
}

// ---------------------------------------------------------------- findings

// MEDIUM. view_linux.c's table of embedded windows (lives) loses an entry
// only in dtx_forget, which only detach calls. A view that Gio ends by
// itself (the new ErrGioClosed and Gio-error ends: a GPU context lost, a
// GPU error at a frame; Gio then closes its own window with WM_DELETE_WINDOW,
// which is what this test sends) is finished without detach: its entry
// stays, with its window id, its parent and dpy NULL. X window ids are not
// unique over time: the next Gio connection gets the resource range the
// closed one had and makes its window with the same id. live_of and
// parent_of return the first entry with that id, the dead one, for the new
// view, and its own entry is never reached (and stays behind in its turn:
// dtx_forget removes the first match). For every later view of the process:
//   - keys HostKey takes go to the dead view's parent window (parent_of), so
//     the host's shortcuts typed in the editor are lost, and
//   - a FocusOut held back from Gio is never given to it (release: dpy is
//     NULL): the editor keeps its caret and Focused() stays true with the
//     keyboard in another window.
func TestZZLinuxReview3GioClosedViewPoisonsLaterViews(t *testing.T) {
	z3NeedFocusMoves(t)
	out, err := z3Child(t, "TestZZLinuxReview3ChildGioClosed")
	t.Log(zTail(out))
	switch {
	case strings.Contains(out, "ZZ3-NOREUSE"):
		t.Skip("the X server did not give the next view the same window id: NOT shown here")
	case err != nil || !strings.Contains(out, "ZZ3-CONTROL-OK"):
		t.Fatalf("the child did not get as far as the check: %v", err)
	case !strings.Contains(out, "ZZ3-KEYS-OK"):
		t.Errorf("a view made after Gio closed an earlier one by itself: the key HostKey took did not reach its own host window (it went to the dead view's parent)")
	}
	if !strings.Contains(out, "ZZ3-BLUR-OK") && !strings.Contains(out, "ZZ3-NOREUSE") {
		t.Errorf("a view made after Gio closed an earlier one by itself: the keyboard went to another window and the view still says Focused (the held FocusOut is never given to Gio)")
	}
}

func TestZZLinuxReview3ChildGioClosed(t *testing.T) {
	if os.Getenv("ZZ_LINUXREVIEW3_CHILD") == "" {
		t.Skip("run by TestZZLinuxReview3GioClosedViewPoisonsLaterViews")
	}
	zNeedDisplay(t)
	other := ztWindow(900, 60, 200, 200)
	host1 := zHost(t, 40, 60)
	a := zNew(t, host1, 100, 50, 400, 300)
	// Control: on a view of a clean process the held FocusOut is given.
	a.Focus()
	if !zWait(3*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Fatalf("control: Focus: X focus %s", zName(ztFocus(), host1, a))
	}
	if !z3Away(a, host1, other) {
		t.Fatalf("control: the view never said it lost the keyboard")
	}
	fmt.Println("ZZ3-CONTROL-OK")
	x1 := a.win()
	z3Delete(x1) // Gio closes its window by itself
	select {
	case <-a.Done():
		fmt.Println("ZZ3-ENDED", a.Err())
	case <-time.After(5 * time.Second):
		t.Fatalf("the view did not end on WM_DELETE_WINDOW")
	}
	time.Sleep(300 * time.Millisecond)

	host2 := zHost(t, 60, 120)
	b := zNew(t, host2, 100, 50, 400, 300)
	defer zClose(t, b)
	if b.win() != x1 {
		fmt.Printf("ZZ3-NOREUSE %#x then %#x\n", x1, b.win())
		return
	}
	fmt.Printf("ZZ3-REUSED %#x\n", x1)
	b.setTake(func(k KeyPress) bool { return true })
	b.Focus()
	if !zWait(3*time.Second, func() bool { return ztFocus() == b.win() && b.Focused() }) {
		t.Fatalf("Focus: X focus %s", zName(ztFocus(), host2, b))
	}
	ztKeys(host1)
	ztKeys(host2)
	zTap(zKeyQ)
	time.Sleep(500 * time.Millisecond)
	p1, _ := ztKeys(host1)
	p2, _ := ztKeys(host2)
	fmt.Printf("ZZ3-KEYS own host %d, dead view's host %d, HostKey asked %d\n", p2, p1, len(b.seen()))
	if p2 == 1 {
		fmt.Println("ZZ3-KEYS-OK")
	}
	b.setTake(nil)
	if z3Away(b, host2, other) {
		fmt.Println("ZZ3-BLUR-OK")
	} else {
		fmt.Printf("ZZ3-BLUR-LOST: X focus %s, Focused %v\n", zName(ztFocus(), host2, b), b.Focused())
	}
}

// z3probe: a client whose next frame can be made to wait (the editor laying
// out a long file, a slow GPU: Gio's goroutine is busy and reads no X event
// meanwhile).
type z3probe struct {
	*zprobe
	hold    atomic.Bool
	in, out chan struct{}
}

func (p *z3probe) Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	if p.hold.CompareAndSwap(true, false) {
		p.in <- struct{}{}
		<-p.out
	}
	p.zprobe.Frame(h, f, c, s)
}

// LOW/MEDIUM. "A focus loss to the host window is hidden from Gio ...
// otherwise the FocusOut is replayed (settled state, no timer)". The
// settled state is decided on the host connection's goroutine from what Gio
// has READ so far (told, hidden), not from what the server has sent it. If
// Gio's goroutine is busy while the view gets the keyboard and loses it
// again by way of the host's window (Focus() at startup while the first
// frames are laid out and the user or the window manager activates another
// window; an alt-tab away right after one back), dtx_settle finds told == 0
// and nothing held, and does nothing. Gio then reads the FocusIn (told = 1)
// and the FocusOut to the ancestor, which is held (hold is still set: the
// view is still first responder), and nobody is left to release it. The
// editor shows its caret and View.Focused() is true, with the keyboard in
// another application, until the host's window is activated again.
func TestZZLinuxReview3BlurWhileGioIsBusyIsNeverTold(t *testing.T) {
	z3NeedFocusMoves(t)
	other := ztWindow(900, 60, 200, 200)
	defer ztDestroy(other)
	host := zHost(t, 40, 60)
	defer ztDestroy(host)
	ed := view.NewEditor(view.NewDocument(zText, buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
	p := &z3probe{zprobe: &zprobe{Editor: ed}, in: make(chan struct{}, 1), out: make(chan struct{})}
	z := &zview{p: p.zprobe}
	z.View = NewView(p, ViewOptions{Parent: host})
	defer zClose(t, z)
	z.SetFrame(100, 50, 400, 300)
	if !zWait(10*time.Second, func() bool { f, _, _ := p.snap(); return f > 0 && z.win() != 0 && ztViewable(z.win()) }) {
		t.Fatalf("the view never drew: err %v", z.Err())
	}
	time.Sleep(200 * time.Millisecond)
	p.hold.Store(true)
	z.SetFrame(100, 50, 420, 300) // a frame: Gio's goroutine is busy from here
	select {
	case <-p.in:
	case <-time.After(5 * time.Second):
		p.hold.Store(false)
		t.Skip("no frame came for the resize: NOT run")
	}
	released := false
	release := func() {
		if !released {
			released = true
			close(p.out)
		}
	}
	defer release()
	z.Focus()
	if !zWait(3*time.Second, func() bool { return ztFocus() == z.win() }) {
		t.Fatalf("Focus while Gio is busy: X focus %s", zName(ztFocus(), host, z))
	}
	z3Focus2(host, other)              // the keyboard leaves by way of the host's window
	time.Sleep(600 * time.Millisecond) // the host connection has seen it all and settled
	release()                          // Gio reads its events now
	if !zWait(2*time.Second, func() bool { return z.Focused() }) {
		return // Gio never heard of the focus at all: consistent
	}
	if !zWait(2*time.Second, func() bool { return !z.Focused() }) {
		t.Errorf("the keyboard went to another window while Gio was busy: X focus %s, yet Focused() is %v 2 s after Gio caught up; want false (the FocusOut is held and never released)",
			zName(ztFocus(), host, z), z.Focused())
	}
}

// LOW. take() asks the server who has the focus (dtx_parent_active), then
// sets it on the view with time CurrentTime (dtx_take): two requests, and
// the focus can move between them. A window manager (or anyone) that gives
// the host's window the focus and then, within the millisecond, another
// window, has the view take the keyboard away from that other window: the
// editor types into an inactive window and the application the user went
// to gets no keys. X's remedy is the timestamp of the event that justifies
// the take (a FocusIn carries none; _NET_WM_USER_TIME, or the last key or
// button time), not CurrentTime. A race: up to 400 rounds, about one in
// fifty hits in the guest.
func TestZZLinuxReview3TakeStealsFromAnotherWindow(t *testing.T) {
	z3NeedFocusMoves(t)
	other := ztWindow(900, 60, 200, 200)
	defer ztDestroy(other)
	host := zHost(t, 40, 60)
	defer ztDestroy(host)
	a := zNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a)
	for i := range 400 {
		a.Focus()
		if !zWait(3*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
			t.Fatalf("round %d: Focus: X focus %s", i, zName(ztFocus(), host, a))
		}
		z3Focus2(host, other) // the last word: the keyboard is another window's
		if zWait(300*time.Millisecond, func() bool { return !a.Focused() && ztFocus() == other }) {
			z3Focus(host)
			continue
		}
		time.Sleep(200 * time.Millisecond)
		if ztFocus() == a.win() {
			t.Errorf("round %d: the focus was given to the host's window and then to another window; X focus is %s: the view took it from the other window", i, zName(ztFocus(), host, a))
			return
		}
		z3Focus(host)
	}
	t.Skip("the race was not hit in 400 rounds: NOT shown this run")
}

// ---------------------------------------------------------------- sound

// The settled state, when Gio keeps up: the keyboard leaves the first
// responder by way of the host's window for another top-level, and the view
// says so; the host's window activated again, the view has it again.
func TestZZLinuxReview3AwayAndBackSound(t *testing.T) {
	z3NeedFocusMoves(t)
	other := ztWindow(900, 60, 200, 200)
	defer ztDestroy(other)
	host := zHost(t, 40, 60)
	defer ztDestroy(host)
	a := zNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a)
	for i := range 5 {
		a.Focus()
		if !zWait(3*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
			t.Fatalf("round %d: Focus: X focus %s", i, zName(ztFocus(), host, a))
		}
		if !z3Away(a, host, other) {
			t.Fatalf("round %d: the view never said it lost the keyboard: X focus %s", i, zName(ztFocus(), host, a))
		}
		z3Focus(host)
		if !zWait(3*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
			t.Errorf("round %d: the host's window focused again: X focus %s, Focused %v; want the view", i, zName(ztFocus(), host, a), a.Focused())
		}
	}
}

// x11Ended reads Gio's unexported state (Window.driver, Window.coalesced.
// destroy) and answers "not ended" when the fields are not there: with
// another Gio the standalone window is made again at its end and a view's
// GPU error becomes ErrGioClosed, and no test said so. This one does, with
// no display: it fails when Gio's fields change (written for v0.10.3).
func TestZZLinuxReview3GioInternalsPinnedSound(t *testing.T) {
	w := new(app.Window)
	want := errors.New("gpu gone")
	d := reflect.ValueOf(w).Elem().FieldByName("coalesced").FieldByName("destroy")
	if !d.IsValid() || d.Type() != reflect.TypeOf((*app.DestroyEvent)(nil)) {
		t.Fatalf("Gio's Window.coalesced.destroy is not a *DestroyEvent any more: x11Ended reads nothing")
	}
	if _, ok := x11Ended(w, app.X11ViewEvent{}); ok {
		t.Errorf("a window with no DestroyEvent queued counts as ended")
	}
	reflect.NewAt(d.Type(), unsafe.Pointer(d.UnsafeAddr())).Elem().Set(reflect.ValueOf(&app.DestroyEvent{Err: want}))
	if e, ok := x11Ended(w, app.X11ViewEvent{}); !ok || e.Err != want {
		t.Errorf("x11Ended = %v, %v; want Gio's queued DestroyEvent", e, ok)
	}
}
