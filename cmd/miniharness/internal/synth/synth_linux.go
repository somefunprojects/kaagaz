//go:build linux && !android

// Package synth is the self-test's hands and eyes on X11: XTest clicks and
// keys go through the X server as real ones do (to the window under the
// pointer, to the focus window), so they pass the editor view's key hook;
// the editor views are read as the child windows of the host's window.
// Main thread only (inside fyne.DoAndWait). Test rig, not product.
//
// The same API as on macOS: key codes are macOS virtual key codes and
// modifier flags NSEvent's, translated here. Command is pressed as Ctrl,
// the shortcut key on Linux (the editor's cmd-S is ctrl-S there, and the
// harness's host shortcuts use fyne.KeyModifierShortcutDefault).
package synth

/*
#cgo pkg-config: x11 xtst
#include <stdlib.h>
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/keysym.h>
#include <X11/extensions/XTest.h>

static Display *synth_dpy;
static XErrorHandler synth_prev;

static int synth_error(Display *d, XErrorEvent *e) {
	if (d == synth_dpy)
		return 0;
	return synth_prev ? synth_prev(d, e) : 0;
}

static Display *dpy(void) {
	if (!synth_dpy) {
		synth_dpy = XOpenDisplay(NULL);
		if (synth_dpy)
			synth_prev = XSetErrorHandler(synth_error);
	}
	return synth_dpy;
}

// synth_views writes x, y, w, h, hidden of each child of win.
static int synth_views(Window win, double *out, int max) {
	Display *d = dpy();
	Window root, parent, *kids = NULL;
	unsigned int n = 0;
	if (!d || !XQueryTree(d, win, &root, &parent, &kids, &n))
		return 0;
	int k = 0;
	for (unsigned int i = 0; i < n && k < max; i++) {
		XWindowAttributes a;
		if (!XGetWindowAttributes(d, kids[i], &a))
			continue;
		out[k * 5 + 0] = a.x;
		out[k * 5 + 1] = a.y;
		out[k * 5 + 2] = a.width;
		out[k * 5 + 3] = a.height;
		out[k * 5 + 4] = a.map_state != IsViewable;
		k++;
	}
	if (kids)
		XFree(kids);
	return k;
}

static double synth_width(Window win) {
	Display *d = dpy();
	XWindowAttributes a;
	if (!d || !XGetWindowAttributes(d, win, &a))
		return 0;
	return a.width;
}

static void synth_click(Window win, int x, int y) {
	Display *d = dpy();
	if (!d)
		return;
	int rx, ry;
	Window child;
	XTranslateCoordinates(d, win, DefaultRootWindow(d), x, y, &rx, &ry, &child);
	XTestFakeMotionEvent(d, -1, rx, ry, CurrentTime);
	XSync(d, False);
	XTestFakeButtonEvent(d, 1, True, CurrentTime);
	XTestFakeButtonEvent(d, 1, False, CurrentTime);
	XSync(d, False);
}

static void synth_keysym(KeySym sym, int down) {
	Display *d = dpy();
	KeyCode c = XKeysymToKeycode(d, sym);
	if (c)
		XTestFakeKeyEvent(d, c, down, CurrentTime);
}

static void synth_key(KeySym sym, int shift, int ctrl, int alt) {
	Display *d = dpy();
	if (!d)
		return;
	if (shift) synth_keysym(XK_Shift_L, 1);
	if (ctrl) synth_keysym(XK_Control_L, 1);
	if (alt) synth_keysym(XK_Alt_L, 1);
	synth_keysym(sym, 1);
	synth_keysym(sym, 0);
	if (alt) synth_keysym(XK_Alt_L, 0);
	if (ctrl) synth_keysym(XK_Control_L, 0);
	if (shift) synth_keysym(XK_Shift_L, 0);
	XSync(d, False);
}

// synth_focus: 0 elsewhere, 1 win, 2 a child of win, 3 PointerRoot/None.
static int synth_focus(Window win, Window *f) {
	Display *d = dpy();
	int revert;
	if (!d)
		return 0;
	XGetInputFocus(d, f, &revert);
	if (*f == PointerRoot || *f == None)
		return 3;
	if (*f == win)
		return 1;
	Window root, parent, *kids = NULL;
	unsigned int n;
	if (XQueryTree(d, *f, &root, &parent, &kids, &n)) {
		if (kids)
			XFree(kids);
		if (parent == win)
			return 2;
	}
	return 0;
}

// synth_elsewhere: a small window of another client (this connection)
// in the screen's bottom-right corner, given the keyboard by the window
// manager as a pager asks (_NET_ACTIVE_WINDOW). 0 without a window
// manager (nothing would give the keyboard back on a click).
static Window synth_elsewhere(void) {
	Display *d = dpy();
	if (!d)
		return 0;
	Window root = DefaultRootWindow(d);
	Atom check = XInternAtom(d, "_NET_SUPPORTING_WM_CHECK", False);
	Atom type;
	int format;
	unsigned long n, after;
	unsigned char *prop = NULL;
	if (XGetWindowProperty(d, root, check, 0, 1, False, AnyPropertyType, &type, &format, &n, &after, &prop) != Success || !prop || n == 0) {
		if (prop)
			XFree(prop);
		return 0;
	}
	XFree(prop);
	int sw = DisplayWidth(d, DefaultScreen(d)), sh = DisplayHeight(d, DefaultScreen(d));
	Window w = XCreateSimpleWindow(d, root, sw - 80, sh - 80, 60, 60, 0, 0, 0);
	XSizeHints hints = {0};
	hints.flags = USPosition | USSize;
	hints.x = sw - 80, hints.y = sh - 80, hints.width = 60, hints.height = 60;
	XSetWMNormalHints(d, w, &hints);
	XStoreName(d, w, "synth-elsewhere");
	XMapRaised(d, w);
	XSync(d, False);
	return w;
}

static void synth_activate(Window w) {
	Display *d = dpy();
	XEvent e = {0};
	e.xclient.type = ClientMessage;
	e.xclient.window = w;
	e.xclient.message_type = XInternAtom(d, "_NET_ACTIVE_WINDOW", False);
	e.xclient.format = 32;
	e.xclient.data.l[0] = 2; // a pager: the window manager does as asked
	e.xclient.data.l[1] = CurrentTime;
	XSendEvent(d, DefaultRootWindow(d), False, SubstructureRedirectMask | SubstructureNotifyMask, &e);
	XSync(d, False);
}

static int synth_has_focus(Window w) {
	Display *d = dpy();
	Window f;
	int revert;
	XGetInputFocus(d, &f, &revert);
	return f == w;
}

static void synth_destroy(Window w) {
	Display *d = dpy();
	XDestroyWindow(d, w);
	XSync(d, False);
}
*/
import "C"

