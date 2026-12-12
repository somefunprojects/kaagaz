//go:build darwin && !ios && giosurface_display

package giosurface

// Helper for TestDisplayKeyMonitorMeasure: the test's own AppKit local
// monitor (key-down, key-up, flags-changed; every event passed on
// unchanged), key events posted on the app's queue or through the window
// server, and Gio's standalone window found. Test code only.

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework ApplicationServices
#import <AppKit/AppKit.h>
#include <stdint.h>
#include <stdlib.h>

static id kmMon;
static NSMutableArray<NSString *> *kmRecs;

static NSString *kmMods(NSEventModifierFlags f) {
	NSMutableArray *a = [NSMutableArray array];
	if (f & NSEventModifierFlagCommand) [a addObject:@"cmd"];
	if (f & NSEventModifierFlagControl) [a addObject:@"ctrl"];
	if (f & NSEventModifierFlagShift) [a addObject:@"shift"];
	if (f & NSEventModifierFlagOption) [a addObject:@"opt"];
	return a.count ? [a componentsJoinedByString:@"+"] : @"-";
}

static void km_install(void) {
	kmRecs = [NSMutableArray array];
	kmMon = [NSEvent addLocalMonitorForEventsMatchingMask:(NSEventMaskKeyDown | NSEventMaskKeyUp | NSEventMaskFlagsChanged)
	                                              handler:^NSEvent *(NSEvent *e) {
		NSString *r;
		if (e.type == NSEventTypeFlagsChanged) {
			r = [NSString stringWithFormat:@"F #%d %@", e.keyCode, kmMods(e.modifierFlags)];
		} else {
			NSString *k = e.type == NSEventTypeKeyUp ? @"U" : e.isARepeat ? @"R" : @"D";
			NSString *c = e.charactersIgnoringModifiers ?: @"";
			if ([c isEqualToString:@"\r"]) c = @"enter";
			r = [NSString stringWithFormat:@"%@ %@#%d %@", k, c, e.keyCode, kmMods(e.modifierFlags)];
		}
		[kmRecs addObject:r];
		return e;
	}];
}

static int km_remove(void) {
	if (kmMon == nil) return 0;
	[NSEvent removeMonitor:kmMon];
	kmMon = nil;
	return 1;
}

// km_take: the records since the last take, one per line (malloc'd).
static char *km_take(void) {
	NSString *s = [kmRecs componentsJoinedByString:@"\n"];
	[kmRecs removeAllObjects];
	return strdup(s.UTF8String);
}

// km_ns: type 0 down, 1 down with isARepeat, 2 up, 3 flags-changed.
static void km_ns(uintptr_t win, const char *chars, unsigned short code, int type, unsigned long flags) {
	NSWindow *w = (__bridge NSWindow *)(void *)win;
	NSString *s = [NSString stringWithUTF8String:chars];
	NSEvent *e = [NSEvent keyEventWithType:(type == 3 ? NSEventTypeFlagsChanged : type == 2 ? NSEventTypeKeyUp : NSEventTypeKeyDown)
	                              location:NSZeroPoint modifierFlags:flags
	                             timestamp:[[NSProcessInfo processInfo] systemUptime]
	                          windowNumber:w.windowNumber context:nil characters:s
	           charactersIgnoringModifiers:s isARepeat:(type == 1) keyCode:code];
	[NSApp postEvent:e atStart:NO];
}

static int km_can_post(void) { return CGPreflightPostEventAccess() ? 1 : 0; }

// km_cg: a key (or a modifier: flags-changed) through the window server's
// HID tap, as the keyboard driver posts one.
static void km_cg(unsigned short code, int down, int isMod, unsigned long flags) {
	CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
	CGEventRef e = CGEventCreateKeyboardEvent(src, code, down);
	if (isMod) CGEventSetType(e, kCGEventFlagsChanged);
	CGEventSetFlags(e, (CGEventFlags)flags);
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
	if (src) CFRelease(src);
}

// km_gio_window: Run's window, made key, with the delegate gio_main would
// have given it (the display tests' TestMain owns the main thread instead).
static id kmDel;
static uintptr_t km_gio_window(void) {
	for (NSWindow *w in NSApp.windows) {
		if ([NSStringFromClass([w.contentView class]) isEqualToString:@"GioView"]) {
			if (w.delegate == nil) {
				kmDel = [[NSClassFromString(@"GioWindowDelegate") alloc] init];
				w.delegate = kmDel;
			}
			[NSApp activateIgnoringOtherApps:YES];
			[w makeKeyAndOrderFront:nil];
			return (uintptr_t)(__bridge void *)w;
		}
	}
	return 0;
}
*/
import "C"

import (
	"strings"
	"unsafe"
)

// All main thread.
func kmInstall()           { C.km_install() }
func kmRemove() bool       { return C.km_remove() != 0 }
func kmCanPost() bool      { return C.km_can_post() != 0 }
func kmGioWindow() uintptr { return uintptr(C.km_gio_window()) }
func kmCG(code uint16, down, mod bool, flags uint64) {
	C.km_cg(C.ushort(code), kmB(down), kmB(mod), C.ulong(flags))
}

func kmTake() []string {
	cs := C.km_take()
	defer C.free(unsafe.Pointer(cs))
	if s := C.GoString(cs); s != "" {
		return strings.Split(s, "\n")
	}
	return nil
}

func kmNS(win uintptr, chars string, code uint16, typ int, flags uint64) {
	cs := C.CString(chars)
	defer C.free(unsafe.Pointer(cs))
	C.km_ns(C.uintptr_t(win), cs, C.ushort(code), C.int(typ), C.ulong(flags))
}

func kmB(b bool) C.int {
	if b {
		return 1
	}
	return 0
}
