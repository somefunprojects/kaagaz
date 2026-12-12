//go:build darwin && !ios

// Native half of an embedded view: takes the NSView of a new Gio window
// before the window is shown, and keeps it as a subview of the host
// window's content view. Proven in spikes/embed (archived); the rules found there:
//
//   - Every entry point drains its own autorelease pool. A host's loop
//     (Fyne's) has none around its callbacks, and an autoreleased GioView
//     never deallocates, so Gio never learns its view is gone.
//   - A view gives the keyboard back before it leaves the window or hides.
//   - Gio learns a view is gone only from its dealloc.
//
//   - Gio never gets the host's window. It reaches a window only through
//     [view window]; for a view taken here that answers, to code of this
//     binary other than this file, with a stand-in (DTVWindowFacade) that
//     passes a few questions on to the host's window and does nothing else.
//     In this file, ask dtvRealWindow(v), never v.window.
//
// Depends on Gio v0.10.3 internals: the class name GioView; one
// makeKeyAndOrderFront: per new window, sent after the view became the
// window's content view and first responder; GioView dealloc -> destroy;
// GioView does not implement -window itself.

#import <AppKit/AppKit.h>
#import <CoreVideo/CoreVideo.h>
#import <QuartzCore/QuartzCore.h>
#import <objc/runtime.h>
#include <dlfcn.h>
#include <mach-o/getsect.h>
#include <mach-o/loader.h>
#include <os/lock.h>
#include <stdatomic.h>

#include "view_darwin.h"
#include "cmdchord_darwin.h"
#include "_cgo_export.h"

// A host's hold on one view. Main thread only.
@interface DTVRecord : NSObject
@property uint64_t ident;
@property(weak) NSWindow *parent;
@property(strong) NSView *view; // the GioView; nil until taken
@property(strong) NSTrackingArea *area;
@property(strong) id tracker;
@property BOOL placed; // the host has set a frame
@property NSRect want; // that frame: from the TOP left of the content view
// Focus was asked and refused; Go still wants it and is told (dtvGoInSight)
// when the view can be seen again.
@property BOOL focusRefused;
// flagsChanged: was forwarded to this view while it was not first responder.
@property BOOL flagsForwarded;
@end
@implementation DTVRecord
@end

static NSMutableDictionary<NSNumber *, DTVRecord *> *dtvRecords; // main thread
static NSHashTable *dtvTaken;                                    // weak; every GioView taken
static _Atomic uint64_t dtvExpected;                             // view the next Gio window is for
static uint64_t dtvAnnounced;                                    // view that will be expected once old windows are marked
static os_unfair_lock dtvExpectLock = OS_UNFAIR_LOCK_INIT;       // dtvAnnounced, and its move to dtvExpected
static char dtvSeenKey;                                          // marks a Gio window already handled
static char dtvFacadeKey;                                        // a taken view's DTVWindowFacade
static NSHashTable *dtvWatched;                                  // weak; content views whose frame is observed

@class DTVObserver;
static DTVObserver *dtvObserver; // notifications about parent windows and their content views

// ---------------------------------------------------------------- the window Gio sees

static IMP dtvNSViewWindow;           // -[NSView window]
static void *dtvTextLo, *dtvTextHi;   // the code of this binary (Gio's, ours, the host's Go and cgo)

// dtvRealWindow is the window v is in. This file must use it for a Gio view
// instead of v.window, which would answer with the stand-in.
static NSWindow *dtvRealWindow(NSView *v) {
	if (v == nil) {
		return nil;
	}
	if (dtvNSViewWindow == NULL) {
		return v.window;
	}
	return ((NSWindow * (*)(id, SEL)) dtvNSViewWindow)(v, @selector(window));
}

