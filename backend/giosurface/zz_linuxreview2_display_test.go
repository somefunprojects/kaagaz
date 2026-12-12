//go:build linux && !android && giosurface_xtest

package giosurface

// Review 2 of the X11 embedded view: the fixes to review 1 (commits 800a02b,
// bc40571). Helpers are review 1's (zz_linuxreview1_display_test.go) and
// zz_linuxreview2_help_linux.go. Run inside the Linux guest, from the tree's
// root:
//
//	testrig/vm/embed.sh -c nowm,wm 'go test -tags "nowayland giosurface_xtest" -count=1 -run ZZLinuxReview2 -v ./backend/giosurface'
//
// The tests named ...Sound pass: they record what was checked and held. The
// others each show one finding and FAIL.

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// z2view: a view whose OnFocus calls are recorded.
type z2view struct {
	*zview
	fmu   sync.Mutex
	focus []bool
}

func (z *z2view) focusLog() []bool {
	z.fmu.Lock()
	defer z.fmu.Unlock()
	return append([]bool(nil), z.focus...)
}

func z2New(t *testing.T, parent uintptr, x, y, w, h float32) *z2view {
	t.Helper()
	ed := view.NewEditor(view.NewDocument(zText, buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
	z := &z2view{zview: &zview{p: &zprobe{Editor: ed}}}
	z.View = NewView(z.p, ViewOptions{
		Parent:  parent,
		OnFocus: func(has bool, _ FocusCause) { z.fmu.Lock(); z.focus = append(z.focus, has); z.fmu.Unlock() },
		HostKey: func(k KeyPress) bool {
			z.mu.Lock()
			defer z.mu.Unlock()
			z.keys = append(z.keys, k)
			return false
		},
	})
	z.SetFrame(x, y, w, h)
	if !zWait(10*time.Second, func() bool { f, _, _ := z.p.snap(); return f > 0 && z.win() != 0 && ztViewable(z.win()) }) {
		t.Fatalf("the view never drew: err %v", z.Err())
	}
	return z
}

func z2Child(t *testing.T, name string, env ...string) (out string, err error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+name+"$", "-test.v", "-test.count=1")
	cmd.Env = append(append(os.Environ(), "ZZ_LINUXREVIEW2_CHILD=1"), env...)
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// ---------------------------------------------------------------- findings

// MEDIUM. Openbox (the rig's window manager; its stock bindings) answers a
// press on a window's title bar with its Focus action: XSetInputFocus on the
// client window, whether or not that window is active already. With the
// keyboard in the view, the host's window gets FocusIn detail Inferior, and
// since the fix that ends the view's first-responder status for good
// (focusBack): the user clicks (or drags) the title of the window he is
// typing in, and the editor silently stops taking keys until he clicks into
// it again. On macOS a click on the title never changes the first responder.
func TestZZLinuxReview2TitleClickTakesTheKeyboardForGood(t *testing.T) {
	zNeedDisplay(t)
	if !ztHasWM() {
		t.Skip("needs a window manager (embed.sh -c wm)")
	}
	host := zHost(t, 40, 60)
	defer ztDestroy(host)
	a := zNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a)
	ztClick(host, 300, 200)
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Fatalf("click into the view: X focus %s", zName(ztFocus(), host, a))
	}
	ztClick(host, 300, -10) // the title bar of the host's own, active window
	time.Sleep(700 * time.Millisecond)
	ztPointer(host, 600, 450) // away from the view: only the focus decides
	zTap(zKeyA)
	_, text, _ := a.p.snap()
	if !zWait(time.Second, func() bool { _, text, _ = a.p.snap(); return strings.Contains(text, "a") }) || !a.Focused() {
		t.Errorf("a click on the title bar of the active window: X focus %s, Focused %v, editor %q; want the view still typing (it had the keyboard, the window never stopped being active)",
			zName(ztFocus(), host, a), a.Focused(), text)
	}
}

