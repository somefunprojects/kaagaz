//go:build darwin && !ios && giosurface_display

package giosurface

// Helper for TestDisplayTold*: a local monitor that stamps every key event
// with a counter as AppKit takes it off the queue (main thread), a window
// laid over another, and the keyboard layout (input source) switched and
// put back. Test code only.

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework Carbon
#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
#include <stdint.h>
#include <stdlib.h>

static id tkMon;
static long tkSeq;
static NSMutableArray<NSString *> *tkRecs;

static void tk_install(void) {
	tkRecs = [NSMutableArray array];
	tkMon = [NSEvent addLocalMonitorForEventsMatchingMask:(NSEventMaskKeyDown | NSEventMaskKeyUp | NSEventMaskFlagsChanged)
	                                              handler:^NSEvent *(NSEvent *e) {
		long n = __atomic_add_fetch(&tkSeq, 1, __ATOMIC_SEQ_CST);
		NSString *t = e.type == NSEventTypeFlagsChanged ? @"F" : e.type == NSEventTypeKeyUp ? @"U" : e.isARepeat ? @"R" : @"D";
		NSMutableString *hex = [NSMutableString string];
		NSString *c = e.type == NSEventTypeFlagsChanged ? @"" : (e.charactersIgnoringModifiers ?: @"");
		for (const char *p = c.UTF8String; p && *p; p++) [hex appendFormat:@"%02x", (unsigned char)*p];
		[tkRecs addObject:[NSString stringWithFormat:@"%ld %@ %d %lu %@", n, t, e.keyCode, (unsigned long)(e.modifierFlags & 0x1F0000), hex]];
		return e;
	}];
}
static void tk_remove(void) { if (tkMon) [NSEvent removeMonitor:tkMon]; tkMon = nil; }
static long tk_seq(void) { return __atomic_load_n(&tkSeq, __ATOMIC_SEQ_CST); }
static char *tk_take(void) {
	NSString *s = [tkRecs componentsJoinedByString:@"\n"];
	[tkRecs removeAllObjects];
	return strdup(s.UTF8String);
}

// tk_cover: a window over win's frame, ordered front without taking key.
static uintptr_t tk_cover(uintptr_t win) {
	NSWindow *w = (__bridge NSWindow *)(void *)win;
	NSWindow *o = [[NSWindow alloc] initWithContentRect:w.frame styleMask:NSWindowStyleMaskBorderless backing:NSBackingStoreBuffered defer:NO];
	o.releasedWhenClosed = NO;
	o.level = NSFloatingWindowLevel;
	[o orderFront:nil];
	return (uintptr_t)CFBridgingRetain(o);
}
static void tk_uncover(uintptr_t o) { NSWindow *w = (__bridge_transfer NSWindow *)(void *)o; [w close]; }

static char *tk_source(void) {
	TISInputSourceRef s = TISCopyCurrentKeyboardInputSource();
	NSString *id = (__bridge NSString *)TISGetInputSourceProperty(s, kTISPropertyInputSourceID);
	char *r = strdup(id.UTF8String);
	CFRelease(s);
	return r;
}

// tk_select makes the layout named id current, enabling it first if it is
// not enabled: 0 not found, 1 selected, 2 selected and enabled by us.
static int tk_select(const char *cid, int disable) {
	NSDictionary *f = @{(__bridge NSString *)kTISPropertyInputSourceID: @(cid)};
	NSArray *l = CFBridgingRelease(TISCreateInputSourceList((__bridge CFDictionaryRef)f, true));
	if (l.count == 0) return 0;
	TISInputSourceRef s = (__bridge TISInputSourceRef)l[0];
	if (disable) return TISDisableInputSource(s) == noErr;
	int out = 1;
	if (![(__bridge NSNumber *)TISGetInputSourceProperty(s, kTISPropertyInputSourceIsEnabled) boolValue]) {
		if (TISEnableInputSource(s) != noErr) return 0;
		out = 2;
	}
	return TISSelectInputSource(s) == noErr ? out : 0;
}
*/
import "C"

import (
	"strings"
	"unsafe"
)

func tkInstall() { C.tk_install() }
func tkRemove()  { C.tk_remove() }
func tkSeq() int { return int(C.tk_seq()) }
func tkTake() []string {
	cs := C.tk_take()
	defer C.free(unsafe.Pointer(cs))
	if s := C.GoString(cs); s != "" {
		return strings.Split(s, "\n")
	}
	return nil
}
func tkCover(win uintptr) uintptr { return uintptr(C.tk_cover(C.uintptr_t(win))) }
func tkUncover(o uintptr)         { C.tk_uncover(C.uintptr_t(o)) }
func tkSource() string {
	cs := C.tk_source()
	defer C.free(unsafe.Pointer(cs))
	return C.GoString(cs)
}
func tkSelect(id string, disable bool) int {
	cs := C.CString(id)
	defer C.free(unsafe.Pointer(cs))
	return int(C.tk_select(cs, kmB(disable)))
}
