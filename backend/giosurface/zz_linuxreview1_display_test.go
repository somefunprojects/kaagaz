//go:build linux && !android && giosurface_xtest

package giosurface

// Review 1 of the X11 embedded view (view_linux.go, view_linux.c): who owns
// the keyboard. A bare X window of the test's own connection is the host
// (it selects keys, as GLFW's window does), XTest is the user. Run inside
// the Linux guest, from the tree's root, under a display:
//
//	testrig/vm/embed.sh -c nowm,wm 'go test -tags "nowayland giosurface_xtest" -count=1 -run ZZLinuxReview1 -v ./backend/giosurface'
//
// (libxtst-dev in the guest.) The tests named ...Sound pass: they record what
// was checked and held. The others each show one finding and FAIL.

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

type zprobe struct {
	*view.Editor
	mu      sync.Mutex
	frames  int
	text    string
	focused bool
}

func (p *zprobe) Frame(h port.Host, f port.FrameInfo, c port.Canvas, s port.Shaper) {
	p.Editor.Frame(h, f, c, s)
	p.mu.Lock()
	p.frames++
	p.text = p.Editor.Text()
	p.focused = p.Editor.Focused()
	p.mu.Unlock()
}

func (p *zprobe) snap() (frames int, text string, focused bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.frames, p.text, p.focused
}

const zText = "zz\n"

type zview struct {
	*View
	p    *zprobe
	mu   sync.Mutex
	keys []KeyPress
	take func(KeyPress) bool
	outs int
}

func (z *zview) win() uintptr {
	n := z.native.(*linuxView)
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.win
}

func (z *zview) setTake(f func(KeyPress) bool) { z.mu.Lock(); z.take = f; z.mu.Unlock() }
func (z *zview) seen() []KeyPress {
	z.mu.Lock()
	defer z.mu.Unlock()
	return append([]KeyPress(nil), z.keys...)
}

func zWait(d time.Duration, cond func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return true
		}
	}
	return cond()
}

