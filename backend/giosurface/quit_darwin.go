//go:build darwin && !ios

package giosurface

/*
#include "quit_darwin.h"
#include "quit_ask_darwin.h"
*/
import "C"

import (
	"os"
	"unsafe"

	"gioui.org/app"
)

// observeTerminate makes the application's termination (cmd-Q, the Dock's
// Quit, a logout: -[NSApplication terminate:]) call willTerminate before
// the process ends, and the person's quit ask the client first
// (mayTerminate). Gio's application delegate implements neither
// applicationShouldTerminate: nor applicationWillTerminate:, so the
// notification is the one place to hear of it; no Gio code is touched.
func observeTerminate() {
	C.dtq_observe()
	C.dtq_ask_observe()
}

// dtqMayTerminate is the person's quit asked of the client
// (applicationShouldTerminate:, quit_ask_darwin.m): 0 cancels it.
//
//export dtqMayTerminate
func dtqMayTerminate() C.int {
	if mayTerminate() {
		return 1
	}
	return 0
}

// sendQueued: AppKit's queued events from before the quit go in first,
// the later ones are kept (quit_ask_darwin.m). Main thread, eventMu free.
func sendQueued() { C.dtq_send_queued() }

// copyOut puts text on the general pasteboard for the last take, which has
// no frame to do it (a variable for the tests). Only for a window of
// Main's: without one the pasteboard is not ours to write.
var copyOut = func(text string) bool {
	if mainWindow.Load() == nil {
		return false
	}
	return C.dtq_copy((*C.char)(unsafe.Pointer(unsafe.StringData(text))), C.long(len(text))) != 0
}

// askQuit is Quit on macOS. Window.Perform would be run by the main thread
// inside the frame in hand, and close the window ahead of the keys queued
// behind that frame. The run loop gets the quit instead (quit_darwin.m).
func askQuit(*app.Window) { C.dtq_quit() }

// postWillTerminate posts the notification as AppKit does when the
// application terminates, without terminating anything: for the test of
// the path from the notification to OnClose, which needs no window.
func postWillTerminate() { C.dtq_post() }

// exitProcess is os.Exit (a variable for the tests).
var exitProcess = os.Exit

// dtqWillTerminate is the notification. With a window of Main's it does not
// go back to AppKit: after the notification -[NSApplication terminate:]
// closes every window (_deallocHardCore:) before it calls exit, and that
// teardown calls into a Gio window whose client is closed (the hang of
// 2026-11-22: the key window's focus loss). So the close path exits here,
// as it does after the window's close button. A process with no window of
// Main's (the host of an embedded view) is left to end as it will.
//
//export dtqWillTerminate
func dtqWillTerminate() {
	if mainCloser.Load() == nil {
		return
	}
	C.dtq_take_queued()
	willTerminate()
	exitProcess(0)
}
