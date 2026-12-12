//go:build darwin && !ios && giosurface_display

package giosurface

// Go side of the display self-test's helper (displayhelp_darwin.m). It is
// not a _test file because test files cannot use cgo; the build tag keeps
// it out of every normal build.

/*
#include <stdlib.h>
#include "displayhelp_darwin.h"
#include "view_darwin.h"
*/
import "C"

import "unsafe"

const (
	dthShift = 1 << 17
	dthCtrl  = 1 << 18
	dthCmd   = 1 << 20
)

func dthAppRun()            { C.dth_app_run() }
func dthAppStop()           { C.dth_app_stop() }
func dthScreenLocked() bool { return C.dth_screen_locked() != 0 }
func dthDisplayOK() bool    { return C.dtv_display_ok() != 0 }
func dthIsMain() bool       { return C.dtv_is_main() != 0 }

// Everything below: main thread.

func dthWindowNew(w, h float64) uintptr { return uintptr(C.dth_window_new(C.double(w), C.double(h))) }
func dthWindowClose(win uintptr)        { C.dth_window_close(C.uintptr_t(win)) }
func dthWindowResize(win uintptr, w, h float64) {
	C.dth_window_resize(C.uintptr_t(win), C.double(w), C.double(h))
}
func dthWindowCount() int              { return int(C.dth_window_count()) }
func dthVisibleWindows() int           { return int(C.dth_visible_windows()) }
func dthIsKey(win uintptr) bool        { return C.dth_is_key(C.uintptr_t(win)) != 0 }
func dthFakeBackingChange(win uintptr) { C.dth_fake_backing_change(C.uintptr_t(win)) }
func dthWindowRC(win uintptr) int      { return int(C.dth_window_rc(C.uintptr_t(win))) }
func dthWindowCountOurs() int          { return int(C.dth_window_count_ours()) }
func dthWindowsMark()                  { C.dth_windows_mark() }
func dthWindowsNew(ours bool) int {
	o := 0
	if ours {
		o = 1
	}
	return int(C.dth_windows_new(C.int(o)))
}
func dthControlShow() uintptr { return uintptr(C.dth_control_show()) }
func dthControlEnd(win uintptr, drop bool) {
	var d C.int
	if drop {
		d = 1
	}
	C.dth_control_end(C.uintptr_t(win), d)
}

func dthStealKey() uintptr                  { return uintptr(C.dth_steal_key()) }
func dthGiveKeyBack(win, other uintptr)     { C.dth_give_key_back(C.uintptr_t(win), C.uintptr_t(other)) }
func dthFirstResponder(win uintptr) uintptr { return uintptr(C.dth_first_responder(C.uintptr_t(win))) }
func dthContentView(win uintptr) uintptr    { return uintptr(C.dth_content_view(C.uintptr_t(win))) }
func dthHostFocus(win uintptr)              { C.dth_host_focus(C.uintptr_t(win)) }
func dthViewHidden(view uintptr) bool       { return C.dth_view_hidden(C.uintptr_t(view)) != 0 }

func dthFakeKey(win uintptr, key bool) {
	var k C.int
	if key {
		k = 1
	}
	C.dth_fake_key(C.uintptr_t(win), k)
}

type hostKeys struct{ downs, ups, lastDown, lastUp int }

func dthHostKeys(win uintptr) hostKeys {
	var d, u, ld, lu C.int
	C.dth_host_keys(C.uintptr_t(win), &d, &u, &ld, &lu)
	return hostKeys{int(d), int(u), int(ld), int(lu)}
}

func dthViewFrame(win, view uintptr) (r [4]float64) {
	var o [4]C.double
	C.dth_view_frame(C.uintptr_t(win), C.uintptr_t(view), &o[0])
	for i := range o {
		r[i] = float64(o[i])
	}
	return
}

// dthScales: window backing scale, layer contentsScale, drawable w, h.
func dthScales(win, view uintptr) (r [4]float64) {
	var o [4]C.double
	C.dth_scales(C.uintptr_t(win), C.uintptr_t(view), &o[0])
	for i := range o {
		r[i] = float64(o[i])
	}
	return
}

// dthKey posts a key-down and its key-up.
func dthKey(win uintptr, chars string, code uint16, mods uint64) {
	cs := C.CString(chars)
	defer C.free(unsafe.Pointer(cs))
	C.dth_send_key(C.uintptr_t(win), cs, C.ushort(code), C.ulong(mods), 0)
	C.dth_send_key(C.uintptr_t(win), cs, C.ushort(code), C.ulong(mods), 1)
}

func dthClick(win, view uintptr, x, y float64) {
	C.dth_send_click(C.uintptr_t(win), C.uintptr_t(view), C.double(x), C.double(y))
}

func dthMouse(win uintptr, kind int, x, y float64) {
	C.dth_send_mouse(C.uintptr_t(win), C.int(kind), C.double(x), C.double(y))
}
func dthHostEnters(win uintptr) (enters, exits int) {
	var e, x C.int
	C.dth_host_enters(C.uintptr_t(win), &e, &x)
	return int(e), int(x)
}

func dthHostMoves(win uintptr) (moves, drags int, x, y float64) {
	var m, d C.int
	var cx, cy C.double
	C.dth_host_moves(C.uintptr_t(win), &m, &d, &cx, &cy)
	return int(m), int(d), float64(cx), float64(cy)
}
func dthWindowCursorHost(w, h float64) uintptr {
	return uintptr(C.dth_window_cursor_host(C.double(w), C.double(h)))
}
func dthWarp(win uintptr, x, y float64) { C.dth_warp(C.uintptr_t(win), C.double(x), C.double(y)) }
func dthCursorKind() int                { return int(C.dth_cursor_kind()) }
func dthMovesOutInstalled() bool        { return C.dtv_moves_out_installed() != 0 }

func dthScroll(win, view uintptr, x, y float64, dy int) {
	C.dth_send_scroll(C.uintptr_t(win), C.uintptr_t(view), C.double(x), C.double(y), C.int(dy))
}

func dthSetMarked(view uintptr, text string, sel int) bool {
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	return C.dth_set_marked(C.uintptr_t(view), cs, C.int(sel)) != 0
}

func dthInsert(view uintptr, text string) bool {
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	return C.dth_insert(C.uintptr_t(view), cs) != 0
}

func dthCaretRect(view uintptr) (caret, viewRect [4]float64) {
	var r, v [4]C.double
	C.dth_caret_rect(C.uintptr_t(view), &r[0], &v[0])
	for i := range 4 {
		caret[i], viewRect[i] = float64(r[i]), float64(v[i])
	}
	return
}

func dthPasteboardGet() (string, bool) {
	cs := C.dth_pasteboard_get()
	if cs == nil {
		return "", false
	}
	defer C.free(unsafe.Pointer(cs))
	return C.GoString(cs), true
}

func dthPasteboardSet(s string, ok bool) {
	if !ok {
		C.dth_pasteboard_set(nil)
		return
	}
	cs := C.CString(s)
	defer C.free(unsafe.Pointer(cs))
	C.dth_pasteboard_set(cs)
}

func dthPasteboardOnlyOther() bool { return C.dth_pasteboard_only_other() != 0 }

// nativePtr is the address of v's native view, 0 before it exists.
func nativePtr(v *View) uintptr {
	views.Lock()
	defer views.Unlock()
	for p, o := range views.byPtr {
		if o == v {
			return p
		}
	}
	return 0
}

func liveViewRecords() int {
	views.Lock()
	defer views.Unlock()
	return len(views.byID) + len(views.byPtr)
}