// DTVWindowFacade is what Gio gets for [view window] of an embedded view.
// Gio's macOS driver treats that window as its own: it closes it when a
// frame cannot be rendered, and Window.Option / Window.Perform, its window
// decorations and their buttons set title, size, style, level, fullscreen,
// zoom and miniaturization on it and drag it. In a host's window none of
// that is Gio's to do. So:
//
//   - what Gio needs to know about the real window is passed on, read-only:
//     scale, screen, coordinates, miniaturized, key;
//   - the style Gio sees is always that of a plain titled window: not
//     full-size-content (or Gio draws a title bar of its own inside the
//     view), not fullscreen, not zoomed;
//   - performClose: closes this view, never the host's window;
//   - every other message, known today or added by a later Gio, does
//     nothing and answers zero.
@interface DTVWindowFacade : NSObject
@property uint64_t ident;
@property(weak) NSView *view;
@end
@implementation DTVWindowFacade
- (NSWindow *)host {
	return dtvRealWindow(self.view);
}
- (CGFloat)backingScaleFactor {
	NSWindow *h = [self host];
	if (h != nil) {
		return h.backingScaleFactor;
	}
	CGFloat s = NSScreen.mainScreen.backingScaleFactor;
	return s > 0 ? s : 1;
}
- (NSRect)convertRectToScreen:(NSRect)r {
	NSWindow *h = [self host];
	return h != nil ? [h convertRectToScreen:r] : r;
}
- (NSRect)convertRectFromScreen:(NSRect)r {
	NSWindow *h = [self host];
	return h != nil ? [h convertRectFromScreen:r] : r;
}
- (NSPoint)convertPointToScreen:(NSPoint)p {
	NSWindow *h = [self host];
	return h != nil ? [h convertPointToScreen:p] : p;
}
- (NSPoint)convertPointFromScreen:(NSPoint)p {
	NSWindow *h = [self host];
	return h != nil ? [h convertPointFromScreen:p] : p;
}
- (NSScreen *)screen {
	return [self host].screen;
}
- (NSRect)frame {
	return [self host].frame;
}
- (NSInteger)windowNumber {
	return [self host].windowNumber;
}
- (BOOL)isMiniaturized {
	return [self host].isMiniaturized;
}
- (BOOL)isVisible {
	return [self host].isVisible;
}
- (BOOL)isKeyWindow {
	return [self host].isKeyWindow;
}
- (NSWindowStyleMask)styleMask {
	return NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable;
}
- (BOOL)isZoomed {
	return NO;
}
// Gio asks its window to close when it gives up on it (a frame that cannot
// be rendered). The view closes; its loop returns Gio's error.
- (void)performClose:(id)sender {
	uint64_t ident = self.ident;
	dispatch_async(dispatch_get_main_queue(), ^{
		@autoreleasepool {
			dtvGoGioClose(ident);
		}
	});
}
- (void)close {
	[self performClose:nil];
}
- (BOOL)respondsToSelector:(SEL)sel {
	return [super respondsToSelector:sel] || [NSWindow instancesRespondToSelector:sel];
}
- (NSMethodSignature *)methodSignatureForSelector:(SEL)sel {
	NSMethodSignature *sig = [NSWindow instanceMethodSignatureForSelector:sel];
	return sig != nil ? sig : [NSMethodSignature signatureWithObjCTypes:"v@:"];
}
- (void)forwardInvocation:(NSInvocation *)inv {
	NSUInteger n = inv.methodSignature.methodReturnLength;
	if (n > 0) {
		void *zero = calloc(1, n);
		[inv setReturnValue:zero];
		free(zero);
	}
}
@end

// dtvGioViewWindow is installed as -[GioView window] (GioView has none of
// its own). AppKit, and every other framework, gets the real window: the
// view works as any view does. Code of this binary gets the stand-in when
// the view is one taken for embedding: that is Gio's driver, in Go through
// cgo and in os_macos.m. A standalone Gio window's view has no stand-in and
// is not affected.
__attribute__((noinline)) static id dtvGioViewWindow(NSView *self, SEL _cmd) {
	void *ra = __builtin_extract_return_addr(__builtin_return_address(0));
	NSWindow *real = ((NSWindow * (*)(id, SEL)) dtvNSViewWindow)(self, _cmd);
	if (real == nil || ra < dtvTextLo || ra >= dtvTextHi) {
		return real;
	}
	id facade = objc_getAssociatedObject(self, &dtvFacadeKey);
	return facade != nil ? facade : real;
}

static void dtvInstallFacade(void) {
	Class gv = NSClassFromString(@"GioView");
	Method m = class_getInstanceMethod([NSView class], @selector(window));
	if (gv == Nil || m == NULL) {
		return;
	}
	Dl_info info;
	unsigned long size = 0;
	if (dladdr((void *)&dtvInstallFacade, &info) == 0 || info.dli_fbase == NULL) {
		return;
	}
	uint8_t *text = getsegmentdata((const struct mach_header_64 *)info.dli_fbase, "__TEXT", &size);
	if (text == NULL || size == 0) {
		return;
	}
	dtvTextLo = text;
	dtvTextHi = text + size;
	dtvNSViewWindow = method_getImplementation(m);
	// Adds to GioView itself; fails (and changes nothing) if a later Gio
	// gives GioView a -window of its own.
	class_addMethod(gv, @selector(window), (IMP)dtvGioViewWindow, method_getTypeEncoding(m));
}

int dtv_facade_installed(void) {
	Class gv = NSClassFromString(@"GioView");
	return gv != Nil && dtvNSViewWindow != NULL &&
	       class_getMethodImplementation(gv, @selector(window)) == (IMP)dtvGioViewWindow;
}

// ---------------------------------------------------------------- pointer moves

// AppKit sends mouseMoved: to the first responder only, and GioView has no
// tracking area: a view without the keyboard would never hear the pointer
// move over it (no text cursor). The tracker owns a tracking area on the
// view and passes moves on when the view would not get them itself.
@interface DTVTracker : NSObject
@property(weak) NSView *view;
@end
@implementation DTVTracker
- (BOOL)viewHearsMoves:(NSView *)v {
	NSWindow *w = dtvRealWindow(v);
	return w.firstResponder == v && w.acceptsMouseMovedEvents;
}
- (void)mouseMoved:(NSEvent *)event {
	@autoreleasepool {
		NSView *v = self.view;
		if (v == nil || dtvRealWindow(v) == nil || v.isHiddenOrHasHiddenAncestor || [self viewHearsMoves:v]) {
			return;
		}
		[v mouseMoved:event];
	}
}
- (void)mouseEntered:(NSEvent *)event {
}
- (void)mouseExited:(NSEvent *)event {
	@autoreleasepool {
		NSView *v = self.view;
		if (v == nil || dtvRealWindow(v) == nil || [self viewHearsMoves:v]) {
			return;
		}
		// Tell Gio the pointer is outside, so that it puts the arrow back.
		// (An exit event itself cannot be passed on: it has no button.)
		NSEvent *move = [NSEvent mouseEventWithType:NSEventTypeMouseMoved
		                                   location:event.locationInWindow
		                              modifierFlags:event.modifierFlags
		                                  timestamp:event.timestamp
		                               windowNumber:event.windowNumber
		                                    context:nil
		                                eventNumber:0
		                                 clickCount:0
		                                   pressure:0];
		if (move != nil) {
			[v mouseMoved:move];
		}
	}
}
@end

