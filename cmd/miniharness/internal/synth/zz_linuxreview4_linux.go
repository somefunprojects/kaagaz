//go:build linux && !android

package synth

// Linux review 4: a mouse drag for the self-test (zz_linuxreview4_selftest.go
// in cmd/miniharness). Its own connection, so it may be called off the main
// thread and Fyne handles each step before the next.

/*
#cgo pkg-config: x11 xtst
#include <X11/Xlib.h>
#include <X11/extensions/XTest.h>

static Display *zz4_dpy;

static int zz4_open(void) {
	if (!zz4_dpy)
		zz4_dpy = XOpenDisplay(NULL);
	return zz4_dpy != NULL;
}

static void zz4_move(Window win, int x, int y) {
	int rx, ry;
	Window child;
	XTranslateCoordinates(zz4_dpy, win, DefaultRootWindow(zz4_dpy), x, y, &rx, &ry, &child);
	XTestFakeMotionEvent(zz4_dpy, -1, rx, ry, CurrentTime);
	XSync(zz4_dpy, False);
}

static void zz4_button(int down) {
	XTestFakeButtonEvent(zz4_dpy, 1, down ? True : False, CurrentTime);
	XSync(zz4_dpy, False);
}
*/
import "C"

import "time"

// Drag presses the left button at x0, y0 (pixels from the window's top
// left), moves to x1, y1 in steps and releases there. false: not done.
func Drag(win uintptr, x0, y0, x1, y1 float64) bool {
	if C.zz4_open() == 0 {
		return false
	}
	C.zz4_move(C.Window(win), C.int(x0), C.int(y0))
	time.Sleep(50 * time.Millisecond)
	C.zz4_button(1)
	time.Sleep(50 * time.Millisecond)
	const steps = 8
	for i := 1; i <= steps; i++ {
		f := float64(i) / steps
		C.zz4_move(C.Window(win), C.int(x0+(x1-x0)*f), C.int(y0+(y1-y0)*f))
		time.Sleep(30 * time.Millisecond)
	}
	C.zz4_button(0)
	time.Sleep(50 * time.Millisecond)
	return true
}
