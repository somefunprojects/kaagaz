//go:build darwin && !ios && giosurface_display

// Test helper for the display self-test: a bare AppKit host window (no
// toolkit), synthesized events sent to it, and the calls an input method
// makes, made directly. Nothing here needs a permission.

#import <AppKit/AppKit.h>
#import <QuartzCore/QuartzCore.h>
#include "displayhelp_darwin.h"

// The host's content view: takes the keyboard like a GLFW content view,
// and counts the keys it is given.
@interface DTHostView : NSView
@property int downs, ups, lastDown, lastUp;
@property int moves, drags; // mouseMoved: and mouseDragged: it was sent
@property int enters, exits; // mouseEntered: and mouseExited: (its tracking areas)
@property NSPoint lastMove; // the last move's place, from the top left
@end
@implementation DTHostView
- (BOOL)acceptsFirstResponder {
	return YES;
}
- (void)keyDown:(NSEvent *)e {
	self.downs++;
	self.lastDown = e.keyCode;
}
- (void)keyUp:(NSEvent *)e {
	self.ups++;
	self.lastUp = e.keyCode;
}
- (void)mouseDown:(NSEvent *)e {
}
- (void)mouseMoved:(NSEvent *)e {
	self.moves++;
	NSPoint p = [self convertPoint:e.locationInWindow fromView:nil];
	self.lastMove = NSMakePoint(p.x, self.isFlipped ? p.y : self.bounds.size.height - p.y);
}
- (void)mouseDragged:(NSEvent *)e {
	self.drags++;
}
- (void)mouseEntered:(NSEvent *)e {
	self.enters++;
	[super mouseEntered:e];
}
- (void)mouseExited:(NSEvent *)e {
	self.exits++;
	[super mouseExited:e];
}
- (void)drawRect:(NSRect)r {
	[[NSColor colorWithCalibratedWhite:0.2 alpha:1] setFill];
	NSRectFill(r);
}
@end

static NSWindow *W(uintptr_t p) {
	return (__bridge NSWindow *)(void *)p;
}
static NSView *V(uintptr_t p) {
	return (__bridge NSView *)(void *)p;
}

void dth_app_run(void) {
	@autoreleasepool {
		[NSApplication sharedApplication];
		[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
		[NSApp run];
	}
}

void dth_app_stop(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp stop:nil];
		// stop: takes effect after the next event.
		NSEvent *e = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
		                                location:NSZeroPoint
		                           modifierFlags:0
		                               timestamp:0
		                            windowNumber:0
		                                 context:nil
		                                 subtype:0
		                                   data1:0
		                                   data2:0];
		[NSApp postEvent:e atStart:YES];
	});
}

int dth_screen_locked(void) {
	CFDictionaryRef d = CGSessionCopyCurrentDictionary();
	if (d == NULL) {
		return 1; // no window server session
	}
	int locked = 0;
	CFTypeRef v = CFDictionaryGetValue(d, CFSTR("CGSSessionScreenIsLocked"));
	if (v != NULL && CFGetTypeID(v) == CFBooleanGetTypeID() && CFBooleanGetValue(v)) {
		locked = 1;
	}
	CFRelease(d);
	return locked;
}

uintptr_t dth_window_new(double w, double h) {
	@autoreleasepool {
		NSWindow *win = [[NSWindow alloc] initWithContentRect:NSMakeRect(120, 120, w, h)
		                                            styleMask:(NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
		                                                       NSWindowStyleMaskResizable)
		                                              backing:NSBackingStoreBuffered
		                                                defer:NO];
		win.releasedWhenClosed = NO;
		win.title = @"giosurface display self-test";
		win.acceptsMouseMovedEvents = YES;
		DTHostView *c = [[DTHostView alloc] initWithFrame:NSMakeRect(0, 0, w, h)];
		win.contentView = c;
		[win makeFirstResponder:c];
		[NSApp activateIgnoringOtherApps:YES];
		[win makeKeyAndOrderFront:nil];
		return (uintptr_t)CFBridgingRetain(win);
	}
}

void dth_window_close(uintptr_t win) {
	@autoreleasepool {
		NSWindow *w = (__bridge_transfer NSWindow *)(void *)win;
		[w close];
		w = nil;
	}
}

