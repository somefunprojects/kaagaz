package fyneembed

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework Carbon
#include <stdint.h>
double fyneembed_content_width(uintptr_t win);
int fyneembed_is_key(uintptr_t win);
int fyneembed_layout_char(uint16_t code, char *buf, int n);
*/
import "C"

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"
)

// macWindow is the host's NSWindow behind a Fyne window. Main thread only.
type macWindow struct{ w fyne.Window }

func newNative(w fyne.Window) native { return macWindow{w} }

func (m macWindow) nativeWin() (driver.NativeWindow, bool) {
	live := findLiveWindow(m.w)
	if live == nil {
		return nil, false
	}
	if nw, ok := live.(driver.NativeWindow); ok {
		return nw, true
	}
	nw, ok := m.w.(driver.NativeWindow)
	return nw, ok
}

// handle is the NSWindow*, or 0 before the window is shown and after it
// closed. It is read again every time: the pointer must not outlive the
// window.
func (m macWindow) handle() uintptr {
	nw, ok := m.nativeWin()
	if !ok {
		return 0
	}
	var h uintptr
	nw.RunNative(func(ctx any) {
		if mc, ok := ctx.(driver.MacWindowContext); ok {
			h = mc.NSWindow
		}
	})
	return h
}

func (m macWindow) contentWidth() float32 {
	nw, ok := m.nativeWin()
	if !ok {
		return 0
	}
	var w float32
	nw.RunNative(func(ctx any) {
		if mc, ok := ctx.(driver.MacWindowContext); ok && mc.NSWindow != 0 {
			w = float32(C.fyneembed_content_width(C.uintptr_t(mc.NSWindow)))
		}
	})
	return w
}

// x11: AppKit keeps the window key while the view is first responder,
// and gives the view its backing scale itself.
func (macWindow) x11() bool { return false }

func (m macWindow) isKey() bool {
	nw, ok := m.nativeWin()
	if !ok {
		return false
	}
	var key bool
	nw.RunNative(func(ctx any) {
		if mc, ok := ctx.(driver.MacWindowContext); ok && mc.NSWindow != 0 {
			key = C.fyneembed_is_key(C.uintptr_t(mc.NSWindow)) != 0
		}
	})
	return key
}

// layoutChar is what the key with macOS virtual key code code types on the
// current keyboard layout without modifiers (what Fyne names it by), or
// false if the layout cannot be asked: off the main thread (the text input
// APIs are main-thread only), or a layout without key data.
func layoutChar(code uint16) (string, bool) {
	var buf [16]C.char
	n := C.fyneembed_layout_char(C.uint16_t(code), &buf[0], C.int(len(buf)))
	if n < 0 {
		return "", false
	}
	return C.GoStringN(&buf[0], n), true
}