// zNew makes a view in parent at the frame and waits for its first frame.
func zNew(t *testing.T, parent uintptr, x, y, w, h float32) *zview {
	t.Helper()
	ed := view.NewEditor(view.NewDocument(zText, buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
	z := &zview{p: &zprobe{Editor: ed}}
	z.View = NewView(z.p, ViewOptions{
		Parent: parent,
		HostKey: func(k KeyPress) bool {
			z.mu.Lock()
			defer z.mu.Unlock()
			z.keys = append(z.keys, k)
			return z.take != nil && z.take(k)
		},
		OnFocusOut: func(bool) { z.mu.Lock(); z.outs++; z.mu.Unlock() },
	})
	z.SetFrame(x, y, w, h)
	if !zWait(10*time.Second, func() bool { f, _, _ := z.p.snap(); return f > 0 && z.win() != 0 && ztViewable(z.win()) }) {
		t.Fatalf("the view never drew: err %v", z.Err())
	}
	return z
}

func zClose(t *testing.T, vs ...*zview) {
	t.Helper()
	for _, v := range vs {
		v.Close()
	}
	for _, v := range vs {
		select {
		case <-v.Done():
		case <-time.After(5 * time.Second):
			t.Errorf("a view did not end within 5 s of Close")
		}
	}
}

func zNeedDisplay(t *testing.T) {
	t.Helper()
	if os.Getenv("DISPLAY") == "" || !ztOpen() {
		t.Skip("no X display: the X11 review tests were NOT run")
	}
}

// zHost makes the host's top-level and waits until it can be seen.
func zHost(t *testing.T, x, y int) uintptr {
	t.Helper()
	w := ztWindow(x, y, 800, 500)
	if !zWait(5*time.Second, func() bool { return ztViewable(w) }) {
		t.Fatal("the host window was never shown")
	}
	time.Sleep(200 * time.Millisecond) // a window manager reparents and focuses it
	if !ztHasWM() {
		ztSetFocus(1) // PointerRoot: as an X session with no window manager starts
	}
	return w
}

const (
	zKeyA   = 38 // X keycodes (evdev + 8)
	zKeyQ   = 24
	zKey2   = 11
	zKeyTab = 23
	zCtrlL  = 37
	zShiftL = 50
	zAltL   = 64
	zAltGr  = 108
)

func zTap(code int, mods ...int) {
	for _, m := range mods {
		ztKey(m, true)
	}
	ztKey(code, true)
	ztKey(code, false)
	for i := len(mods) - 1; i >= 0; i-- {
		ztKey(mods[i], false)
	}
}

func zName(w uintptr, host uintptr, vs ...*zview) string {
	switch {
	case w == host:
		return "the host window"
	case w <= 1:
		return fmt.Sprintf("none/PointerRoot (%d)", w)
	}
	for i, v := range vs {
		if v.win() == w {
			return fmt.Sprintf("view %c", 'A'+i)
		}
	}
	return fmt.Sprintf("window %#x", w)
}

// ---------------------------------------------------------------- sound

// One view: what was checked and found to hold on Xvfb, with and without
// openbox. Under sway + XWayland (embed.sh -c wayland) it failed in the one
// full run made: after the click the key went to the host, not the editor;
// alone, that step passed 3 of 3. Not pinned down. The miniharness self-test
// fails 6 key checks there too. TestZZLinuxReview1ParentDestroyedFirstSound
// also failed there once: the process ended with BadGC on X_FreeGC.
func TestZZLinuxReview1Sound(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	a := zNew(t, host, 100, 50, 400, 300)
	text := func() string { _, s, _ := a.p.snap(); return s }

	// Not focused, the pointer over the view: the key is the host's.
	ztSetFocus(host)
	ztPointer(host, 300, 200)
	time.Sleep(100 * time.Millisecond)
	ztKeys(host)
	zTap(zKeyA)
	time.Sleep(200 * time.Millisecond)
	if p, r := ztKeys(host); p != 1 || r != 1 || text() != zText || len(a.seen()) != 0 {
		t.Errorf("blurred, pointer over the view: host got %d press %d release (want 1, 1), editor %q, HostKey saw %d", p, r, text(), len(a.seen()))
	}

	// A click takes the keyboard; the key then is the editor's alone.
	ztClick(host, 300, 200)
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Fatalf("click into the view: X focus is %s, Focused %v (want the view)", zName(ztFocus(), host, a), a.Focused())
	}
	ztKeys(host)
	zTap(zKeyA)
	ok := zWait(2*time.Second, func() bool { return strings.Contains(text(), "a") })
	if p, r := ztKeys(host); !ok || p != 0 || r != 0 {
		t.Errorf("focused: editor %q (want an a), host got %d press %d release (want none)", text(), p, r)
	}

	// A key HostKey takes reaches the host once, its release too, and not the editor.
	before := text()
	a.setTake(func(k KeyPress) bool { return k.Code == 12 }) // Q
	zTap(zKeyQ)
	time.Sleep(300 * time.Millisecond)
	if p, r := ztKeys(host); p != 1 || r != 1 || text() != before {
		t.Errorf("a key HostKey took: host got %d press %d release (want 1, 1), editor %q -> %q", p, r, before, text())
	}
	a.setTake(nil)

	// ctrl-tab: OnFocusOut, and the keyboard goes back to the host.
	zTap(zKeyTab, zCtrlL)
	if !zWait(2*time.Second, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.outs == 1 && ztFocus() == host && !a.Focused() }) {
		t.Errorf("ctrl-tab: OnFocusOut %d times, X focus %s, Focused %v", a.outs, zName(ztFocus(), host, a), a.Focused())
	}

	// Hide while focused: the keyboard is the host's, the view's wish is gone.
	a.Focus()
	zWait(2*time.Second, func() bool { return ztFocus() == a.win() })
	a.SetHidden(true)
	if !zWait(2*time.Second, func() bool { return ztFocus() == host && !a.Focused() }) {
		t.Errorf("hidden while focused: X focus %s, Focused %v", zName(ztFocus(), host, a), a.Focused())
	}
	a.SetHidden(false)
	time.Sleep(200 * time.Millisecond)
	if ztFocus() != host {
		t.Errorf("shown again: X focus %s (want the host: hiding dropped the focus)", zName(ztFocus(), host, a))
	}

	// Focus while the host window cannot be seen waits for it.
	ztUnmap(host)
	time.Sleep(100 * time.Millisecond)
	a.Focus()
	time.Sleep(200 * time.Millisecond)
	ztMap(host)
	if !ztHasWM() {
		ztSetFocus(host)
	}
	if !zWait(3*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Errorf("Focus asked while the host was unmapped: after the map X focus is %s, Focused %v", zName(ztFocus(), host, a), a.Focused())
	}

	// Close while focused: the keyboard is the host's.
	w := a.win()
	zClose(t, a)
	if f := ztFocus(); f == w || (f != host && ztHasWM()) {
		t.Errorf("closed while focused: X focus %s", zName(f, host))
	}
	ztKeys(host)
	ztPointer(host, 300, 200)
	zTap(zKeyA)
	time.Sleep(200 * time.Millisecond)
	if p, _ := ztKeys(host); p != 1 {
		t.Errorf("after Close the host got %d presses of one key", p)
	}

	// Closed before it ever appeared.
	ed := view.NewEditor(view.NewDocument(zText, buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
	b := NewView(&zprobe{Editor: ed}, ViewOptions{Parent: host})
	b.Close()
	select {
	case <-b.Done():
	case <-time.After(5 * time.Second):
		t.Errorf("a view closed at once never ended")
	}
	time.Sleep(200 * time.Millisecond)
	if kids := ztChildren(host); len(kids) != 0 {
		t.Errorf("after both views closed the host has %d child windows", len(kids))
	}
}

// MEDIUM. Every view that is opened and closed leaves 3 descriptors open in
// the process after Done: one X connection (a socket to the server) and one
// pipe, which is what one Gio X11 window holds (its Display and its notify
// pipe). 80 cycles: 15 -> 255 descriptors; about 330 closed panes reach the
// usual limit of 1024, and the X server's client limit (256 by default)
// comes sooner. Cause not pinned down. Goroutines and child windows do not
// pile up, and the 81st view still has its key hook (64 slots are reused).
func TestZZLinuxReview1ClosedViewsLeakDescriptors(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	fds := func() int { d, _ := os.ReadDir("/proc/self/fd"); return len(d) }
	kinds := func() string {
		d, _ := os.ReadDir("/proc/self/fd")
		m := map[string]int{}
		for _, e := range d {
			l, _ := os.Readlink("/proc/self/fd/" + e.Name())
			if i := strings.IndexAny(l, ":["); i > 0 {
				l = l[:i]
			}
			m[l]++
		}
		return fmt.Sprint(m)
	}
	zClose(t, zNew(t, host, 0, 0, 300, 200))
	time.Sleep(300 * time.Millisecond)
	fd0, g0 := fds(), runtime.NumGoroutine()
	for range 80 {
		zClose(t, zNew(t, host, 0, 0, 300, 200))
	}
	time.Sleep(500 * time.Millisecond)
	if fd1, g1 := fds(), runtime.NumGoroutine(); fd1 > fd0+3 || g1 > g0+3 {
		t.Errorf("80 open/close cycles: fds %d -> %d, goroutines %d -> %d; open now: %s", fd0, fd1, g0, g1, kinds())
	}
	a := zNew(t, host, 0, 0, 300, 200)
	defer zClose(t, a)
	a.Focus()
	zWait(2*time.Second, func() bool { return ztFocus() == a.win() })
	zTap(zKeyA)
	if !zWait(2*time.Second, func() bool { return len(a.seen()) == 1 }) {
		t.Errorf("after 80 cycles HostKey saw %d keys of 1", len(a.seen()))
	}
	if kids := ztChildren(host); len(kids) != 1 {
		t.Errorf("the host has %d child windows, want 1", len(kids))
	}
}

// ---------------------------------------------------------------- findings

// HIGH. Two views. The keyboard went A, then B. B gives it back (Blur: the
// host's own widget was clicked). The host must have it. view_linux.go keeps
// linuxView.first set on A (only A's own blur/hide clears it), and the
// FocusIn the host's window gets when the focus comes back from B (detail
// NotifyInferior) makes hostEvent hand the keyboard to every view with
// first set: A takes it.
func TestZZLinuxReview1BlurOfSecondViewGivesKeyboardToFirst(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	a := zNew(t, host, 0, 50, 380, 300)
	b := zNew(t, host, 400, 50, 380, 300)
	defer zClose(t, a, b)
	_, textA, _ := a.p.snap()

	ztClick(host, 200, 200)
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() }) {
		t.Fatalf("click into A: X focus %s", zName(ztFocus(), host, a, b))
	}
	ztClick(host, 600, 200)
	if !zWait(2*time.Second, func() bool { return ztFocus() == b.win() && b.Focused() && !a.Focused() }) {
		t.Fatalf("click into B: X focus %s", zName(ztFocus(), host, a, b))
	}
	b.Blur()
	zWait(time.Second, func() bool { return ztFocus() != b.win() })
	time.Sleep(400 * time.Millisecond)
	f := ztFocus()
	ztKeys(host)
	zTap(zKeyA)
	time.Sleep(300 * time.Millisecond)
	p, _ := ztKeys(host)
	_, textA2, _ := a.p.snap()
	if f != host || a.Focused() || p != 1 || textA2 != textA {
		t.Errorf("B.Blur(): X focus is %s (want the host window), A.Focused() %v; a key typed next: host got %d presses (want 1), editor A %q -> %q",
			zName(f, host, a, b), a.Focused(), p, textA, textA2)
	}
}

