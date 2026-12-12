//go:build linux && !android && giosurface_xtest

package giosurface

// Review 1 of the X11 view (zz_linuxreview1_display_test.go): the test's own
// X connection, standing for the host (a top-level window that selects keys,
// as GLFW's does) and for the user (XTest). Only built with the tag
// giosurface_xtest; cgo cannot live in a _test file.

/*
#cgo pkg-config: x11 xtst
#include <string.h>
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/XKBlib.h>
#include <X11/extensions/XTest.h>
#include "view_linux.h"

static Display *zt;
static XErrorHandler zt_prev;

static int zt_error(Display *d, XErrorEvent *e) {
	if (d == zt)
		return 0;
	return zt_prev ? zt_prev(d, e) : 0;
}

static int zt_open(void) {
	if (!zt) {
		zt = XOpenDisplay(NULL);
		if (zt)
			zt_prev = XSetErrorHandler(zt_error);
	}
	return zt != NULL;
}

// zt_window: a mapped top-level that selects keys and focus, as a host's.
static Window zt_window(int x, int y, int w, int h) {
	XSetWindowAttributes a;
	a.event_mask = KeyPressMask | KeyReleaseMask | FocusChangeMask | StructureNotifyMask;
	a.background_pixel = 0x303030;
	Window win = XCreateWindow(zt, DefaultRootWindow(zt), x, y, w, h, 0, CopyFromParent, InputOutput,
				   CopyFromParent, CWEventMask | CWBackPixel, &a);
	XSizeHints sh;
	memset(&sh, 0, sizeof sh);
	sh.flags = USPosition | USSize;
	sh.x = x; sh.y = y; sh.width = w; sh.height = h;
	XSetWMNormalHints(zt, win, &sh);
	XWMHints wh;
	memset(&wh, 0, sizeof wh);
	wh.flags = InputHint;
	wh.input = True;
	XSetWMHints(zt, win, &wh);
	XMapWindow(zt, win); // the executable's XMapWindow: nothing is armed here
	XSync(zt, False);
	return win;
}

// zt_window_unmapped: a top-level created and not mapped.
static Window zt_window_unmapped(void) {
	Window win = XCreateSimpleWindow(zt, DefaultRootWindow(zt), 10, 10, 50, 50, 0, 0, 0);
	XSync(zt, False);
	return win;
}

// zt_map: what any code of the process linked to libX11 does to show a window.
static void zt_map(Window w) {
	XMapWindow(zt, w);
	XSync(zt, False);
}

static void zt_destroy(Window w) {
	XDestroyWindow(zt, w);
	XSync(zt, False);
}

static void zt_unmap(Window w) {
	XUnmapWindow(zt, w);
	XSync(zt, False);
}

static Window zt_focus(void) {
	Window f;
	int revert;
	XGetInputFocus(zt, &f, &revert);
	return f;
}

static void zt_setfocus(Window w) {
	XSetInputFocus(zt, w, RevertToPointerRoot, CurrentTime);
	XSync(zt, False);
}

// zt_grab_focus: what a window manager's alt-tab does: the keyboard grabbed,
// the focus given to w during the grab, the grab released.
static int zt_grab_focus(Window w) {
	int r = XGrabKeyboard(zt, DefaultRootWindow(zt), False, GrabModeAsync, GrabModeAsync, CurrentTime);
	XSetInputFocus(zt, w, RevertToPointerRoot, CurrentTime);
	XUngrabKeyboard(zt, CurrentTime);
	XSync(zt, False);
	return r == GrabSuccess;
}

static Window zt_parent(Window w) {
	Window root, parent = 0, *kids = NULL;
	unsigned int n;
	if (!XQueryTree(zt, w, &root, &parent, &kids, &n))
		return 0;
	if (kids)
		XFree(kids);
	return parent;
}

static Window zt_root(void) { return DefaultRootWindow(zt); }

static int zt_children(Window w, Window *out, int max) {
	Window root, parent, *kids = NULL;
	unsigned int n = 0;
	if (!XQueryTree(zt, w, &root, &parent, &kids, &n))
		return -1;
	for (unsigned int i = 0; i < n && (int)i < max; i++)
		out[i] = kids[i];
	if (kids)
		XFree(kids);
	return (int)n;
}

static int zt_viewable(Window w) {
	XWindowAttributes a;
	if (!XGetWindowAttributes(zt, w, &a))
		return 0;
	return a.map_state == IsViewable;
}

// zt_click: the pointer to (x, y) of win, button 1 pressed and released.
static void zt_click(Window win, int x, int y) {
	int rx, ry;
	Window child;
	XTranslateCoordinates(zt, win, DefaultRootWindow(zt), x, y, &rx, &ry, &child);
	XTestFakeMotionEvent(zt, -1, rx, ry, CurrentTime);
	XSync(zt, False);
	XTestFakeButtonEvent(zt, 1, True, CurrentTime);
	XTestFakeButtonEvent(zt, 1, False, CurrentTime);
	XSync(zt, False);
}

static void zt_pointer(Window win, int x, int y) {
	int rx, ry;
	Window child;
	XTranslateCoordinates(zt, win, DefaultRootWindow(zt), x, y, &rx, &ry, &child);
	XTestFakeMotionEvent(zt, -1, rx, ry, CurrentTime);
	XSync(zt, False);
}

static void zt_key(int keycode, int down) {
	XTestFakeKeyEvent(zt, keycode, down, CurrentTime);
	XSync(zt, False);
}

static int zt_keycode(KeySym s) { return XKeysymToKeycode(zt, s); }

static void zt_lock_group(int g) {
	XkbLockGroup(zt, XkbUseCoreKbd, g);
	XSync(zt, False);
}

// zt_keys: the key presses and releases the test's connection got on win
// since the last call (what a host that selects keys on its window reads).
static void zt_keys(Window win, int *press, int *release) {
	XSync(zt, False);
	XEvent ev;
	*press = *release = 0;
	while (XCheckWindowEvent(zt, win, KeyPressMask | KeyReleaseMask, &ev)) {
		if (ev.type == KeyPress)
			(*press)++;
		else
			(*release)++;
	}
}

// zt_activate: _NET_ACTIVE_WINDOW, as a pager asks a window manager.
static void zt_activate(Window w) {
	XEvent ev;
	memset(&ev, 0, sizeof ev);
	ev.xclient.type = ClientMessage;
	ev.xclient.window = w;
	ev.xclient.message_type = XInternAtom(zt, "_NET_ACTIVE_WINDOW", False);
	ev.xclient.format = 32;
	ev.xclient.data.l[0] = 2;
	XSendEvent(zt, DefaultRootWindow(zt), False, SubstructureNotifyMask | SubstructureRedirectMask, &ev);
	XSync(zt, False);
}

static int zt_has_wm(void) {
	Atom a = XInternAtom(zt, "_NET_SUPPORTING_WM_CHECK", False), type;
	int fmt;
	unsigned long n, left;
	unsigned char *data = NULL;
	if (XGetWindowProperty(zt, DefaultRootWindow(zt), a, 0, 1, False, AnyPropertyType, &type, &fmt, &n, &left, &data) != Success)
		return 0;
	if (data)
		XFree(data);
	return n > 0;
}

// zt_arm: a view's creation is under way (view_linux.go arms the capture
// before it starts Gio's window).
static void zt_arm(unsigned long id, Window parent) { dtx_arm(id, parent); }
static void zt_disarm(unsigned long id) { dtx_disarm(id); }
*/
import "C"