// ---------------------------------------------------------------- moves out

// dtvPointOwner: who owns p (w's coordinates) in w, by AppKit's own hit
// test (the one that routes clicks and the wheel): 1: v (or a view inside
// it); 2: another view of ours (*other); 0: the host, inside its content
// view; -1: none (outside the content view). Other windows over w are not
// looked at (front's ruling 2026-11-28; DECISIONS.md, "Moves out").
static int dtvPointOwner(NSView *v, NSWindow *w, NSPoint p, DTVRecord **other) {
	NSView *c = w.contentView;
	if (c == nil) {
		return -1;
	}
	NSView *hit = [c hitTest:(c.superview != nil ? [c.superview convertPoint:p fromView:nil] : p)];
	if (hit == nil) {
		return -1;
	}
	if (v != nil && [hit isDescendantOf:v]) {
		return 1;
	}
	for (DTVRecord *r in dtvRecords.allValues) {
		NSView *o = r.view;
		if (o != nil && o != v && dtvRealWindow(o) == w && [hit isDescendantOf:o]) {
			if (other != NULL) {
				*other = r;
			}
			return 2;
		}
	}
	return 0;
}

static DTVRecord *dtvRecordOf(NSView *v) {
	for (DTVRecord *r in dtvRecords.allValues) {
		if (r.view == v) {
			return r;
		}
	}
	return nil;
}

// AppKit sends every mouseMoved: in the window to its first responder. While
// an embedded view has the keyboard, the host's content view (GLFW's, whose
// tracking area hears enter and exit only) would never hear the pointer
// move over the host's own widgets: the host routes the wheel and hover by
// the last place it heard, so a wheel over its list scrolled nothing. So a
// move the first-responder view gets outside its own frame is passed on to
// the window's content view too, before Gio sees it. Not over another
// embedded view (its tracker passes it), not outside the content view (the
// host's tracking area hears the exit), not where a tracking area of the
// content view's own already gives it the move (it would hear it twice),
// not while a passed move is being delivered (a content view that sends
// moves on to the first responder would come back here), and moves only: a
// drag goes on to the view the press went to.
static void (*dtvGioMouseMoved)(id, SEL, NSEvent *);
static __thread BOOL dtvPassingMove;

// dtvHostTracksMoves: a tracking area of c's own, with moves, active now
// and over p (window coordinates), already sends c this move.
static BOOL dtvHostTracksMoves(NSView *c, NSPoint p) {
	NSPoint q = [c convertPoint:p fromView:nil];
	for (NSTrackingArea *a in c.trackingAreas) {
		NSTrackingAreaOptions o = a.options;
		if (a.owner != c || !(o & NSTrackingMouseMoved) || ((o & NSTrackingActiveWhenFirstResponder) && !(o & NSTrackingActiveAlways))) {
			continue;
		}
		NSRect r = (o & NSTrackingInVisibleRect) ? c.visibleRect : a.rect;
		if (NSMouseInRect(q, r, c.isFlipped)) {
			return YES;
		}
	}
	return NO;
}

// dtvPassMoveOut passes e on to the host's content view when the move is
// at a point the host owns and v, the first responder, got it in its stead.
static void dtvPassMoveOut(NSView *v, NSEvent *e) {
	if (e.type != NSEventTypeMouseMoved || dtvPassingMove) {
		return;
	}
	NSWindow *w = dtvRealWindow(v);
	if (dtvRecordOf(v) == nil || w == nil || w.firstResponder != v || e.windowNumber != w.windowNumber) {
		return; // a standalone Gio window, or a move the tracker passed in
	}
	NSView *c = w.contentView;
	if (c == nil || c == v) {
		return;
	}
	NSPoint p = e.locationInWindow;
	// AppKit's hit test, the one that routes the wheel, so a wheel over the
	// host always follows a move the host heard (edges included).
	if (dtvPointOwner(v, w, p, NULL) != 0 || dtvHostTracksMoves(c, p)) {
		return; // ours, another view's (its tracker passes it), outside, or the host has it already
	}
	dtvPassingMove = YES;
	@try {
		[c mouseMoved:e];
	} @finally {
		dtvPassingMove = NO;
	}
}

static void dtvGioViewMouseMoved(id self, SEL _cmd, NSEvent *e) {
	@autoreleasepool {
		dtvPassMoveOut((NSView *)self, e);
	}
	if (dtvGioMouseMoved != NULL) {
		dtvGioMouseMoved(self, _cmd, e);
	}
}