// HIGH (same cause, the window manager's side). The keyboard went A, then B
// (a click). Another application's window takes it and gives it back: B had
// it, B must get it again. Both views have first set, and hostEvent walks a
// map: which one ends with the keyboard is random.
func TestZZLinuxReview1RefocusPicksAViewAtRandom(t *testing.T) {
	zNeedDisplay(t)
	if ztHasWM() {
		t.Skip("run without a window manager: the test moves the X focus itself")
	}
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	other := ztWindow(900, 40, 200, 200)
	defer ztDestroy(other)
	a := zNew(t, host, 0, 50, 380, 300)
	b := zNew(t, host, 400, 50, 380, 300)
	defer zClose(t, a, b)
	ztClick(host, 200, 200)
	zWait(2*time.Second, func() bool { return ztFocus() == a.win() })
	ztClick(host, 600, 200)
	if !zWait(2*time.Second, func() bool { return ztFocus() == b.win() }) {
		t.Fatalf("click into B: X focus %s", zName(ztFocus(), host, a, b))
	}
	wrong := 0
	const rounds = 12
	for range rounds {
		ztSetFocus(other)
		zWait(time.Second, func() bool { return !a.Focused() && !b.Focused() })
		ztSetFocus(host)
		zWait(time.Second, func() bool { f := ztFocus(); return f == a.win() || f == b.win() })
		time.Sleep(150 * time.Millisecond)
		if ztFocus() != b.win() {
			wrong++
		}
	}
	if wrong != 0 {
		t.Errorf("the host window got the keyboard back %d times; %d times it did not end in view B, which had it (last: %s)",
			rounds, wrong, zName(ztFocus(), host, a, b))
	}
}

