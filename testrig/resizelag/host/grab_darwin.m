// Screen grabs of one row of the host window, and synthetic mouse drags,
// for the resize-lag measurement. Measurement code only.
#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#include <dlfcn.h>
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

uint64_t rl_now_ns(void) { return clock_gettime_nsec_np(CLOCK_UPTIME_RAW); }

typedef CGImageRef (*grabFn)(CGRect, uint32_t, uint32_t, uint32_t);

// ---------------------------------------------------------------- the window

static NSWindow *W(uintptr_t w) { return (__bridge NSWindow *)(void *)w; }

int rl_window_number(uintptr_t w) { return (int)W(w).windowNumber; }

double rl_fps(uintptr_t w) {
	NSScreen *s = W(w).screen ?: NSScreen.mainScreen;
	return (double)s.maximumFramesPerSecond;
}
double rl_scale(uintptr_t w) { return W(w).backingScaleFactor; }

// Content view rect in CG global (top-left origin) coordinates.
void rl_content_rect(uintptr_t w, double *out) {
	NSWindow *win = W(w);
	NSRect r = [win convertRectToScreen:win.contentView.frame];
	CGFloat H = NSScreen.screens[0].frame.size.height;
	out[0] = r.origin.x;
	out[1] = H - r.origin.y - r.size.height;
	out[2] = r.size.width;
	out[3] = r.size.height;
}
// Window frame in CG global coordinates.
void rl_window_rect(uintptr_t w, double *out) {
	NSWindow *win = W(w);
	NSRect r = win.frame;
	CGFloat H = NSScreen.screens[0].frame.size.height;
	out[0] = r.origin.x;
	out[1] = H - r.origin.y - r.size.height;
	out[2] = r.size.width;
	out[3] = r.size.height;
}

void rl_front(uintptr_t w) {
	[NSApp activateIgnoringOtherApps:YES];
	[W(w) makeKeyAndOrderFront:nil];
}

int rl_can_post(void) { return CGPreflightPostEventAccess() ? 1 : 0; }
int rl_can_grab(void) { return CGPreflightScreenCaptureAccess() ? 1 : 0; }

// ---------------------------------------------------------------- grabs

// The sampler grabs rows [x, x+w) at global y (1 px tall) of window wid as
// fast as it can, into buf: per sample t0 ns, t1 ns, then w*4 bytes BGRA.
typedef struct {
	int wid;
	double x, y, w;
	int npx;         // pixels per row (w * scale)
	int max;         // samples room
	volatile int n;  // samples taken
	volatile int stop;
	uint8_t *buf;
	pthread_t th;
} sampler;

static sampler S;
static grabFn grab;

static int grabRow(uint8_t *dst) {
	CGImageRef im = grab(CGRectMake(S.x, S.y, S.w, 1), kCGWindowListOptionIncludingWindow, (uint32_t)S.wid,
	                     kCGWindowImageBoundsIgnoreFraming | kCGWindowImageBestResolution);
	if (!im) return 0;
	size_t iw = CGImageGetWidth(im), ih = CGImageGetHeight(im);
	CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
	// Draw into a known layout: BGRA premultiplied, row 0 = top.
	size_t rows = ih ? ih : 1;
	uint8_t *tmp = calloc(iw * rows * 4, 1);
	CGContextRef cx = CGBitmapContextCreate(tmp, iw, rows, 8, iw * 4, cs,
	                                        kCGImageAlphaPremultipliedFirst | kCGBitmapByteOrder32Little);
	CGContextDrawImage(cx, CGRectMake(0, 0, iw, rows), im);
	CGContextRelease(cx);
	CGColorSpaceRelease(cs);
	size_t n = iw < (size_t)S.npx ? iw : (size_t)S.npx;
	memset(dst, 0, S.npx * 4);
	memcpy(dst, tmp, n * 4); // top row (bitmap memory row 0 is the top)
	free(tmp);
	CGImageRelease(im);
	return 1;
}