// dtvWrap puts imp in place of GioView's sel (its own, or the one it
// inherits) for the class GioView only, and answers the one it replaced.
static IMP dtvWrap(Class gv, SEL sel, IMP imp) {
	Method m = class_getInstanceMethod(gv, sel);
	if (m == NULL) {
		return NULL;
	}
	IMP inherited = method_getImplementation(m);
	const char *types = method_getTypeEncoding(m);
	if (class_addMethod(gv, sel, imp, types)) {
		return inherited;
	}
	return class_replaceMethod(gv, sel, imp, types);
}

static void dtvInstallMovesOut(void) {
	Class gv = NSClassFromString(@"GioView");
	if (gv == Nil) {
		return;
	}
	dtvGioMouseMoved = (void (*)(id, SEL, NSEvent *))dtvWrap(gv, @selector(mouseMoved:), (IMP)dtvGioViewMouseMoved);
}

int dtv_moves_out_installed(void) {
	Class gv = NSClassFromString(@"GioView");
	return gv != Nil && class_getMethodImplementation(gv, @selector(mouseMoved:)) == (IMP)dtvGioViewMouseMoved;
}

// ---------------------------------------------------------------- helpers

static DTVRecord *dtvRecord(uint64_t ident) {
	return dtvRecords[@(ident)];
}

// dtvWindow finds the window with this address among the application's
// windows, without touching the address: the host may have closed it.
static NSWindow *dtvWindow(uintptr_t ptr) {
	for (NSWindow *w in NSApp.windows) {
		if ((uintptr_t)(__bridge void *)w == ptr) {
			return w;
		}
	}
	return nil;
}

// dtvHandBack gives the keyboard to the window's content view if v has it.
static void dtvHandBack(NSView *v) {
	NSWindow *w = dtvRealWindow(v);
	if (w == nil || w.firstResponder != v) {
		return;
	}
	if ([v conformsToProtocol:@protocol(NSTextInputClient)] && [(id<NSTextInputClient>)v hasMarkedText]) {
		[v.inputContext discardMarkedText];
		[(id<NSTextInputClient>)v unmarkText];
	}
	NSView *c = w.contentView;
	if (c == nil || c == v || ![w makeFirstResponder:c]) {
		[w makeFirstResponder:nil];
	}
}

// dtvCanBeSeen: the view is in a window, neither it nor an ancestor is
// hidden, and some part of it lies inside every view above it (a view of no
// size, or placed outside the content view, has no visible part).
// (Not -visibleRect: on current macOS it is not clipped to the view's own
// bounds and is not empty for an empty view.)
static BOOL dtvCanBeSeen(NSView *v) {
	if (dtvRealWindow(v) == nil || v.isHiddenOrHasHiddenAncestor) {
		return NO;
	}
	NSRect r = v.bounds;
	for (NSView *a = v; !NSIsEmptyRect(r) && a.superview != nil; a = a.superview) {
		r = NSIntersectionRect([a convertRect:r toView:a.superview], a.superview.bounds);
	}
	return !NSIsEmptyRect(r);
}

// A view that cannot be seen does not hold the keyboard: keys typed for
// what the user does see would go into it. Called wherever the view's
// visibility can have changed.
static void dtvKeyboardFollowsSight(NSView *v) {
	if (v != nil && !dtvCanBeSeen(v)) {
		dtvHandBack(v);
	}
}

// A view whose focus was refused while it could not be seen can be seen:
// Go, which still wants the focus, is told. Later, not from here: the caller
// may be inside a plan Go is applying. Called wherever the view's visibility
// can have changed.
static void dtvSightBack(DTVRecord *r) {
	if (!r.focusRefused || r.view == nil || !dtvCanBeSeen(r.view)) {
		return;
	}
	r.focusRefused = NO;
	uint64_t ident = r.ident;
	dispatch_async(dispatch_get_main_queue(), ^{
		@autoreleasepool {
			dtvGoInSight(ident);
		}
	});
}

// The largest side of a view, in pixels: what a Metal texture can have on
// every Mac GPU. Gio renders the view into one texture of the view's size;
// past this the frame fails and Gio gives the view up for good.
static const double dtvMaxSidePixels = 16384;

// dtvPlace puts the view at the frame the host asked for, which is measured
// from the top left of the content view c whatever c's own coordinates are.
// A side longer than Gio can draw is cut to the longest it can (the top left
// stays): the host's wish is kept in r.want and placed again when the scale
// changes.
static void dtvPlace(DTVRecord *r, NSView *c) {
	NSView *v = r.view;
	if (!r.placed || v == nil || c == nil || v.superview != c) {
		return;
	}
	NSRect want = r.want;
	CGFloat scale = c.window.backingScaleFactor;
	double maxSide = floor(dtvMaxSidePixels / (scale >= 1 ? scale : 1));
	want.size.width = MIN(want.size.width, maxSide);
	want.size.height = MIN(want.size.height, maxSide);
	double y = c.isFlipped ? want.origin.y : c.bounds.size.height - want.origin.y - want.size.height;
	NSRect f = NSMakeRect(want.origin.x, y, want.size.width, want.size.height);
	if (!NSEqualRects(v.frame, f)) {
		[v setFrame:f];
	}
	dtvKeyboardFollowsSight(v);
	dtvSightBack(r);
}