// MEDIUM. Alt-tab: a window manager cycles windows under a keyboard grab and
// sets the focus inside it, so the FocusIn the host's window gets has mode
// NotifyWhileGrabbed, then NotifyUngrab. hostLoop drops every FocusIn whose
// mode is not NotifyNormal, so the view that had the keyboard never takes
// it back (GLFW ignores NotifyGrab and NotifyUngrab only).
func TestZZLinuxReview1RefocusAfterGrabbedFocusChange(t *testing.T) {
	zNeedDisplay(t)
	if ztHasWM() {
		t.Skip("run without a window manager: the test moves the X focus itself (TestZZLinuxReview1AltTabOpenbox is the same under openbox)")
	}
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	other := ztWindow(900, 40, 200, 200)
	defer ztDestroy(other)
	a := zNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a)
	a.Focus()
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Fatalf("Focus: X focus %s", zName(ztFocus(), host, a))
	}
	// Control: an ungrabbed round trip gives the view the keyboard back.
	ztSetFocus(other)
	zWait(time.Second, func() bool { return !a.Focused() })
	ztSetFocus(host)
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Fatalf("control (no grab): X focus %s, want the view", zName(ztFocus(), host, a))
	}
	ztSetFocus(other)
	zWait(time.Second, func() bool { return !a.Focused() })
	if !ztGrabFocus(host) {
		t.Fatal("the keyboard grab failed")
	}
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Errorf("the host window got the keyboard back under a keyboard grab (alt-tab): X focus is %s, Focused %v; want the view, which had it",
			zName(ztFocus(), host, a), a.Focused())
	}
}