static void *samplerRun(void *_) {
	size_t stride = 16 + (size_t)S.npx * 4;
	while (!S.stop && S.n < S.max) {
		uint8_t *rec = S.buf + stride * S.n;
		uint64_t t0 = rl_now_ns();
		int ok;
		@autoreleasepool {
			ok = grabRow(rec + 16);
		}
		uint64_t t1 = rl_now_ns();
		if (!ok) continue;
		memcpy(rec, &t0, 8);
		memcpy(rec + 8, &t1, 8);
		S.n++;
	}
	return NULL;
}

int rl_sampler_start(int wid, double x, double y, double w, int npx, int max) {
	grab = (grabFn)dlsym(RTLD_DEFAULT, "CGWindowListCreateImage");
	if (!grab) return -1;
	memset(&S, 0, sizeof S);
	S.wid = wid; S.x = x; S.y = y; S.w = w; S.npx = npx; S.max = max;
	S.buf = calloc((size_t)max, 16 + (size_t)npx * 4);
	if (!S.buf) return -2;
	return pthread_create(&S.th, NULL, samplerRun, NULL);
}

// One grab now, on the caller's thread (for calibration).
int rl_grab_once(int wid, double x, double y, double w, int npx, uint8_t *dst) {
	grab = (grabFn)dlsym(RTLD_DEFAULT, "CGWindowListCreateImage");
	if (!grab) return -1;
	S.wid = wid; S.x = x; S.y = y; S.w = w; S.npx = npx;
	@autoreleasepool {
		return grabRow(dst);
	}
}

int rl_sampler_stop(void) {
	S.stop = 1;
	pthread_join(S.th, NULL);
	return S.n;
}
uint8_t *rl_sampler_buf(void) { return S.buf; }
void rl_sampler_free(void) { free(S.buf); S.buf = NULL; }

// ---------------------------------------------------------------- drags

// Real (HID-level) mouse events, posted from a thread of ours: they reach
// the window through the window server as a person's do.
static CGEventSourceRef src;
int rl_session_tap;
void rl_mouse(int kind, double x, double y) {
	if (!src) src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
	CGEventType t = kind == 0 ? kCGEventLeftMouseDown : kind == 1 ? kCGEventLeftMouseDragged : kind == 2 ? kCGEventLeftMouseUp : kCGEventMouseMoved;
	CGEventRef e = CGEventCreateMouseEvent(src, t, CGPointMake(x, y), kCGMouseButtonLeft);
	if (kind != 3) CGEventSetIntegerValueField(e, kCGMouseEventClickState, 1);
	CGEventPost(rl_session_tap ? kCGSessionEventTap : kCGHIDEventTap, e);
	CFRelease(e);
}

// The same, posted into the app's own event queue (AppKit only, no window
// server): x, y in global CG coordinates. Any thread.
void rl_nsmouse(uintptr_t w, int kind, double x, double y) {
	NSWindow *win = W(w);
	CGFloat H = NSScreen.screens[0].frame.size.height;
	NSPoint p = [win convertPointFromScreen:NSMakePoint(x, H - y)];
	NSEventType t = kind == 0 ? NSEventTypeLeftMouseDown : kind == 1 ? NSEventTypeLeftMouseDragged : kind == 2 ? NSEventTypeLeftMouseUp : NSEventTypeMouseMoved;
	NSEvent *e = [NSEvent mouseEventWithType:t location:p modifierFlags:0 timestamp:[[NSProcessInfo processInfo] systemUptime]
	                            windowNumber:win.windowNumber context:nil eventNumber:0 clickCount:(kind == 3 ? 0 : 1) pressure:(kind == 0 || kind == 1) ? 1 : 0];
	if (kind == 3) {
		// As cmd/miniharness's synth: GLFW learns the pointer's place only
		// from moves, and a posted move is not routed; hand it to the view.
		CGWarpMouseCursorPosition(CGPointMake(x, y));
		dispatch_async(dispatch_get_main_queue(), ^{
			NSView *c = win.contentView;
			[[c hitTest:[c.superview convertPoint:p fromView:nil]] mouseMoved:e];
		});
		return;
	}
	[NSApp postEvent:e atStart:NO];
}

