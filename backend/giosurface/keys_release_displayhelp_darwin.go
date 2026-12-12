//go:build darwin && !ios && giosurface_display

package giosurface

// Helper for TestDisplayKeysReleaseMeasure: a key going down (or
// repeating) or up, and Command going down or up, posted on the
// application's queue as AppKit gets real ones (postEvent:atStart:), so
// each passes the key hook's local monitor and -[NSApplication sendEvent:]
// as a person's would. Test code: the build tag keeps it out of every
// normal build (a _test file cannot use cgo).

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdint.h>
#include <stdlib.h>

// kr_key: kind 0 down, 1 a repeat of a held key, 2 up; mod: 0 none, 1
// Command held, 2 Control held.
static void kr_key(uintptr_t win, const char *chars, unsigned short code, int kind, int mod) {
	@autoreleasepool {
		NSWindow *w = (__bridge NSWindow *)(void *)win;
		NSString *s = [NSString stringWithUTF8String:chars];
		NSEvent *e = [NSEvent keyEventWithType:(kind == 2 ? NSEventTypeKeyUp : NSEventTypeKeyDown)
		                              location:NSZeroPoint
		                         modifierFlags:(mod == 1 ? NSEventModifierFlagCommand : mod == 2 ? NSEventModifierFlagControl : 0)
		                             timestamp:[[NSProcessInfo processInfo] systemUptime]
		                          windowNumber:w.windowNumber
		                               context:nil
		                            characters:s
		           charactersIgnoringModifiers:s
		                             isARepeat:(kind == 1)
		                               keyCode:code];
		[NSApp postEvent:e atStart:NO];
	}
}

// kr_cmd: Command (ctrl 0, keyCode 55) or Control (ctrl 1, keyCode 59)
// going down or up (flagsChanged).
static void kr_cmd(uintptr_t win, int down, int ctrl) {
	@autoreleasepool {
		NSWindow *w = (__bridge NSWindow *)(void *)win;
		NSEvent *e = [NSEvent keyEventWithType:NSEventTypeFlagsChanged
		                              location:NSZeroPoint
		                         modifierFlags:(!down ? 0 : ctrl ? NSEventModifierFlagControl : NSEventModifierFlagCommand)
		                             timestamp:[[NSProcessInfo processInfo] systemUptime]
		                          windowNumber:w.windowNumber
		                               context:nil
		                            characters:@""
		           charactersIgnoringModifiers:@""
		                             isARepeat:NO
		                               keyCode:(ctrl ? 59 : 55)];
		[NSApp postEvent:e atStart:NO];
	}
}
*/
import "C"

import "unsafe"

const (
	krDown   = 0
	krRepeat = 1
	krUp     = 2
)

// krKey: main thread. mod: 0 none, 1 Command, 2 Control.
func krKey(win uintptr, chars string, code uint16, kind, mod int) {
	cs := C.CString(chars)
	defer C.free(unsafe.Pointer(cs))
	C.kr_key(C.uintptr_t(win), cs, C.ushort(code), C.int(kind), C.int(mod))
}

// krCmd: main thread. Command, or Control when ctrl is set.
func krCmd(win uintptr, down, ctrl bool) {
	var d, c C.int
	if down {
		d = 1
	}
	if ctrl {
		c = 1
	}
	C.kr_cmd(C.uintptr_t(win), d, c)
}
