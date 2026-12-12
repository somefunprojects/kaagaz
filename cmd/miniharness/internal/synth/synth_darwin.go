// Package synth is the self-test's hands and eyes on macOS: it posts
// synthesized clicks and keys to the window's event queue (so they pass
// the editor's key hook, as real ones do) and reads the editor views'
// frames. Main thread only (inside fyne.DoAndWait). Test rig, not product.
package synth

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework CoreGraphics
#include <stdint.h>
#include <stdlib.h>
int synth_views(uintptr_t win, double *out, int max);
double synth_content_width(uintptr_t win);
void synth_click(uintptr_t win, double x, double y);
void synth_key(uintptr_t win, const char *chars, unsigned short code, unsigned long mods);
int synth_key_info(uintptr_t win, char *buf, int n);
int synth_screen_locked(void);
*/
import "C"

import "unsafe"

// Modifier flags (NSEventModifierFlags).
const (
	Shift   = 1 << 17
	Control = 1 << 18
	Option  = 1 << 19
	Command = 1 << 20
)

// View is an editor view in the window: frame in points from the content
// view's top left.
type View struct {
	X, Y, W, H float64
	Hidden     bool
}

// Views lists the editor (Gio) views inside the window's content view.
func Views(win uintptr) []View {
	var buf [16 * 5]C.double
	n := int(C.synth_views(C.uintptr_t(win), &buf[0], 16))
	out := make([]View, n)
	for i := range out {
		b := buf[i*5:]
		out[i] = View{float64(b[0]), float64(b[1]), float64(b[2]), float64(b[3]), b[4] != 0}
	}
	return out
}

// ContentWidth is the content view's width in points.
func ContentWidth(win uintptr) float64 { return float64(C.synth_content_width(C.uintptr_t(win))) }

// Click posts a left click at x, y (points from the content view's top left).
func Click(win uintptr, x, y float64) { C.synth_click(C.uintptr_t(win), C.double(x), C.double(y)) }

// Key posts a key press and release.
func Key(win uintptr, chars string, code uint16, mods uint64) {
	cs := C.CString(chars)
	defer C.free(unsafe.Pointer(cs))
	C.synth_key(C.uintptr_t(win), cs, C.ushort(code), C.ulong(mods))
}

// KeyInfo reports whether win is the key window and the class of its first
// responder ("nil" if none): why keys do or do not reach the editor.
func KeyInfo(win uintptr) (key bool, responder string) {
	var buf [128]C.char
	k := C.synth_key_info(C.uintptr_t(win), &buf[0], C.int(len(buf)))
	return k != 0, C.GoString(&buf[0])
}

// ScreenLocked reports whether the console session's screen is locked.
func ScreenLocked() bool { return C.synth_screen_locked() != 0 }

// Elsewhere: not on macOS (the self-test's other application would be a
// process of its own); the check that needs it is skipped.
func Elsewhere() (closeIt func(), ok bool) { return func() {}, false }