// dtvParent is the record's parent window; if it is gone, Go is told (later:
// the caller may be in the middle of applying a plan) and nil is returned.
static NSWindow *dtvParent(DTVRecord *r) {
	NSWindow *p = r.parent;
	if (p == nil) {
		uint64_t ident = r.ident;
		dispatch_async(dispatch_get_main_queue(), ^{
			dtvGoParentGone(ident);
		});
	}
	return p;
}

// ---------------------------------------------------------------- taking the view

static void dtvLetGo(uint64_t ident, NSView *v);

static void dtvTake(NSWindow *gioWindow, uint64_t ident) {
	NSView *v = gioWindow.contentView;
	// Gio made the view first responder of its own window, and so believes
	// it has the keyboard. Resign, so that Gio hears it has not.
	[gioWindow makeFirstResponder:nil];
	// Gio's window delegate reads the content view as a GioView.
	gioWindow.delegate = nil;
	[gioWindow setContentView:[[NSView alloc] initWithFrame:NSZeroRect]];
	[dtvTaken addObject:v];
	// The empty window was never shown. Close it (and, when the view is not
	// wanted, let go of the view) in a later turn of the loop, not inside
	// Gio's window creation. Gio left one reference to the window for
	// AppKit to drop when the window closes (releasedWhenClosed).
	NSWindow *emptyWindow = gioWindow;
	__block NSView *unwanted = nil;

	DTVRecord *r = dtvRecord(ident);
	NSWindow *parent = r.parent;
	int keep = dtvGoCaptured(ident, (uintptr_t)(__bridge void *)v);
	if (!keep || r == nil || parent == nil || parent.contentView == nil) {
		unwanted = v;
		if (r != nil) {
			[dtvRecords removeObjectForKey:@(ident)];
			if (keep) {
				dispatch_async(dispatch_get_main_queue(), ^{
					dtvGoParentGone(ident);
				});
			}
		}
	} else {
		r.view = v;
		v.hidden = YES; // until the host has placed it
		DTVWindowFacade *facade = [DTVWindowFacade new];
		facade.ident = ident;
		facade.view = v;
		objc_setAssociatedObject(v, &dtvFacadeKey, facade, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
		NSView *content = parent.contentView;
		[content addSubview:v];
		// The frame is kept from the top left; AppKit keeps it from the
		// bottom left. When the content view changes size the view is put
		// back where the host wanted it.
		if (![dtvWatched containsObject:content]) {
			[dtvWatched addObject:content];
			content.postsFrameChangedNotifications = YES;
			[[NSNotificationCenter defaultCenter] addObserver:dtvObserver
			                                         selector:@selector(contentFrameChanged:)
			                                             name:NSViewFrameDidChangeNotification
			                                           object:content];
		}
		DTVTracker *t = [DTVTracker new];
		t.view = v;
		r.tracker = t;
		r.area = [[NSTrackingArea alloc] initWithRect:NSZeroRect
		                                      options:(NSTrackingMouseMoved | NSTrackingMouseEnteredAndExited |
		                                               NSTrackingActiveInKeyWindow | NSTrackingInVisibleRect)
		                                        owner:t
		                                     userInfo:nil];
		[v addTrackingArea:r.area];
	}
	v = nil;
	dispatch_async(dispatch_get_main_queue(), ^{
		@autoreleasepool {
			[emptyWindow close];
			dtvLetGo(ident, unwanted);
			unwanted = nil;
		}
	});
	if (keep && r.view != nil) {
		dtvGoAttached(ident, parent.isKeyWindow ? 1 : 0);
	}
}

@implementation NSWindow (KaagazView)
// Exchanged with -makeKeyAndOrderFront:. Gio sends it once to each new
// window, right after it made the window around its GioView: the moment to
// take the view, so that the Gio window never reaches the screen. Every
// other window, and a Gio window not made for an embedded view, goes on to
// the original.
- (void)dtv_makeKeyAndOrderFront:(id)sender {
	@autoreleasepool {
		uint64_t ident = atomic_load(&dtvExpected);
		Class gv = NSClassFromString(@"GioView");
		if (ident != 0 && gv != Nil && [self.contentView isKindOfClass:gv] && !self.isVisible &&
		    objc_getAssociatedObject(self, &dtvSeenKey) == nil) {
			objc_setAssociatedObject(self, &dtvSeenKey, @YES, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
			atomic_store(&dtvExpected, 0);
			dtvTake(self, ident);
			return;
		}
	}
	[self dtv_makeKeyAndOrderFront:sender]; // the original
}
@end

// ---------------------------------------------------------------- the parent window

@interface DTVObserver : NSObject
@end
@implementation DTVObserver
- (NSArray<DTVRecord *> *)recordsOf:(id)window {
	NSMutableArray *out = [NSMutableArray new];
	for (DTVRecord *r in dtvRecords.allValues) {
		if (window != nil && r.parent == window) {
			[out addObject:r];
		}
	}
	return out;
}
- (void)willClose:(NSNotification *)n {
	@autoreleasepool {
		for (DTVRecord *r in [self recordsOf:n.object]) {
			dtvGoParentGone(r.ident);
		}
	}
}
- (void)becameKey:(NSNotification *)n {
	@autoreleasepool {
		for (DTVRecord *r in [self recordsOf:n.object]) {
			dtvGoKey(r.ident, 1);
		}
	}
}
- (void)resignedKey:(NSNotification *)n {
	@autoreleasepool {
		for (DTVRecord *r in [self recordsOf:n.object]) {
			r.flagsForwarded = NO;
			dtvGoKey(r.ident, 0);
		}
	}
}
// The parent's content view changed size (the window was resized, went
// fullscreen, a toolbar appeared): every view in it goes back to its place
// from the top left, with no SetFrame from the host.
- (void)contentFrameChanged:(NSNotification *)n {
	@autoreleasepool {
		NSView *c = n.object;
		for (DTVRecord *r in dtvRecords.allValues) {
			if (c != nil && r.view.superview == c) {
				dtvPlace(r, c);
			}
		}
	}
}
// The window moved to a display with another scale, or its display changed
// its scale. Gio reads the scale at every draw; it only has to draw. The
// longest side a view may have depends on the scale: place it again.
- (void)backingChanged:(NSNotification *)n {
	@autoreleasepool {
		for (DTVRecord *r in [self recordsOf:n.object]) {
			dtvPlace(r, r.view.superview);
			[r.view setNeedsDisplay:YES];
		}
	}
}
@end

static DTVObserver *dtvObserver;
static id dtvPressMonitor; // mouse-downs, to tell Go a press is why a view takes the keyboard

// dtvPressed: a mouse-down before AppKit dispatches it, in the order the
// application gets them (a local monitor runs inside -[NSApplication
// sendEvent:], before the window or a view sees the event).
//
// A press on a taken view that is not already the key window's first
// responder is the cause of the keyboard it is about to get (AppKit makes a
// clicked view first responder, activating its window first if need be):
// Go is told before the focus moves (dtvGoPressed), so the report that
// follows names it.
//
// A press anywhere else in the content view of a parent window is the
// host's (its own widgets, focused or not): every view of that window is
// told (dtvGoHostPressed), through the main queue its focus reports go
// through, so the host hears it before a report of the window becoming key
// that the press brought about.
static void dtvPressed(NSEvent *e) {
	NSWindow *w = e.window;
	if (w == nil || w.contentView == nil) {
		return;
	}
	NSView *c = w.contentView;
	NSPoint p = c.superview != nil ? [c.superview convertPoint:e.locationInWindow fromView:nil] : e.locationInWindow;
	NSView *hit = [c hitTest:p];
	if (hit == nil) {
		return; // outside the content view (the title bar): no widget of the host's
	}
	for (DTVRecord *r in dtvRecords.allValues) {
		NSView *v = r.view;
		if (v == nil || r.parent != w || dtvRealWindow(v) != w || !dtvCanBeSeen(v)) {
			continue;
		}
		if (hit != v && ![hit isDescendantOf:v]) {
			continue;
		}
		if (!(w.isKeyWindow && w.firstResponder == v)) {
			dtvGoPressed(r.ident);
		}
		return;
	}
	for (DTVRecord *r in dtvRecords.allValues) {
		if (r.view != nil && r.parent == w) {
			dtvGoHostPressed(r.ident);
		}
	}
}

// AppKit sends flagsChanged: to the first responder only. While an embedded
// view does not have the keyboard (focus is in a host widget), holding or
// releasing a modifier over it still needs to reach Gio so cmd-hover updates
// without pointer movement.
static void dtvFlagsChanged(NSEvent *e) {
	NSWindow *w = e.window != nil ? e.window : NSApp.keyWindow;
	if (w == nil || !w.isKeyWindow) {
		return;
	}
	NSPoint p = w.mouseLocationOutsideOfEventStream;
	BOOL anyMod = (e.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagControl | NSEventModifierFlagOption | NSEventModifierFlagShift)) != 0;
	for (DTVRecord *r in dtvRecords.allValues) {
		NSView *v = r.view;
		if (v == nil || r.parent != w || dtvRealWindow(v) != w || w.firstResponder == v || !dtvCanBeSeen(v)) {
			continue;
		}
		BOOL over = dtvPointOwner(v, w, p, NULL) == 1;
		if (!over && !r.flagsForwarded) {
			continue;
		}
		r.flagsForwarded = over && anyMod;
		[v flagsChanged:e];
	}
}

static void dtvInitMain(void) {
	if (dtvRecords != nil) {
		return;
	}
	dtvRecords = [NSMutableDictionary new];
	dtvWatched = [NSHashTable weakObjectsHashTable];
	dtvObserver = [DTVObserver new];
	NSNotificationCenter *nc = [NSNotificationCenter defaultCenter];
	[nc addObserver:dtvObserver selector:@selector(willClose:) name:NSWindowWillCloseNotification object:nil];
	[nc addObserver:dtvObserver selector:@selector(becameKey:) name:NSWindowDidBecomeKeyNotification object:nil];
	[nc addObserver:dtvObserver selector:@selector(resignedKey:) name:NSWindowDidResignKeyNotification object:nil];
	[nc addObserver:dtvObserver selector:@selector(backingChanged:) name:NSWindowDidChangeBackingPropertiesNotification object:nil];
	[nc addObserver:dtvObserver selector:@selector(backingChanged:) name:NSWindowDidChangeScreenNotification object:nil];
	dtvPressMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:(NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown | NSEventMaskOtherMouseDown | NSEventMaskFlagsChanged)
	                                                       handler:^NSEvent *(NSEvent *e) {
		                                                       @autoreleasepool {
			                                                       if (e.type == NSEventTypeFlagsChanged) {
				                                                       dtvFlagsChanged(e);
			                                                       } else {
				                                                       dtvPressed(e);
			                                                       }
		                                                       }
		                                                       return e;
	                                                       }];
}

