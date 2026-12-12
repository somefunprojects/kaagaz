//go:build linux && !android

package fyneembed

/*
#cgo pkg-config: x11
#include <X11/Xlib.h>

static Display *fyneembed_dpy;
static XErrorHandler fyneembed_prev;

// An error on this connection (a window gone between two calls: the
// focus window of another application) must not end the process, as
// Xlib's default handler would. Errors of other connections go on to the
// handler that was there before.
static int fyneembed_error(Display *d, XErrorEvent *e) {
	if (d == fyneembed_dpy)
		return 0;
	return fyneembed_prev ? fyneembed_prev(d, e) : 0;
}

static Display *dpy(void) {
	if (!fyneembed_dpy) {
		fyneembed_dpy = XOpenDisplay(NULL);
		if (fyneembed_dpy)
			fyneembed_prev = XSetErrorHandler(fyneembed_error);
	}
	return fyneembed_dpy;
}

static int fyneembed_width(Window w) {
	Display *d = dpy();
	XWindowAttributes a;
	if (!d || !XGetWindowAttributes(d, w, &a))
		return 0;
	return a.width;
}
*/
import "C"

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"

	"github.com/somefunprojects/kaagaz/embed"
)

// x11Window is the host's X11 window behind a Fyne window (GLFW on X11;
// on a Wayland session the harness runs Fyne on XWayland: FYNE_PLATFORM=x11).
// Main thread only.
type x11Window struct{ w fyne.Window }

func newNative(w fyne.Window) native { return x11Window{w} }

// handle is the X11 window id, or 0 before the window is shown, after it
// closed, or when Fyne does not run on X11 (then the pane shows its
// placeholder).
func (x x11Window) handle() uintptr {
	live := findLiveWindow(x.w)
	if live == nil {
		return 0
	}
	nw, ok := live.(driver.NativeWindow)
	if !ok {
		nw, ok = x.w.(driver.NativeWindow)
	}
	if !ok {
		return 0
	}
	var h uintptr
	nw.RunNative(func(ctx any) {
		if xc, ok := ctx.(driver.X11WindowContext); ok {
			h = xc.WindowHandle
		}
	})
	return h
}

// contentWidth is the window's width in pixels: an X11 view's points.
func (x x11Window) contentWidth() float32 {
	if h := x.handle(); h != 0 {
		return float32(C.fyneembed_width(C.Window(h)))
	}
	return 0
}

// isKey asks the view's own rule (embed.WindowActive): the X focus is in
// the window, or, with no window manager, nobody has the keyboard. Under a
// window manager (XWayland's too) None or the root is another window's
// keyboard, a Wayland window or an empty workspace: the window is away.
func (x x11Window) isKey() bool {
	if h := x.handle(); h != 0 {
		return embed.WindowActive(h)
	}
	return false
}

func (x11Window) x11() bool { return true }

// layoutChar: the key's layout is not asked on X11 (the view hands over
// Chars with Shift applied); keyName falls back to the US layout.
func layoutChar(uint16) (string, bool) { return "", false }
