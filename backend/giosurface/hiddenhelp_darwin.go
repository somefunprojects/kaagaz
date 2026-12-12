//go:build darwin && !ios && giosurface_hidden && !giosurface_display

package giosurface

// Helpers of the hidden-host rig (hidden_darwin_test.go): a real embedded
// view, real Gio, in a host window that is never shown, in a process that
// never activates (activation policy Prohibited: no Dock icon, no menu
// bar, never frontmost). Nothing is put on the screen. Not a _test file
// because test files cannot use cgo; the build tag keeps it out of every
// normal build.

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdint.h>
#include "view_darwin.h"

static void hh_app_run(void) {
	@autoreleasepool {
		[NSApplication sharedApplication];
		[NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];
		[NSApp run];
	}
}

// hh_window_new: a host window that is never ordered in. Main thread.
static uintptr_t hh_window_new(double w, double h) {
	@autoreleasepool {
		NSWindow *win = [[NSWindow alloc] initWithContentRect:NSMakeRect(120, 120, w, h)
		                                            styleMask:(NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable)
		                                              backing:NSBackingStoreBuffered
		                                                defer:YES];
		win.releasedWhenClosed = NO;
		NSView *c = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, w, h)];
		win.contentView = c;
		return (uintptr_t)CFBridgingRetain(win);
	}
}

static int hh_window_visible(uintptr_t win) {
	@autoreleasepool {
		return ((__bridge NSWindow *)(void *)win).isVisible ? 1 : 0;
	}
}

// hh_visible_windows: windows of this process on screen (none, ever).
static int hh_visible_windows(void) {
	@autoreleasepool {
		int n = 0;
		for (NSWindow *w in NSApp.windows) {
			if (w.isVisible) {
				n++;
			}
		}
		return n;
	}
}

static int hh_app_active(void) {
	@autoreleasepool {
		return NSApp.isActive ? 1 : 0;
	}
}

static void hh_window_close(uintptr_t win) {
	@autoreleasepool {
		NSWindow *w = (__bridge_transfer NSWindow *)(void *)win;
		[w close];
		w = nil;
	}
}
*/
import "C"

func hhAppRun()                        { C.hh_app_run() }
func hhWindowNew(w, h float64) uintptr { return uintptr(C.hh_window_new(C.double(w), C.double(h))) }
func hhWindowVisible(win uintptr) bool { return C.hh_window_visible(C.uintptr_t(win)) != 0 }
func hhVisibleWindows() int            { return int(C.hh_visible_windows()) }
func hhAppActive() bool                { return C.hh_app_active() != 0 }
func hhWindowClose(win uintptr)        { C.hh_window_close(C.uintptr_t(win)) }
func hhDisplayOK() bool                { return C.dtv_display_ok() != 0 }
