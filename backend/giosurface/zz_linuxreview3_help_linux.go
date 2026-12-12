//go:build linux && !android && giosurface_xtest

package giosurface

// Review 3 of the X11 view (zz_linuxreview3_display_test.go): what the tests
// need beyond the helpers of reviews 1 and 2. Only built with the tag
// giosurface_xtest.

/*
#cgo pkg-config: x11
#include <string.h>
#include <X11/Xlib.h>

static Display *z3;
static int z3_open(void) {
	if (!z3)
		z3 = XOpenDisplay(NULL);
	return z3 != NULL;
}

// z3_delete: WM_DELETE_WINDOW to a window, the message Gio v0.10.3 sends
// itself to close its window (os_x11.go, x11Window.close: ActionClose, and
// so the end after a GPU error).
static void z3_delete(Window w) {
	if (!z3_open())
		return;
	XEvent ev;
	memset(&ev, 0, sizeof ev);
	ev.xclient.type = ClientMessage;
	ev.xclient.window = w;
	ev.xclient.message_type = XInternAtom(z3, "WM_PROTOCOLS", False);
	ev.xclient.format = 32;
	ev.xclient.data.l[0] = XInternAtom(z3, "WM_DELETE_WINDOW", False);
	ev.xclient.data.l[1] = CurrentTime;
	XSendEvent(z3, w, False, NoEventMask, &ev);
	XSync(z3, False);
}

// z3_focus2: the focus moved to a, then at once to b (one write to the
// server): a window manager that focuses the client window and then another
// window, an alt-tab away right after an activation.
static void z3_focus2(Window a, Window b) {
	if (!z3_open())
		return;
	XSetInputFocus(z3, a, RevertToParent, CurrentTime);
	XSetInputFocus(z3, b, RevertToParent, CurrentTime);
	XSync(z3, False);
}

static void z3_focus(Window a) {
	if (!z3_open())
		return;
	XSetInputFocus(z3, a, RevertToParent, CurrentTime);
	XSync(z3, False);
}
*/
import "C"

func z3Delete(w uintptr)    { C.z3_delete(C.Window(w)) }
func z3Focus2(a, b uintptr) { C.z3_focus2(C.Window(a), C.Window(b)) }
func z3Focus(a uintptr)     { C.z3_focus(C.Window(a)) }