// MEDIUM (same cause, the host's side). A host that asks for its window to
// be activated while the view has the keyboard (GLFW's glfwFocusWindow, so
// Fyne's Window.RequestFocus and Show: _NET_ACTIVE_WINDOW to the window
// manager) gets the same: openbox sets the focus on the client window, the
// view is no longer first responder. A Focus() the host asked for a moment
// before is undone by the window manager's answer to an earlier request.
func TestZZLinuxReview2ActivateRequestUndoesFocus(t *testing.T) {
	zNeedDisplay(t)
	if !ztHasWM() {
		t.Skip("needs a window manager (embed.sh -c wm)")
	}
	host := zHost(t, 40, 60)
	defer ztDestroy(host)
	a := zNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a)
	ztActivate(host) // the host shows and activates its window ...
	a.Focus()        // ... and gives its editor the keyboard
	time.Sleep(700 * time.Millisecond)
	if ztFocus() != a.win() || !a.Focused() {
		t.Errorf("window activation requested, then Focus(): X focus %s, Focused %v; want the view", zName(ztFocus(), host, a), a.Focused())
	}
	// And the other order, long after: activating the active window again.
	a.Focus()
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Fatalf("Focus: X focus %s", zName(ztFocus(), host, a))
	}
	ztActivate(host)
	time.Sleep(700 * time.Millisecond)
	if ztFocus() != a.win() || !a.Focused() {
		t.Errorf("the active window activated again (RequestFocus): X focus %s, Focused %v; want the view, which had the keyboard", zName(ztFocus(), host, a), a.Focused())
	}
}

// LOW/MEDIUM. Openbox's stock binding for a press in a client window is
// Focus too. A click into the editor that already has the keyboard takes it
// away (focus on the host's window, FocusIn Inferior: first responder ended)
// and the click's own handler takes it back: the host hears OnFocus(false),
// OnFocus(true) for every click, and Gio's FocusOut resets the input method.
func TestZZLinuxReview2ClickInFocusedViewBlursIt(t *testing.T) {
	zNeedDisplay(t)
	if !ztHasWM() {
		t.Skip("needs a window manager (embed.sh -c wm)")
	}
	host := zHost(t, 40, 60)
	defer ztDestroy(host)
	a := z2New(t, host, 100, 50, 400, 300)
	defer zClose(t, a.zview)
	ztClick(host, 300, 200)
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Fatalf("click into the view: X focus %s", zName(ztFocus(), host, a.zview))
	}
	time.Sleep(300 * time.Millisecond)
	n := len(a.focusLog())
	for range 3 {
		ztClick(host, 320, 220)
		time.Sleep(400 * time.Millisecond)
	}
	if log := a.focusLog(); len(log) != n || !a.Focused() {
		t.Errorf("3 clicks into the view that has the keyboard: OnFocus called %v more times (want none), Focused %v", log[n:], a.Focused())
	}
}

// MEDIUM. Gio fails for good (here: no GPU backend can be made, the first
// frame's error; a lost context is the same path). Gio v0.10.3 then closes
// its window and reports the invalid view event, then DestroyEvent{Err}.
// Since the fix the loop returns at the invalid view event (errViewEnded)
// with abortErr, which is nil: the DestroyEvent and its error are never
// read. The view is Done with Err() == nil, which View.Err documents as
// "closed by Close": the host cannot tell that its editor died.
func TestZZLinuxReview2GioFailureEndsViewWithNoError(t *testing.T) {
	zNeedDisplay(t)
	out, err := z2Child(t, "TestZZLinuxReview2ChildGioFailure",
		"__EGL_VENDOR_LIBRARY_DIRS=/nonexistent", "__EGL_VENDOR_LIBRARY_FILENAMES=/nonexistent",
		"VK_ICD_FILENAMES=/nonexistent", "VK_DRIVER_FILES=/nonexistent")
	switch {
	case strings.Contains(out, "ZZ2-DREW"):
		t.Skip("could not break Gio's GPU backends in this guest: NOT run")
	case err != nil || !strings.Contains(out, "ZZ2-ERR-REPORTED"):
		t.Errorf("Gio could not make a GPU context; want the view Done with Gio's error. %v\n%s", err, zTail(out))
	}
}