void dth_window_resize(uintptr_t win, double w, double h) {
	@autoreleasepool {
		[W(win) setContentSize:NSMakeSize(w, h)];
	}
}

int dth_window_count(void) {
	@autoreleasepool {
		return (int)NSApp.windows.count;
	}
}

int dth_visible_windows(void) {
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

int dth_is_key(uintptr_t win) {
	return W(win).isKeyWindow ? 1 : 0;
}

// dth_fake_key posts the notification AppKit posts when the window becomes
// or stops being key, for a test run in which the application cannot be
// made active (started from an agent, not by a person).
void dth_fake_key(uintptr_t win, int key) {
	@autoreleasepool {
		[[NSNotificationCenter defaultCenter]
		    postNotificationName:(key ? NSWindowDidBecomeKeyNotification : NSWindowDidResignKeyNotification)
		                  object:W(win)];
	}
}

// dth_window_rc is the retain count of the window at this address if it is
// still among the application's windows, else -1 (freed). The address is
// only compared until it is found.
long dth_window_rc(uintptr_t ptr) {
	@autoreleasepool {
		for (NSWindow *w in NSApp.windows) {
			if ((uintptr_t)(__bridge void *)w == ptr) {
				return (long)CFGetRetainCount((__bridge CFTypeRef)w);
			}
		}
		return -1;
	}
}

// dth_window_count_ours counts the application's windows without the
// system's: a window whose class comes from neither AppKit nor this binary
// (TextInputUI's TUINSWindow, made when a text input client becomes active
// in a key window) is not the test's, the host's or Gio's.
static BOOL dthOurs(NSWindow *w) {
	NSBundle *b = [NSBundle bundleForClass:[w class]];
	return b == [NSBundle bundleForClass:[NSWindow class]] || b == [NSBundle mainBundle];
}

int dth_window_count_ours(void) {
	@autoreleasepool {
		int n = 0;
		for (NSWindow *w in NSApp.windows) {
			if (dthOurs(w)) {
				n++;
			}
		}
		return n;
	}
}

// dth_windows_mark notes the application's windows now, held weakly;
// dth_windows_new counts those made since (ours: without the system's). A
// window an earlier test closed, which AppKit may drop from NSApp.windows
// at any time, is then never counted, whenever it goes.
static NSHashTable *dthMarked;

void dth_windows_mark(void) {
	@autoreleasepool {
		dthMarked = [NSHashTable weakObjectsHashTable];
		for (NSWindow *w in NSApp.windows) {
			[dthMarked addObject:w];
		}
	}
}

int dth_windows_new(int ours) {
	@autoreleasepool {
		int n = 0;
		for (NSWindow *w in NSApp.windows) {
			if (![dthMarked containsObject:w] && (!ours || dthOurs(w))) {
				n++;
			}
		}
		return n;
	}
}

// dth_control_show shows a plain window (key) and returns it, retained;
// dth_control_end closes it (drop: orders it out without -close, as
// zz2_window_drop) and drops it. A window that has been on screen can stay
// alive after that for AppKit's own reasons: the control, shown for as long
// as the test's windows were, is the yardstick for them (dth_window_rc).
uintptr_t dth_control_show(void) {
	@autoreleasepool {
		NSWindow *o = [[NSWindow alloc] initWithContentRect:NSMakeRect(60, 60, 160, 80)
		                                          styleMask:NSWindowStyleMaskTitled
		                                            backing:NSBackingStoreBuffered
		                                              defer:NO];
		o.releasedWhenClosed = NO;
		o.title = @"giosurface display self-test: control";
		[o makeKeyAndOrderFront:nil];
		return (uintptr_t)CFBridgingRetain(o);
	}
}

void dth_control_end(uintptr_t win, int drop) {
	@autoreleasepool {
		NSWindow *o = (__bridge_transfer NSWindow *)(void *)win;
		if (drop) {
			[o orderOut:nil];
		} else {
			[o close];
		}
		o = nil;
	}
}

// dth_steal_key makes another window of the application key, as a person
// clicking it would: the host window really resigns key. The other window
// is returned; dth_give_key_back makes the host key again and closes it.
uintptr_t dth_steal_key(void) {
	@autoreleasepool {
		NSWindow *o = [[NSWindow alloc] initWithContentRect:NSMakeRect(40, 40, 160, 80)
		                                          styleMask:NSWindowStyleMaskTitled
		                                            backing:NSBackingStoreBuffered
		                                              defer:NO];
		o.releasedWhenClosed = NO;
		o.title = @"giosurface display self-test: another window";
		[o makeKeyAndOrderFront:nil];
		return (uintptr_t)CFBridgingRetain(o);
	}
}

void dth_give_key_back(uintptr_t win, uintptr_t other) {
	@autoreleasepool {
		[W(win) makeKeyAndOrderFront:nil];
		NSWindow *o = (__bridge_transfer NSWindow *)(void *)other;
		[o close];
		o = nil;
	}
}

void dth_fake_backing_change(uintptr_t win) {
	@autoreleasepool {
		[[NSNotificationCenter defaultCenter] postNotificationName:NSWindowDidChangeBackingPropertiesNotification
		                                                    object:W(win)];
	}
}

uintptr_t dth_first_responder(uintptr_t win) {
	return (uintptr_t)(__bridge void *)W(win).firstResponder;
}

uintptr_t dth_content_view(uintptr_t win) {
	return (uintptr_t)(__bridge void *)W(win).contentView;
}

void dth_host_focus(uintptr_t win) {
	@autoreleasepool {
		[W(win) makeFirstResponder:W(win).contentView];
	}
}

void dth_host_keys(uintptr_t win, int *downs, int *ups, int *lastDown, int *lastUp) {
	DTHostView *c = (DTHostView *)W(win).contentView;
	*downs = c.downs;
	*ups = c.ups;
	*lastDown = c.lastDown;
	*lastUp = c.lastUp;
}

// out: x, y, w, h in points from the content view's top left.
void dth_view_frame(uintptr_t win, uintptr_t view, double *out) {
	@autoreleasepool {
		NSView *c = W(win).contentView;
		NSView *v = V(view);
		NSRect r = [v convertRect:v.bounds toView:c];
		out[0] = r.origin.x;
		out[1] = c.isFlipped ? r.origin.y : c.bounds.size.height - r.origin.y - r.size.height;
		out[2] = r.size.width;
		out[3] = r.size.height;
	}
}

int dth_view_hidden(uintptr_t view) {
	return V(view).isHidden ? 1 : 0;
}

// out: window backing scale, layer contentsScale, drawable w, h.
void dth_scales(uintptr_t win, uintptr_t view, double *out) {
	@autoreleasepool {
		CALayer *l = V(view).layer;
		out[0] = W(win).backingScaleFactor;
		out[1] = l.contentsScale;
		out[2] = out[3] = 0;
		if ([l isKindOfClass:[CAMetalLayer class]]) {
			CGSize s = ((CAMetalLayer *)l).drawableSize;
			out[2] = s.width;
			out[3] = s.height;
		}
	}
}

// dth_send_key puts a key event on the application's queue, where real key
// presses arrive: it passes the key hook (a local event monitor), then goes
// to the window's first responder. It does not go through the input method
// server.
void dth_send_key(uintptr_t win, const char *chars, unsigned short code, unsigned long mods, int up) {
	@autoreleasepool {
		NSString *s = [NSString stringWithUTF8String:chars];
		NSEvent *e = [NSEvent keyEventWithType:(up ? NSEventTypeKeyUp : NSEventTypeKeyDown)
		                              location:NSZeroPoint
		                         modifierFlags:mods
		                             timestamp:[[NSProcessInfo processInfo] systemUptime]
		                          windowNumber:W(win).windowNumber
		                               context:nil
		                            characters:s
		           charactersIgnoringModifiers:s
		                             isARepeat:NO
		                               keyCode:code];
		[NSApp postEvent:e atStart:NO];
	}
}

static NSPoint toWindow(NSView *v, double x, double y) {
	// x, y: points from the view's top left.
	NSPoint p = NSMakePoint(x, v.isFlipped ? y : v.bounds.size.height - y);
	return [v convertPoint:p toView:nil];
}

void dth_send_click(uintptr_t win, uintptr_t view, double x, double y) {
	@autoreleasepool {
		NSWindow *w = W(win);
		NSView *v = view ? V(view) : w.contentView;
		NSPoint p = toWindow(v, x, y);
		for (int up = 0; up < 2; up++) {
			NSEvent *e = [NSEvent mouseEventWithType:(up ? NSEventTypeLeftMouseUp : NSEventTypeLeftMouseDown)
			                                location:p
			                           modifierFlags:0
			                               timestamp:[[NSProcessInfo processInfo] systemUptime]
			                            windowNumber:w.windowNumber
			                                 context:nil
			                             eventNumber:0
			                              clickCount:1
			                                pressure:up ? 0 : 1];
			[w sendEvent:e];
		}
	}
}

void dth_send_scroll(uintptr_t win, uintptr_t view, double x, double y, int dy) {
	@autoreleasepool {
		NSWindow *w = W(win);
		NSPoint p = toWindow(V(view), x, y);
		CGFloat mainH = NSScreen.screens[0].frame.size.height;
		CGEventRef ce = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitPixel, 1, dy);
		// A synthesized wheel event has no window, so AppKit reports its
		// screen location as locationInWindow. Put it at the screen point
		// whose bottom-left coordinates equal the window point wanted
		// (spikes/embed, archived).
		CGEventSetLocation(ce, CGPointMake(p.x, mainH - p.y));
		CGEventSetIntegerValueField(ce, kCGMouseEventWindowUnderMousePointer, w.windowNumber);
		CGEventSetIntegerValueField(ce, kCGMouseEventWindowUnderMousePointerThatCanHandleThisEvent, w.windowNumber);
		NSEvent *e = [NSEvent eventWithCGEvent:ce];
		CFRelease(ce);
		[w sendEvent:e];
	}
}