import (
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/embed"
)

// Modifier flags (NSEventModifierFlags), as on macOS.
const (
	Shift   = 1 << 17
	Control = 1 << 18
	Option  = 1 << 19
	Command = 1 << 20
)

// View is an editor view in the window: frame in pixels (an X11 view's
// points) from the window's top left.
type View struct {
	X, Y, W, H float64
	Hidden     bool
}

// Views lists the child windows of the host's window: the editor views.
func Views(win uintptr) []View {
	var buf [16 * 5]C.double
	n := int(C.synth_views(C.Window(win), &buf[0], 16))
	out := make([]View, n)
	for i := range out {
		b := buf[i*5:]
		out[i] = View{float64(b[0]), float64(b[1]), float64(b[2]), float64(b[3]), b[4] != 0}
	}
	return out
}

// ContentWidth is the window's width in pixels.
func ContentWidth(win uintptr) float64 { return float64(C.synth_width(C.Window(win))) }

// Click moves the pointer to x, y (pixels from the window's top left) and
// clicks the left button there.
func Click(win uintptr, x, y float64) { C.synth_click(C.Window(win), C.int(x), C.int(y)) }

// keysyms of the macOS virtual key codes the self-test types.
var keysyms = map[uint16]C.KeySym{
	48: C.XK_Tab, 36: C.XK_Return, 76: C.XK_KP_Enter, 53: C.XK_Escape, 51: C.XK_BackSpace,
	123: C.XK_Left, 124: C.XK_Right, 125: C.XK_Down, 126: C.XK_Up,
	115: C.XK_Home, 119: C.XK_End,
}

// Key presses and releases a key, its modifiers around it. chars names the
// key when it is one printable character (its Latin-1 keysym); otherwise
// code does (keysyms).
func Key(win uintptr, chars string, code uint16, mods uint64) {
	sym, ok := keysyms[code]
	if !ok {
		r, n := utf8.DecodeRuneInString(chars)
		if n == 0 || n != len(chars) || r < 0x20 || r > 0xff {
			panic(fmt.Sprintf("synth: no keysym for code %d chars %q", code, chars))
		}
		sym = C.KeySym(r)
	}
	b := func(f uint64) C.int {
		if mods&f != 0 {
			return 1
		}
		return 0
	}
	C.synth_key(sym, b(Shift), b(Control|Command), b(Option))
}

// KeyInfo reports whether the window has the keyboard and which window
// does: why keys do or do not reach the editor.
func KeyInfo(win uintptr) (key bool, responder string) {
	var f C.Window
	switch C.synth_focus(C.Window(win), &f) {
	case 1:
		return true, "host window"
	case 2:
		return true, fmt.Sprintf("child 0x%x (a view)", uintptr(f))
	case 3:
		// Nobody's keyboard: the window is active only without a window
		// manager (the view's own rule, embed.WindowActive).
		if embed.WindowActive(win) {
			return true, "PointerRoot/None (no window manager)"
		}
		return false, "PointerRoot/None (another window's: a window manager is running)"
	}
	return false, fmt.Sprintf("0x%x (another window)", uintptr(f))
}

// ScreenLocked: no lock screen to ask about under X11.
func ScreenLocked() bool { return false }

// Elsewhere gives the keyboard to a small window of another client, as a
// person switching to another application does, and returns what closes
// it. ok false without a window manager (then a click gives no window the
// keyboard back) or when the window manager did not give it the keyboard.
func Elsewhere() (closeIt func(), ok bool) {
	w := C.synth_elsewhere()
	if w == 0 {
		return func() {}, false
	}
	closeIt = func() { C.synth_destroy(w) }
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		C.synth_activate(w)
		time.Sleep(100 * time.Millisecond)
		if C.synth_has_focus(w) != 0 {
			return closeIt, true
		}
	}
	return closeIt, false
}