func TestZZLinuxReview2ChildGioFailure(t *testing.T) {
	if os.Getenv("ZZ_LINUXREVIEW2_CHILD") == "" {
		t.Skip("run by TestZZLinuxReview2GioFailureEndsViewWithNoError")
	}
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	ed := view.NewEditor(view.NewDocument(zText, buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
	p := &zprobe{Editor: ed}
	v := NewView(p, ViewOptions{Parent: host})
	v.SetFrame(0, 0, 300, 200)
	select {
	case <-v.Done():
		if v.Err() != nil {
			fmt.Println("ZZ2-ERR-REPORTED", v.Err())
		} else {
			fmt.Println("ZZ2-DONE-WITH-NO-ERROR")
		}
	case <-time.After(8 * time.Second):
		if f, _, _ := p.snap(); f > 0 {
			fmt.Println("ZZ2-DREW")
		} else {
			fmt.Println("ZZ2-STUCK: no frame, not Done, Err", v.Err())
		}
	}
}

// LOW. "No X error on the host connection or a Gio display is fatal" rests
// on a process-wide handler installed once (dtx_init, at the first NewView)
// and never looked at again. GLFW 3.4 swaps the handler around some calls
// (context creation, window creation) and puts back the one it found. If
// the first NewView runs on another goroutine inside such a bracket (NewView
// may be called from any goroutine; GLFW is on the main thread), GLFW's
// release restores the handler from before dtx_init: Xlib's default. Every
// later error (the host's window destroyed first) exits the process. The
// same holds for any library that sets a handler after the first view.
func TestZZLinuxReview2ErrorHandlerLostToGLFWBracket(t *testing.T) {
	zNeedDisplay(t)
	out, err := z2Child(t, "TestZZLinuxReview2ChildErrorHandler")
	if err != nil || !strings.Contains(out, "ZZ2-SURVIVED") {
		t.Errorf("first NewView inside a GLFW-style error-handler bracket, then the host window destroyed: the process ended with %v; want it alive.\n%s", err, zTail(out))
	}
}

func TestZZLinuxReview2ChildErrorHandler(t *testing.T) {
	if os.Getenv("ZZ_LINUXREVIEW2_CHILD") == "" {
		t.Skip("run by TestZZLinuxReview2ErrorHandlerLostToGLFWBracket")
	}
	zNeedDisplay(t)
	for range 4 {
		host := zHost(t, 40, 40)
		z2Grab() // the main thread: GLFW is creating a context
		ed := view.NewEditor(view.NewDocument(zText, buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
		p := &zprobe{Editor: ed}
		v := NewView(p, ViewOptions{Parent: host}) // another goroutine: the first view
		z2Release()
		v.SetFrame(0, 0, 300, 200)
		v.Focus()
		zWait(5*time.Second, func() bool { f, _, _ := p.snap(); return f > 0 })
		time.Sleep(100 * time.Millisecond)
		ztDestroy(host)
		select {
		case <-v.Done():
		case <-time.After(5 * time.Second):
			t.Errorf("the view never ended")
		}
	}
	time.Sleep(300 * time.Millisecond)
	fmt.Println("ZZ2-SURVIVED")
}

// LOW. Review 1's foreign-window finding, what is left of it: the capture
// now takes the first top-level made with XCreateWindow on any display
// opened while a view is being created. A library of the process that links
// libX11 the ordinary way and starts in that window of time (another
// toolkit's first window, a tray icon, a second Gio program's code) has its
// window made INSIDE the editor's host window and never shown; Gio's own
// window is then made and mapped at the root and the view ends with
// ErrGioInternals.
func TestZZLinuxReview2ArmedCaptureTakesAForeignDisplaysWindow(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	ztArm(1<<40, host) // a view's creation is under way
	w := z2Foreign()
	ztDisarm(1 << 40)
	defer z2ForeignClose()
	if w == 0 {
		t.Fatal("no second display")
	}
	time.Sleep(200 * time.Millisecond)
	p := ztParent(w)
	if ztHasWM() {
		// A window manager reparents a top-level into its frame: anything
		// but the host is right.
		if p == host || !ztViewable(w) {
			t.Errorf("a library's window, on its own display opened while a view was being created: parent is the editor's host window: %v, viewable %v", p == host, ztViewable(w))
		}
		return
	}
	if p != ztRoot() || !ztViewable(w) {
		t.Errorf("a library's window, on its own display opened while a view was being created: parent %s (want the root), viewable %v (want true)", zName(p, host), ztViewable(w))
	}
}

// LOW. view_linux.c keeps 64 slots (lives[], gios[]) and says nothing when
// they are full: the 65th view open at once is made, shown and focused, but
// its window is unknown to XFilterEvent (no HostKey, no OnFocusOut, no focus
// filter) and its display is not in gios[] (an X error on it is fatal
// again).
func TestZZLinuxReview2SixtyFifthViewHasNoKeyHook(t *testing.T) {
	zNeedDisplay(t)
	if testing.Short() {
		t.Skip("66 views")
	}
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	var vs []*zview
	defer func() { zClose(t, vs...) }()
	for i := range 66 {
		vs = append(vs, zNew(t, host, float32(i%11)*70, float32(i/11)*70, 60, 60))
	}
	for _, i := range []int{0, 65} {
		a := vs[i]
		a.Focus()
		if !zWait(3*time.Second, func() bool { return ztFocus() == a.win() }) {
			t.Fatalf("view %d: Focus: X focus %#x", i+1, ztFocus())
		}
		zTap(zKeyA)
		if !zWait(2*time.Second, func() bool { return len(a.seen()) == 1 }) {
			_, text, _ := a.p.snap()
			t.Errorf("view %d of 66 open at once: HostKey saw %d keys of 1 (editor %q)", i+1, len(a.seen()), text)
		}
	}
}

// ---------------------------------------------------------------- sound

// Focus() asked while the window manager is still mapping and focusing the
// host's window: the view ends with the keyboard, every time.
func TestZZLinuxReview2FocusAtMapSound(t *testing.T) {
	zNeedDisplay(t)
	for i := range 6 {
		host := ztWindow(40, 60, 800, 500)
		if !ztHasWM() {
			ztSetFocus(1)
		}
		ed := view.NewEditor(view.NewDocument(zText, buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
		z := &zview{p: &zprobe{Editor: ed}}
		z.View = NewView(z.p, ViewOptions{Parent: host})
		z.SetFrame(100, 50, 400, 300)
		z.Focus()
		if !zWait(6*time.Second, func() bool { return z.win() != 0 && ztFocus() == z.win() && z.Focused() }) {
			t.Errorf("round %d: Focus() right after the host window was mapped: X focus %s, Focused %v", i, zName(ztFocus(), host, z), z.Focused())
		}
		zClose(t, z)
		ztDestroy(host)
		time.Sleep(100 * time.Millisecond)
	}
}

// Minimized and restored by the window manager: the view that had the
// keyboard has it again.
func TestZZLinuxReview2IconifyRestoreSound(t *testing.T) {
	zNeedDisplay(t)
	if !ztHasWM() {
		t.Skip("needs a window manager (embed.sh -c wm)")
	}
	host := zHost(t, 40, 60)
	defer ztDestroy(host)
	a := zNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a)
	a.Focus()
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Fatalf("Focus: X focus %s", zName(ztFocus(), host, a))
	}
	z2Iconify(host)
	if !zWait(2*time.Second, func() bool { return !ztViewable(host) && !a.Focused() }) {
		t.Skipf("openbox did not iconify the window (viewable %v, Focused %v)", ztViewable(host), a.Focused())
	}
	ztActivate(host)
	if !zWait(3*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Errorf("iconified and restored: X focus %s, Focused %v; want the view", zName(ztFocus(), host, a), a.Focused())
	}
}

// 200 open/close cycles: descriptors, goroutines and OS threads do not pile
// up, and the host window has no child left.
func TestZZLinuxReview2TwoHundredCyclesSound(t *testing.T) {
	zNeedDisplay(t)
	if testing.Short() {
		t.Skip("200 cycles")
	}
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	fds := func() int { d, _ := os.ReadDir("/proc/self/fd"); return len(d) }
	threads := func() int { d, _ := os.ReadDir("/proc/self/task"); return len(d) }
	for range 3 {
		zClose(t, zNew(t, host, 0, 0, 300, 200))
	}
	time.Sleep(300 * time.Millisecond)
	fd0, g0, t0 := fds(), runtime.NumGoroutine(), threads()
	for i := range 200 {
		a := zNew(t, host, 0, 0, 300, 200)
		if i%2 == 0 {
			a.Focus()
		}
		zClose(t, a)
	}
	time.Sleep(500 * time.Millisecond)
	if fd1, g1, t1 := fds(), runtime.NumGoroutine(), threads(); fd1 > fd0+3 || g1 > g0+3 || t1 > t0+8 {
		t.Errorf("200 open/close cycles: fds %d -> %d, goroutines %d -> %d, threads %d -> %d", fd0, fd1, g0, g1, t0, t1)
	}
	if kids := ztChildren(host); len(kids) != 0 {
		t.Errorf("the host has %d child windows left", len(kids))
	}
}
