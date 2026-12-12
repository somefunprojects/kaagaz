//go:build linux && !android && giosurface_xtest

package giosurface

// Review 2 of the X11 view (zz_linuxreview2_display_test.go): what the tests
// need beyond review 1's helper. Only built with the tag giosurface_xtest.

/*
#cgo pkg-config: x11
#include <string.h>
#include <X11/Xlib.h>
#include <X11/Xutil.h>

// What GLFW 3.4 does around a call whose X error it wants to read
// (x11_init.c, _glfwGrabErrorHandlerX11 / _glfwReleaseErrorHandlerX11): its
// own handler in, the one that was there back.
static XErrorHandler z2_saved;
static int z2_glfwlike(Display *d, XErrorEvent *e) { return 0; }
static void z2_grab(void) { z2_saved = XSetErrorHandler(z2_glfwlike); }
static void z2_release(void) { XSetErrorHandler(z2_saved); }

// z2_foreign: what a library of the process that links libX11 the ordinary
// way does when it starts: its own display, its first top-level, shown.
static Display *z2f;
static Window z2_foreign(void) {
	z2f = XOpenDisplay(NULL);
	if (!z2f)
		return 0;
	XSetWindowAttributes a;
	a.background_pixel = 0x804020;
	Window w = XCreateWindow(z2f, DefaultRootWindow(z2f), 500, 300, 120, 90, 0, CopyFromParent,
				 InputOutput, CopyFromParent, CWBackPixel, &a);
	XMapWindow(z2f, w);
	XSync(z2f, False);
	return w;
}
static void z2_foreign_close(void) {
	if (z2f)
		XCloseDisplay(z2f);
	z2f = NULL;
}

// z2_iconify: what a host's "minimize" asks of the window manager.
static Display *z2c;
static void z2_iconify(Window w) {
	if (!z2c)
		z2c = XOpenDisplay(NULL);
	XIconifyWindow(z2c, w, DefaultScreen(z2c));
	XSync(z2c, False);
}
*/
import "C"

func z2Grab()             { C.z2_grab() }
func z2Release()          { C.z2_release() }
func z2Foreign() uintptr  { return uintptr(C.z2_foreign()) }
func z2ForeignClose()     { C.z2_foreign_close() }
func z2Iconify(w uintptr) { C.z2_iconify(C.Window(w)) }