// The same with a real window manager: openbox, alt-tab away and back.
func TestZZLinuxReview1AltTabOpenbox(t *testing.T) {
	zNeedDisplay(t)
	if !ztHasWM() {
		t.Skip("needs a window manager (embed.sh -c wm)")
	}
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	a := zNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a)
	ztClick(host, 300, 200)
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Fatalf("click into the view: X focus %s", zName(ztFocus(), host, a))
	}
	other := ztWindow(900, 40, 200, 200)
	defer ztDestroy(other)
	if !zWait(2*time.Second, func() bool { return ztFocus() == other }) {
		ztActivate(other)
		if !zWait(2*time.Second, func() bool { return ztFocus() == other }) {
			t.Skipf("openbox did not focus the second window (X focus %s)", zName(ztFocus(), host, a))
		}
	}
	zWait(time.Second, func() bool { return !a.Focused() })
	// Paced (fixer's adjustment): sent at once, openbox misses the Alt
	// release that ends its cycle, keeps its keyboard grab and eats the next
	// test's first key (LayoutChars failed after this test skipped).
	ztKey(zAltL, true)
	time.Sleep(150 * time.Millisecond)
	zTap(zKeyTab)
	time.Sleep(150 * time.Millisecond)
	ztKey(zAltL, false)
	if !zWait(2*time.Second, func() bool { f := ztFocus(); return f == host || f == a.win() }) {
		t.Skipf("alt-tab did not come back to the host window (X focus %s)", zName(ztFocus(), host, a))
	}
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Errorf("alt-tab back to the host window: X focus is %s, Focused %v; want the view, which had the keyboard",
			zName(ztFocus(), host, a), a.Focused())
	}
}

// zChild runs one test of this file in a process of its own and reports how
// it ended: Xlib's default error handler exits the process.
func zChild(t *testing.T, name string) (out string, err error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+name+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), "ZZ_LINUXREVIEW1_CHILD=1")
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// HIGH. The host's window is destroyed while a view for it is being made
// (NewView returns at once; the view appears tens of milliseconds later: a
// window closed right after a pane was opened in it). The view is not in
// lx.byWin yet, so the DestroyNotify finds no view; and XReparentWindow on
// Gio's connection then fails with BadWindow naming the PARENT, which is not
// in view_linux.c's known[] (only Gio's own windows are): Xlib's default
// handler exits the process.
func TestZZLinuxReview1ParentDestroyedDuringCreation(t *testing.T) {
	zNeedDisplay(t)
	out, err := zChild(t, "TestZZLinuxReview1ChildParentDestroyedDuringCreation")
	if err != nil || !strings.Contains(out, "ZZ-SURVIVED") {
		t.Errorf("a host window destroyed while its view was being created: the process ended with %v; want it alive and every view Done with an error.\n%s", err, zTail(out))
	}
}