int dth_set_marked(uintptr_t view, const char *text, int selLoc) {
	@autoreleasepool {
		NSView<NSTextInputClient> *v = (NSView<NSTextInputClient> *)V(view);
		NSString *s = [NSString stringWithUTF8String:text];
		[v setMarkedText:s selectedRange:NSMakeRange(selLoc, 0) replacementRange:NSMakeRange(NSNotFound, 0)];
		return [v hasMarkedText];
	}
}

int dth_insert(uintptr_t view, const char *text) {
	@autoreleasepool {
		NSView<NSTextInputClient> *v = (NSView<NSTextInputClient> *)V(view);
		[v insertText:[NSString stringWithUTF8String:text] replacementRange:NSMakeRange(NSNotFound, 0)];
		return [v hasMarkedText];
	}
}

// r: firstRectForCharacterRange of the selection; vr: the view; both in
// screen points.
void dth_caret_rect(uintptr_t view, double *r, double *vr) {
	@autoreleasepool {
		NSView<NSTextInputClient> *v = (NSView<NSTextInputClient> *)V(view);
		NSRange sel = [v selectedRange];
		NSRange actual; // Gio writes through this pointer without a NULL check
		NSRect c = [v firstRectForCharacterRange:NSMakeRange(sel.location, 0) actualRange:&actual];
		NSRect vv = [v.window convertRectToScreen:[v convertRect:v.bounds toView:nil]];
		r[0] = c.origin.x; r[1] = c.origin.y; r[2] = c.size.width; r[3] = c.size.height;
		vr[0] = vv.origin.x; vr[1] = vv.origin.y; vr[2] = vv.size.width; vr[3] = vv.size.height;
	}
}