import (
	"runtime"
	"sync"
)

func ztOpen() bool { return C.zt_open() != 0 }
func ztWindow(x, y, w, h int) uintptr {
	return uintptr(C.zt_window(C.int(x), C.int(y), C.int(w), C.int(h)))
}
func ztWindowUnmapped() uintptr     { return uintptr(C.zt_window_unmapped()) }
func ztMap(w uintptr)               { C.zt_map(C.Window(w)) }
func ztDestroy(w uintptr)           { C.zt_destroy(C.Window(w)) }
func ztUnmap(w uintptr)             { C.zt_unmap(C.Window(w)) }
func ztFocus() uintptr              { return uintptr(C.zt_focus()) }
func ztSetFocus(w uintptr)          { C.zt_setfocus(C.Window(w)) }
func ztGrabFocus(w uintptr) bool    { return C.zt_grab_focus(C.Window(w)) != 0 }
func ztParent(w uintptr) uintptr    { return uintptr(C.zt_parent(C.Window(w))) }
func ztRoot() uintptr               { return uintptr(C.zt_root()) }
func ztViewable(w uintptr) bool     { return C.zt_viewable(C.Window(w)) != 0 }
func ztClick(w uintptr, x, y int)   { C.zt_click(C.Window(w), C.int(x), C.int(y)) }
func ztPointer(w uintptr, x, y int) { C.zt_pointer(C.Window(w), C.int(x), C.int(y)) }
func ztKey(code int, down bool) {
	d := C.int(0)
	if down {
		d = 1
	}
	C.zt_key(C.int(code), d)
}
func ztKeycode(sym uint) int { return int(C.zt_keycode(C.KeySym(sym))) }
func ztLockGroup(g int)      { C.zt_lock_group(C.int(g)) }
func ztKeys(w uintptr) (press, release int) {
	var p, r C.int
	C.zt_keys(C.Window(w), &p, &r)
	return int(p), int(r)
}
func ztActivate(w uintptr) { C.zt_activate(C.Window(w)) }
func ztHasWM() bool        { return C.zt_has_wm() != 0 }
func ztChildren(w uintptr) []uintptr {
	var out [64]C.Window
	n := int(C.zt_children(C.Window(w), &out[0], 64))
	var r []uintptr
	for i := 0; i < n && i < 64; i++ {
		r = append(r, uintptr(out[i]))
	}
	return r
}

// ztArm: a view's creation is under way. The capture is armed for the
// thread that makes Gio's window (view_linux.go locks the view's goroutine
// to it), so the arm is made, and held, on a thread of its own, as a view's
// goroutine does; ztDisarm ends it there. (Fixer, review 2 #6: the capture
// became per thread; arming on the test's own thread would make the test's
// later X calls the view's.)
var ztArms sync.Map // id -> chan struct{}

func ztArm(id uint64, parent uintptr) {
	armed, stop := make(chan struct{}), make(chan struct{})
	ztArms.Store(id, stop)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		C.zt_arm(C.ulong(id), C.Window(parent))
		close(armed)
		<-stop
		C.zt_disarm(C.ulong(id))
		close(stop)
	}()
	<-armed
}

func ztDisarm(id uint64) {
	if c, ok := ztArms.LoadAndDelete(id); ok {
		stop := c.(chan struct{})
		stop <- struct{}{}
		<-stop
	}
}