func zTail(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	if len(l) > 12 {
		l = l[len(l)-12:]
	}
	return strings.Join(l, "\n")
}

func TestZZLinuxReview1ChildParentDestroyedDuringCreation(t *testing.T) {
	if os.Getenv("ZZ_LINUXREVIEW1_CHILD") == "" {
		t.Skip("run by TestZZLinuxReview1ParentDestroyedDuringCreation")
	}
	zNeedDisplay(t)
	for i := range 24 {
		host := zHost(t, 40, 40)
		ed := view.NewEditor(view.NewDocument(zText, buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 13})
		v := NewView(&zprobe{Editor: ed}, ViewOptions{Parent: host})
		v.SetFrame(0, 0, 300, 200)
		time.Sleep(time.Duration(i) * 2 * time.Millisecond)
		ztDestroy(host)
		select {
		case <-v.Done():
			if v.Err() == nil {
				t.Errorf("round %d: the view ended with no error", i)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("round %d (destroyed %d ms after NewView): the view never ended; Err %v", i, i*2, v.Err())
			v.Close()
		}
	}
	fmt.Println("ZZ-SURVIVED")
}

// Sound: the host's window destroyed with a focused view in it. The process
// lives and the view ends with ErrParentClosed.
func TestZZLinuxReview1ParentDestroyedFirstSound(t *testing.T) {
	zNeedDisplay(t)
	out, err := zChild(t, "TestZZLinuxReview1ChildParentDestroyedFirst")
	if err != nil || !strings.Contains(out, "ZZ-SURVIVED") {
		t.Errorf("a host window destroyed with a focused view inside: %v\n%s", err, zTail(out))
	}
}

func TestZZLinuxReview1ChildParentDestroyedFirst(t *testing.T) {
	if os.Getenv("ZZ_LINUXREVIEW1_CHILD") == "" {
		t.Skip("run by TestZZLinuxReview1ParentDestroyedFirstSound")
	}
	zNeedDisplay(t)
	for i := range 5 {
		host := zHost(t, 40, 40)
		a := zNew(t, host, 100, 50, 400, 300)
		b := zNew(t, host, 100, 360, 400, 100)
		a.Focus()
		zWait(2*time.Second, func() bool { return ztFocus() == a.win() })
		ztDestroy(host)
		for _, v := range []*zview{a, b} {
			select {
			case <-v.Done():
				if v.Err() != ErrParentClosed {
					t.Errorf("round %d: Err %v, want ErrParentClosed", i, v.Err())
				}
			case <-time.After(5 * time.Second):
				t.Errorf("round %d: the view never ended", i)
			}
		}
	}
	// And a view in a new window still works.
	host := zHost(t, 40, 40)
	a := zNew(t, host, 100, 50, 400, 300)
	zClose(t, a)
	ztDestroy(host)
	fmt.Println("ZZ-SURVIVED")
}

// LOW (GLFW hosts are safe; any host or library that links libX11 the
// ordinary way is not: GTK, Tk, SDL, another Gio window). The XMapWindow
// defined in the executable takes the NEXT window mapped by anyone in the
// process while a view is being created (arm to Gio's map: Gio opens its
// display, compiles the keymap, measures decorations first), whatever
// connection or thread maps it. That window is reparented into the editor's
// host window and never shown; Gio's own window then maps at the root and
// the view ends with ErrGioInternals.
func TestZZLinuxReview1ArmedCaptureTakesAForeignWindow(t *testing.T) {
	zNeedDisplay(t)
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	a := zNew(t, host, 0, 0, 100, 100) // the package is initialised
	defer zClose(t, a)
	popup := ztWindowUnmapped()
	defer ztDestroy(popup)
	const id = 1 << 40 // no view has it: a creation that has not reached Gio's map yet
	ztArm(id, host)
	defer ztDisarm(id)
	ztMap(popup) // some other code of the process shows its window
	time.Sleep(100 * time.Millisecond)
	// (Under a reparenting window manager its parent is the manager's frame,
	// not the root: fixer's adjustment, the check was root-only.)
	if p := ztParent(popup); p == host || (p != ztRoot() && !ztHasWM()) || !ztViewable(popup) {
		t.Errorf("a window of another connection mapped while a view was being created: its parent is now %s, viewable %v; want it left alone (parent the root or a window manager's frame, shown)",
			zName(p, host), ztViewable(popup))
	}
}

// Keys under other layouts: what HostKey is told the key types.
func TestZZLinuxReview1LayoutChars(t *testing.T) {
	zNeedDisplay(t)
	if _, err := exec.LookPath("setxkbmap"); err != nil {
		t.Skip("no setxkbmap")
	}
	xkb := func(args ...string) {
		if out, err := exec.Command("setxkbmap", args...).CombinedOutput(); err != nil {
			t.Skipf("setxkbmap %v: %v %s", args, err, out)
		}
		time.Sleep(300 * time.Millisecond)
	}
	defer func() { ztLockGroup(0); exec.Command("setxkbmap", "-layout", "us").Run() }()
	host := zHost(t, 40, 40)
	defer ztDestroy(host)
	a := zNew(t, host, 100, 50, 400, 300)
	defer zClose(t, a)
	a.Focus()
	if !zWait(2*time.Second, func() bool { return ztFocus() == a.win() && a.Focused() }) {
		t.Fatalf("Focus: X focus %s", zName(ztFocus(), host, a))
	}
	a.setTake(func(KeyPress) bool { return true })
	last := func(code int, mods ...int) KeyPress {
		n := len(a.seen())
		for _, m := range mods {
			ztKey(m, true)
		}
		time.Sleep(50 * time.Millisecond)
		ztKey(code, true)
		ztKey(code, false)
		time.Sleep(150 * time.Millisecond)
		for i := len(mods) - 1; i >= 0; i-- {
			ztKey(mods[i], false)
		}
		time.Sleep(50 * time.Millisecond)
		for _, k := range a.seen()[n:] {
			switch k.Code { // not the modifiers' own presses
			case 54, 55, 56, 58, 59, 60, 61, 62, CodeUnknown:
			default:
				return k
			}
		}
		return KeyPress{Code: CodeUnknown, Chars: "<no key seen>"}
	}
	type want struct {
		name  string
		k     KeyPress
		chars string
		code  uint16
	}
	var ws []want
	xkb("-layout", "us,ru")
	ws = append(ws, want{"us,ru group 1, Q", last(zKeyQ), "q", 12})
	ztLockGroup(1)
	time.Sleep(200 * time.Millisecond)
	ws = append(ws, want{"us,ru group 2 (ru), Q", last(zKeyQ), "й", 12})
	ws = append(ws, want{"us,ru group 2 (ru), Ctrl+Q", last(zKeyQ, zCtrlL), "й", 12})
	ztLockGroup(0)
	xkb("-layout", "de")
	ws = append(ws, want{"de, Shift+2", last(zKey2, zShiftL), "\"", 19})
	ws = append(ws, want{"de, AltGr+Q", last(zKeyQ, zAltGr), "@", 12})
	ws = append(ws, want{"de, the key at Z (types y)", last(52), "y", 6})
	xkb("-layout", "us")
	ws = append(ws, want{"us again, Q", last(zKeyQ), "q", 12})
	for _, w := range ws {
		if w.k.Chars != w.chars || w.k.Code != w.code {
			t.Errorf("%s: HostKey saw Code %d Chars %q, want Code %d Chars %q", w.name, w.k.Code, w.k.Chars, w.code, w.chars)
		}
	}
}