void rl_cursor(double *out) {
	CGEventRef e = CGEventCreate(NULL);
	CGPoint p = CGEventGetLocation(e);
	CFRelease(e);
	out[0] = p.x; out[1] = p.y;
}
int rl_is_key(uintptr_t w) { return W(w).isKeyWindow ? 1 : 0; }
int rl_front_app_is_us(void) { return NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier == NSProcessInfo.processInfo.processIdentifier; }

static int evCounts[64];
void rl_monitor(void) {
	[NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskAny handler:^NSEvent *(NSEvent *e) {
		if (e.type < 64) evCounts[e.type]++;
		return e;
	}];
}
void rl_counts(char *out, int n) {
	snprintf(out, n, "down=%d up=%d dragged=%d moved=%d", evCounts[NSEventTypeLeftMouseDown], evCounts[NSEventTypeLeftMouseUp], evCounts[NSEventTypeLeftMouseDragged], evCounts[NSEventTypeMouseMoved]);
}

// Run-loop turns on the main thread, in every mode (AppKit's live-resize
// loop included): "turn_end" before Core Animation's commit observer
// (order 2000000) and "commit_done" after it.
extern void rlGoMark(int kind);
void rl_observe_loop(void) {
	CFRunLoopObserverRef a = CFRunLoopObserverCreateWithHandler(NULL, kCFRunLoopBeforeWaiting | kCFRunLoopExit, true, 0,
	                                                            ^(CFRunLoopObserverRef o, CFRunLoopActivity act) { rlGoMark(0); });
	CFRunLoopObserverRef b = CFRunLoopObserverCreateWithHandler(NULL, kCFRunLoopBeforeWaiting | kCFRunLoopExit, true, 3000000,
	                                                            ^(CFRunLoopObserverRef o, CFRunLoopActivity act) { rlGoMark(1); });
	CFRunLoopAddObserver(CFRunLoopGetMain(), a, kCFRunLoopCommonModes);
	CFRunLoopAddObserver(CFRunLoopGetMain(), b, kCFRunLoopCommonModes);
}

// ---------------------------------------------------------------- wheel mode

// A move posted into the app's queue, routed by AppKit as a real one: in
// the key window, to its first responder. x, y global (CG, top left).
void rl_post_move(uintptr_t w, double x, double y) {
	NSWindow *win = W(w);
	CGFloat H = NSScreen.screens[0].frame.size.height;
	NSPoint p = [win convertPointFromScreen:NSMakePoint(x, H - y)];
	CGWarpMouseCursorPosition(CGPointMake(x, y));
	NSEvent *e = [NSEvent mouseEventWithType:NSEventTypeMouseMoved location:p modifierFlags:0
	                               timestamp:[[NSProcessInfo processInfo] systemUptime] windowNumber:win.windowNumber
	                                 context:nil eventNumber:0 clickCount:0 pressure:0];
	[NSApp postEvent:e atStart:NO];
}

// A wheel of dy lines at x, y (global): to the view under it, as AppKit
// sends one. Main thread.
void rl_wheel(uintptr_t w, double x, double y, int dy) {
	NSWindow *win = W(w);
	CGEventRef ce = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitLine, 1, dy);
	CGEventSetLocation(ce, CGPointMake(x, y));
	NSEvent *e = [NSEvent eventWithCGEvent:ce];
	CFRelease(ce);
	CGFloat H = NSScreen.screens[0].frame.size.height;
	NSPoint p = [win convertPointFromScreen:NSMakePoint(x, H - y)];
	NSView *c = win.contentView;
	NSView *target = [c hitTest:[c.superview convertPoint:p fromView:nil]];
	[target scrollWheel:e];
}

const char *rl_first_responder(uintptr_t w) {
	NSResponder *r = W(w).firstResponder;
	return r == nil ? "nil" : object_getClassName(r);
}
