//go:build darwin && !ios && giosurface_display

package giosurface

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework CoreGraphics
#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <objc/message.h>
#import <objc/runtime.h>
#include <stdint.h>
#include "displayhelp_darwin.h"

static NSWindow *HW(uintptr_t p) { return (__bridge NSWindow *)(void *)p; }

static int hydroDepth;
static int hydroMaxDepth;
static NSTrackingArea *hydroHostTrackArea;

static void hydroForwardMouseMoved(id self, SEL _cmd, NSEvent *e) {
	NSView *v = (NSView *)self;
	struct objc_super sup = {v, [v superclass]};
	((void (*)(struct objc_super *, SEL, NSEvent *))objc_msgSendSuper)(&sup, _cmd, e);

	hydroDepth++;
	if (hydroDepth > hydroMaxDepth) {
		hydroMaxDepth = hydroDepth;
	}
	NSResponder *fr = v.window.firstResponder;
	if (fr != v && [fr isKindOfClass:[NSView class]] && hydroDepth < 4) {
		[(NSView *)fr mouseMoved:e];
	}
	hydroDepth--;
}

static uintptr_t hydro_window_with_forwarding_host(double w, double h) {
	@autoreleasepool {
		static Class cls;
		if (cls == Nil) {
			Class base = NSClassFromString(@"DTHostView");
			cls = objc_allocateClassPair(base, "HydroForwardHostView", 0);
			class_addMethod(cls, @selector(mouseMoved:), (IMP)hydroForwardMouseMoved, "v@:@");
			objc_registerClassPair(cls);
		}
		uintptr_t win = dth_window_new(w, h);
		NSWindow *nw = HW(win);
		NSView *c = [[cls alloc] initWithFrame:NSMakeRect(0, 0, w, h)];
		nw.contentView = c;
		[nw makeFirstResponder:c];
		return win;
	}
}

static void hydro_reset_probes(void) {
	hydroDepth = 0;
	hydroMaxDepth = 0;
}

static int hydro_max_depth(void) {
	return hydroMaxDepth;
}

static void hydro_add_host_move_tracking(uintptr_t win) {
	@autoreleasepool {
		NSView *c = HW(win).contentView;
		if (hydroHostTrackArea != nil) {
			[c removeTrackingArea:hydroHostTrackArea];
			hydroHostTrackArea = nil;
		}
		hydroHostTrackArea = [[NSTrackingArea alloc]
		    initWithRect:NSZeroRect
		         options:(NSTrackingMouseMoved | NSTrackingMouseEnteredAndExited |
		                  NSTrackingActiveInKeyWindow | NSTrackingInVisibleRect)
		           owner:c
		        userInfo:nil];
		[c addTrackingArea:hydroHostTrackArea];
	}
}

static void hydro_remove_host_move_tracking(uintptr_t win) {
	@autoreleasepool {
		if (hydroHostTrackArea != nil) {
			[HW(win).contentView removeTrackingArea:hydroHostTrackArea];
			hydroHostTrackArea = nil;
		}
	}
}

// Post a real NSEventTypeMouseMoved via NSApp + warp cursor so AppKit routes
// both tracking areas and firstResponder.
static void hydro_post_move(uintptr_t win, double x, double y) {
	@autoreleasepool {
		NSWindow *w = HW(win);
		NSView *c = w.contentView;
		NSPoint wp = [c convertPoint:NSMakePoint(x, c.isFlipped ? y : c.bounds.size.height - y) toView:nil];
		NSPoint sp = [w convertPointToScreen:wp];
		CGFloat mainH = NSScreen.screens[0].frame.size.height;
		CGWarpMouseCursorPosition(CGPointMake(sp.x, mainH - sp.y));
		NSEvent *e = [NSEvent mouseEventWithType:NSEventTypeMouseMoved
		                                location:wp
		                           modifierFlags:0
		                               timestamp:[[NSProcessInfo processInfo] systemUptime]
		                            windowNumber:w.windowNumber
		                                 context:nil
		                             eventNumber:0
		                              clickCount:0
		                                pressure:0];
		[NSApp postEvent:e atStart:NO];
	}
}

static void hydro_set_pointing_cursor(void) {
	[NSCursor.pointingHandCursor set];
}

static int hydro_cursor_is_pointing(void) {
	return [NSCursor.currentCursor isEqual:NSCursor.pointingHandCursor] ? 1 : 0;
}

static int hydro_cursor_is_ibeam(void) {
	return [NSCursor.currentCursor isEqual:NSCursor.IBeamCursor] ? 1 : 0;
}
*/
import "C"

func hydroWindowForwardingHost(w, h float64) uintptr {
	return uintptr(C.hydro_window_with_forwarding_host(C.double(w), C.double(h)))
}

func hydroResetProbes()                       { C.hydro_reset_probes() }
func hydroMaxDepth() int                      { return int(C.hydro_max_depth()) }
func hydroAddHostMoveTracking(win uintptr)    { C.hydro_add_host_move_tracking(C.uintptr_t(win)) }
func hydroRemoveHostMoveTracking(win uintptr) { C.hydro_remove_host_move_tracking(C.uintptr_t(win)) }
func hydroPostMove(win uintptr, x, y float64) {
	C.hydro_post_move(C.uintptr_t(win), C.double(x), C.double(y))
}
func hydroSetPointingCursor()     { C.hydro_set_pointing_cursor() }
func hydroCursorIsPointing() bool { return C.hydro_cursor_is_pointing() != 0 }
func hydroCursorIsIBeam() bool    { return C.hydro_cursor_is_ibeam() != 0 }