char *dth_pasteboard_get(void) {
	@autoreleasepool {
		NSString *s = [[NSPasteboard generalPasteboard] stringForType:NSPasteboardTypeString];
		return s != nil ? strdup(s.UTF8String) : NULL;
	}
}

void dth_pasteboard_set(const char *s) {
	@autoreleasepool {
		NSPasteboard *pb = [NSPasteboard generalPasteboard];
		[pb clearContents];
		if (s != NULL) {
			[pb setString:[NSString stringWithUTF8String:s] forType:NSPasteboardTypeString];
		}
	}
}

int dth_pasteboard_only_other(void) {
	@autoreleasepool {
		NSPasteboard *pb = [NSPasteboard generalPasteboard];
		return pb.types.count > 0 && [pb stringForType:NSPasteboardTypeString] == nil;
	}
}

// dth_send_mouse sends a pointer event through [NSWindow sendEvent:], as
// AppKit routes a real one: kind 0 a move (to the first responder), 1 a
// press, 2 a drag, 3 a release (to the view pressed). x, y from the top
// left of the content view.
void dth_send_mouse(uintptr_t win, int kind, double x, double y) {
	@autoreleasepool {
		NSWindow *w = W(win);
		NSView *c = w.contentView;
		NSPoint p = [c convertPoint:NSMakePoint(x, c.isFlipped ? y : c.bounds.size.height - y) toView:nil];
		NSEventType t = kind == 0 ? NSEventTypeMouseMoved : kind == 1 ? NSEventTypeLeftMouseDown : kind == 2 ? NSEventTypeLeftMouseDragged : NSEventTypeLeftMouseUp;
		NSEvent *e = [NSEvent mouseEventWithType:t
		                                location:p
		                           modifierFlags:0
		                               timestamp:[[NSProcessInfo processInfo] systemUptime]
		                            windowNumber:w.windowNumber
		                                 context:nil
		                             eventNumber:0
		                              clickCount:(kind == 0 ? 0 : 1)
		                                pressure:(kind == 1 || kind == 2) ? 1 : 0];
		[w sendEvent:e];
	}
}