// ---------------------------------------------------------------- any thread

void dtv_install(void) {
	static dispatch_once_t once;
	dispatch_once(&once, ^{
		dtvTaken = [NSHashTable weakObjectsHashTable];
		dtvInstallFacade();
		dtvInstallMovesOut();
		dtv_chord_install(NSClassFromString(@"GioView")); // every Cmd chord reaches Gio (cmdchord_darwin.m)
		Method a = class_getInstanceMethod([NSWindow class], @selector(makeKeyAndOrderFront:));
		Method b = class_getInstanceMethod([NSWindow class], @selector(dtv_makeKeyAndOrderFront:));
		method_exchangeImplementations(a, b);
	});
}

int dtv_is_main(void) {
	return [NSThread isMainThread] ? 1 : 0;
}

void dtv_post(uintptr_t handle) {
	dispatch_async(dispatch_get_main_queue(), ^{
		@autoreleasepool {
			dtvGoRun(handle);
		}
	});
}

int dtv_display_ok(void) {
	CVDisplayLinkRef dl = NULL;
	if (CVDisplayLinkCreateWithActiveCGDisplays(&dl) != kCVReturnSuccess || dl == NULL) {
		return 0;
	}
	CVDisplayLinkRelease(dl);
	return 1;
}

// dtvMarkThenExpect, main thread: every Gio window that exists (a standalone
// window that is hidden or miniaturized and may be shown again while the
// view is expected) is marked as not ours, and only then is the view
// expected: no window can be shown between the two. Nothing is expected if
// dtv_unexpect came meanwhile.
static void dtvMarkThenExpect(uint64_t ident) {
	Class gv = NSClassFromString(@"GioView");
	for (NSWindow *w in NSApp.windows) {
		if (gv != Nil && [w.contentView isKindOfClass:gv]) {
			objc_setAssociatedObject(w, &dtvSeenKey, @YES, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
		}
	}
	os_unfair_lock_lock(&dtvExpectLock);
	if (dtvAnnounced == ident) {
		dtvAnnounced = 0;
		atomic_store(&dtvExpected, ident);
	}
	os_unfair_lock_unlock(&dtvExpectLock);
}

// Only a window Gio makes after this call can be the one waited for. On the
// main thread the old windows are marked and the view expected before this
// returns. From another thread that happens in a block on the main queue;
// Gio makes its window in a block it queues after this call, so ours runs
// first, and until it has run nothing is expected at all.
void dtv_expect(uint64_t ident) {
	os_unfair_lock_lock(&dtvExpectLock);
	dtvAnnounced = ident;
	os_unfair_lock_unlock(&dtvExpectLock);
	if ([NSThread isMainThread]) {
		@autoreleasepool {
			dtvMarkThenExpect(ident);
		}
		return;
	}
	dispatch_async(dispatch_get_main_queue(), ^{
		@autoreleasepool {
			dtvMarkThenExpect(ident);
		}
	});
}

void dtv_unexpect(uint64_t ident) {
	os_unfair_lock_lock(&dtvExpectLock);
	if (dtvAnnounced == ident) {
		dtvAnnounced = 0;
	}
	uint64_t want = ident;
	atomic_compare_exchange_strong(&dtvExpected, &want, 0);
	os_unfair_lock_unlock(&dtvExpectLock);
}

// ---------------------------------------------------------------- main thread

int dtv_register(uint64_t ident, uintptr_t parent) {
	@autoreleasepool {
		dtvInitMain();
		NSWindow *w = dtvWindow(parent);
		if (w == nil) {
			return 0;
		}
		DTVRecord *r = [DTVRecord new];
		r.ident = ident;
		r.parent = w;
		dtvRecords[@(ident)] = r;
		return 1;
	}
}

void dtv_set_frame(uint64_t ident, double x, double y, double w, double h) {
	@autoreleasepool {
		DTVRecord *r = dtvRecord(ident);
		if (r == nil) {
			return;
		}
		// x, y: from the top left of the content view.
		r.want = NSMakeRect(x, y, w, h);
		r.placed = YES;
		dtvPlace(r, dtvParent(r).contentView);
	}
}

// dtv_on_screen: AppKit may display the view now, so Gio gets frames for
// it. AppKit displays no window that is not on screen: not ordered in,
// minimised, fully covered (its occlusion state), or of a hidden
// application; nor a hidden view or one under a hidden ancestor.
int dtv_on_screen(uint64_t ident) {
	@autoreleasepool {
		DTVRecord *r = dtvRecord(ident);
		NSView *v = r.view;
		NSWindow *w = r != nil ? r.parent : nil; // weak: nil once gone
		if (v == nil || w == nil || dtvRealWindow(v) != w) {
			return 0;
		}
		if (NSApp.isHidden || !w.isVisible || w.isMiniaturized || !(w.occlusionState & NSWindowOcclusionStateVisible)) {
			return 0;
		}
		if (v.isHiddenOrHasHiddenAncestor || v.bounds.size.width <= 0 || v.bounds.size.height <= 0) {
			return 0;
		}
		return 1;
	}
}

double dtv_backing_scale(uint64_t ident) {
	@autoreleasepool {
		DTVRecord *r = dtvRecord(ident);
		NSWindow *w = r != nil ? r.parent : nil; // weak: nil once gone (no report from here)
		return w != nil ? w.backingScaleFactor : 0;
	}
}

void dtv_set_hidden(uint64_t ident, int hidden) {
	@autoreleasepool {
		DTVRecord *r = dtvRecord(ident);
		NSView *v = r.view;
		if (v == nil || dtvParent(r) == nil) {
			return;
		}
		if (hidden) {
			r.focusRefused = NO; // Go drops or keeps the wish itself, and asks again when it shows the view
			dtvHandBack(v);
			v.hidden = YES;
		} else {
			v.hidden = NO;
			dtvPlace(r, v.superview); // the content view may have changed size meanwhile
			[v setNeedsDisplay:YES];
		}
	}
}

// dtv_focus answers 1 if the view has the keyboard now, 0 if it was refused:
// Go keeps the wish and asks again at its next plan, and at once when
// dtvSightBack tells it the view can be seen.
int dtv_focus(uint64_t ident) {
	@autoreleasepool {
		DTVRecord *r = dtvRecord(ident);
		NSView *v = r.view;
		NSWindow *w = dtvParent(r);
		if (v == nil || w == nil || dtvRealWindow(v) != w) {
			return 0; // gone, or going
		}
		// Not for a view that cannot be seen: hidden, under a hidden view, of
		// no size, or placed outside the content view.
		if (!dtvCanBeSeen(v)) {
			r.focusRefused = YES;
			return 0;
		}
		r.focusRefused = NO;
		// NO: the present first responder would not give the keyboard up.
		return (w.firstResponder == v || [w makeFirstResponder:v]) ? 1 : 0;
	}
}

// dtv_moves_keyboard: a Focus now would move the keyboard to the view at
// once: its window is the key window (as AppKit has it, whatever order the
// observers of NSWindowDidBecomeKey run in) and the view is not its first
// responder. A view that is first responder already gets the keyboard
// from the window becoming key, not from the Focus.
int dtv_moves_keyboard(uint64_t ident) {
	@autoreleasepool {
		DTVRecord *r = dtvRecord(ident);
		NSView *v = r.view;
		NSWindow *w = r.parent;
		if (v == nil || w == nil || dtvRealWindow(v) != w) {
			return 0;
		}
		return w.isKeyWindow && w.firstResponder != v ? 1 : 0;
	}
}

// dtv_owns: the view has the keyboard, as AppKit has it now: its window is
// the key window and the view is that window's first responder.
int dtv_owns(uint64_t ident) {
	@autoreleasepool {
		DTVRecord *r = dtvRecord(ident);
		NSView *v = r.view;
		NSWindow *w = r.parent;
		return v != nil && w != nil && dtvRealWindow(v) == w && w.isKeyWindow && w.firstResponder == v ? 1 : 0;
	}
}

int dtv_in_key_event(void) {
	NSEvent *e = NSApp.currentEvent;
	return e != nil && e.type == NSEventTypeKeyDown ? 1 : 0;
}

void dtv_blur(uint64_t ident) {
	@autoreleasepool {
		DTVRecord *r = dtvRecord(ident);
		r.focusRefused = NO;
		NSView *v = r.view;
		if (v != nil) {
			dtvHandBack(v);
		}
	}
}

// dtvLetGo drops our last reference to the GioView of view ident: its
// dealloc is where Gio destroys its window (gio_onDestroy). First no
// Invalidate of that window may start or be under way (dtvGoQuiesce), then
// the reference goes in a later block of the main queue: behind every
// wakeup those Invalidates queued (gio_runOnMain, the same queue), which
// so run while the view's loop still reads. Dropped at once, a wakeup run
// after the DestroyEvent hung the main thread (wakegate.go). Main thread.
static void dtvLetGo(uint64_t ident, NSView *v) {
	if (v == nil) {
		return;
	}
	dtvGoQuiesce(ident);
	dispatch_async(dispatch_get_main_queue(), ^{
		@autoreleasepool {
			(void)v; // the block's reference is the last
		}
	});
}

void dtv_detach(uint64_t ident) {
	@autoreleasepool {
		DTVRecord *r = dtvRecord(ident);
		if (r == nil) {
			return;
		}
		[dtvRecords removeObjectForKey:@(ident)];
		NSView *v = r.view;
		r.view = nil;
		if (v != nil) {
			// A view that is first responder when removed stays referenced,
			// and Gio never hears it is gone (spikes/embed, archived).
			dtvHandBack(v);
			if (r.area != nil) {
				[v removeTrackingArea:r.area];
			}
			[v removeFromSuperview];
		}
		r.area = nil;
		r.tracker = nil;
		dtvLetGo(ident, v); // the last reference, a turn later
		v = nil;
	}
}

int dtv_live_views(void) {
	@autoreleasepool {
		return (int)dtvTaken.allObjects.count;
	}
}