void dth_host_enters(uintptr_t win, int *enters, int *exits) {
	DTHostView *c = (DTHostView *)W(win).contentView;
	*enters = c.enters;
	*exits = c.exits;
}

void dth_host_moves(uintptr_t win, int *moves, int *drags, double *x, double *y) {
	DTHostView *c = (DTHostView *)W(win).contentView;
	*moves = c.moves;
	*drags = c.drags;
	*x = c.lastMove.x;
	*y = c.lastMove.y;
}

// A host content view that keeps its own cursor as GLFW's does: a tracking
// area with cursor updates, and cursorUpdate: setting its cursor (the
// pointing hand) when AppKit asks. dth_window_cursor_host makes a window
// with one.
@interface DTCursorHostView : DTHostView
@end
@implementation DTCursorHostView
- (instancetype)initWithFrame:(NSRect)r {
	self = [super initWithFrame:r];
	[self addTrackingArea:[[NSTrackingArea alloc] initWithRect:NSZeroRect
	                                                   options:(NSTrackingCursorUpdate | NSTrackingActiveInKeyWindow | NSTrackingInVisibleRect)
	                                                     owner:self
	                                                  userInfo:nil]];
	return self;
}
- (void)cursorUpdate:(NSEvent *)e {
	[NSCursor.pointingHandCursor set];
}
@end

uintptr_t dth_window_cursor_host(double w, double h) {
	@autoreleasepool {
		uintptr_t win = dth_window_new(w, h);
		NSWindow *nw = W(win);
		DTCursorHostView *c = [[DTCursorHostView alloc] initWithFrame:NSMakeRect(0, 0, w, h)];
		nw.contentView = c;
		[nw makeFirstResponder:c];
		return win;
	}
}

// dth_warp puts the system pointer at x, y from the top left of win's
// content view (AppKit picks cursors by where the pointer really is).
void dth_warp(uintptr_t win, double x, double y) {
	NSWindow *w = W(win);
	NSView *c = w.contentView;
	NSPoint wp = [c convertPoint:NSMakePoint(x, c.isFlipped ? y : c.bounds.size.height - y) toView:nil];
	NSPoint sp = [w convertPointToScreen:wp];
	CGWarpMouseCursorPosition(CGPointMake(sp.x, NSScreen.screens[0].frame.size.height - sp.y));
}

int dth_cursor_kind(void) { // 1 arrow, 2 I-beam, 3 pointing hand, 0 other
	NSCursor *c = NSCursor.currentCursor;
	return [c isEqual:NSCursor.arrowCursor] ? 1 : [c isEqual:NSCursor.IBeamCursor] ? 2 : [c isEqual:NSCursor.pointingHandCursor] ? 3 : 0;
}
