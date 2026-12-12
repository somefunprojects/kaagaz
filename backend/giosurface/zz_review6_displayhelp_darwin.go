//go:build darwin && !ios && giosurface_display

package giosurface

// Helpers of the second view review's display tests
// (zz_review6_display_test.go). Not a _test file because test files cannot
// use cgo; the build tag keeps it out of every normal build.

/*
#import <AppKit/AppKit.h>
#import <objc/runtime.h>
#include <stdint.h>
#include <stdlib.h>
#include "view_darwin.h"

// ---- a Gio view without Gio's Go half -------------------------------------
//
// The native half of an embedded view (view_darwin.m) needs a GioView in a
// new, hidden NSWindow that gets makeKeyAndOrderFront:. Gio can make one
// only with a display that is awake and unlocked. ZZ2FakeGioView is a
// subclass of the real GioView made at run time, with every method that
// would call into Gio's Go driver (handle 0) answered here; the view is
// never deallocated (GioView's dealloc calls Gio). Everything view_darwin.m
// does to it is the real code, and nothing is ever shown on screen.

static void zz2_nop_view(id self, SEL _cmd) {}
static void zz2_nop_arg(id self, SEL _cmd, id arg) {}
static void zz2_nop_rect(id self, SEL _cmd, NSRect r) {}
static BOOL zz2_yes(id self, SEL _cmd) { return YES; }
static BOOL zz2_no(id self, SEL _cmd) { return NO; }

static Class zz2_fake_class(void) {
	static Class c;
	if (c != Nil) {
		return c;
	}
	Class gv = NSClassFromString(@"GioView");
	if (gv == Nil) {
		return Nil;
	}
	c = objc_allocateClassPair(gv, "ZZ2FakeGioView", 0);
	class_addMethod(c, @selector(viewDidMoveToWindow), (IMP)zz2_nop_view, "v@:");
	class_addMethod(c, @selector(displayLayer:), (IMP)zz2_nop_arg, "v@:@");
	class_addMethod(c, @selector(drawRect:), (IMP)zz2_nop_rect, "v@:{CGRect={CGPoint=dd}{CGSize=dd}}");
	class_addMethod(c, @selector(mouseMoved:), (IMP)zz2_nop_arg, "v@:@");
	class_addMethod(c, @selector(unmarkText), (IMP)zz2_nop_view, "v@:");
	class_addMethod(c, @selector(hasMarkedText), (IMP)zz2_no, "c@:");
	class_addMethod(c, @selector(becomeFirstResponder), (IMP)zz2_yes, "c@:");
	class_addMethod(c, @selector(resignFirstResponder), (IMP)zz2_yes, "c@:");
	objc_registerClassPair(c);
	return c;
}

// zz2_host_window is a host window that is never shown.
static uintptr_t zz2_host_window(double w, double h, int fullSizeContent) {
	@autoreleasepool {
		NSWindowStyleMask m = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable;
		if (fullSizeContent) {
			m |= NSWindowStyleMaskFullSizeContentView;
		}
		NSWindow *win = [[NSWindow alloc] initWithContentRect:NSMakeRect(120, 120, w, h)
		                                            styleMask:m
		                                              backing:NSBackingStoreBuffered
		                                                defer:YES];
		win.releasedWhenClosed = NO;
		NSView *c = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, w, h)];
		win.contentView = c;
		return (uintptr_t)CFBridgingRetain(win);
	}
}

// zz2_gio_window makes what Gio makes for a new window (gio_createWindow,
// then makeFirstResponder:), hidden. The view is returned with one
// reference that is never dropped.
static uintptr_t zz2_gio_window(uintptr_t *window) {
	@autoreleasepool {
		Class c = zz2_fake_class();
		if (c == Nil) {
			return 0;
		}
		NSView *v = [[c alloc] initWithFrame:NSMakeRect(0, 0, 200, 200)];
		NSWindow *w = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 200, 200)
		                                          styleMask:(NSWindowStyleMaskTitled | NSWindowStyleMaskClosable)
		                                            backing:NSBackingStoreBuffered
		                                              defer:YES];
		[w setContentView:v];
		[w makeFirstResponder:v];
		*window = (uintptr_t)CFBridgingRetain(w); // Gio's reference, dropped by AppKit at close
		return (uintptr_t)CFBridgingRetain(v);
	}
}

// zz2_show is Gio (or the application) sending makeKeyAndOrderFront: to a
// Gio window. A window taken for an embedded view never reaches the screen.
// Returns 1 if the window's view was taken out of it.
static int zz2_show(uintptr_t window, uintptr_t view) {
	@autoreleasepool {
		NSWindow *w = (__bridge NSWindow *)(void *)window;
		[w makeKeyAndOrderFront:nil];
		int taken = (uintptr_t)(__bridge void *)w.contentView != view;
		if (!taken) {
			[w orderOut:nil]; // the test's window: off the screen again at once
		}
		return taken;
	}
}

static void zz2_window_close(uintptr_t win) {
	@autoreleasepool {
		NSWindow *w = (__bridge_transfer NSWindow *)(void *)win;
		[w close];
		w = nil;
	}
}

// zz2_gio_window_close closes a window made by zz2_gio_window that was not
// taken. Like Gio's, it is releasedWhenClosed and holds one reference, which
// -close drops: no release here.
static void zz2_gio_window_close(uintptr_t win) {
	@autoreleasepool {
		[(__bridge NSWindow *)(void *)win close];
	}
}

static void zz2_content_size(uintptr_t win, double w, double h) {
	@autoreleasepool {
		[(__bridge NSWindow *)(void *)win setContentSize:NSMakeSize(w, h)];
	}
}

static uintptr_t zz2_first_responder(uintptr_t win) {
	return (uintptr_t)(__bridge void *)((__bridge NSWindow *)(void *)win).firstResponder;
}

// zz2_as_gio asks what Gio's driver asks of [view window] (os_macos.go),
// from code of this binary as Gio's is. out: [0] backingScaleFactor,
// [1] the host's, [2] styleMask, [3] isMiniaturized, [4] not nil.
static void zz2_as_gio(uintptr_t view, uintptr_t win, double *out) {
	@autoreleasepool {
		NSView *v = (__bridge NSView *)(void *)view;
		NSWindow *host = (__bridge NSWindow *)(void *)win;
		NSWindow *w = v.window;
		out[0] = [w backingScaleFactor];
		out[1] = host.backingScaleFactor;
		out[2] = (double)[w styleMask];
		out[3] = w.miniaturized;
		out[4] = (w != nil);
	}
}

// zz2_gio_closes is Gio's closeWindow(windowForView(view)): what it does
// when a frame cannot be rendered.
static void zz2_gio_closes(uintptr_t view) {
	@autoreleasepool {
		NSView *v = (__bridge NSView *)(void *)view;
		NSWindow *w = v.window;
		[w performClose:nil];
	}
}

// zz2_window_drop is a host letting go of its window WITHOUT closing it:
// order out, drop the last reference. No NSWindowWillCloseNotification is
// posted. (The window was made releasedWhenClosed = NO and handed out with
// one retained reference.)
static void zz2_window_drop(uintptr_t win) {
	@autoreleasepool {
		NSWindow *w = (__bridge_transfer NSWindow *)(void *)win;
		[w orderOut:nil];
		w = nil;
	}
}

// zz2_window_listed: is a window with this address still among the
// application's windows? Does not touch the address.
static int zz2_window_listed(uintptr_t win) {
	@autoreleasepool {
		for (NSWindow *w in NSApp.windows) {
			if ((uintptr_t)(__bridge void *)w == win) {
				return 1;
			}
		}
		return 0;
	}
}

// zz2_ask_window is Objective-C code of the application's own binary (a
// host's helper, a toolkit, any cgo library) asking a view for its window,
// as any AppKit code may. out: [0] the answer is the window the view is in,
// [1] the answer is an NSWindow, [2] its contentView is not nil,
// [3] its firstResponder is not nil, [4] it says it responds to
// makeFirstResponder:, [5] makeFirstResponder:(the view) answered YES.
static void zz2_ask_window(uintptr_t view, uintptr_t win, int *out) {
	@autoreleasepool {
		NSView *v = (__bridge NSView *)(void *)view;
		NSWindow *host = (__bridge NSWindow *)(void *)win;
		NSWindow *w = [v window];
		out[0] = (w == host);
		out[1] = [w isKindOfClass:[NSWindow class]];
		out[2] = (w.contentView != nil);
		out[3] = (w.firstResponder != nil);
		out[4] = [w respondsToSelector:@selector(makeFirstResponder:)];
		out[5] = [w makeFirstResponder:v];
	}
}

static char *zz2_windows(void) {
	@autoreleasepool {
		NSMutableString *s = [NSMutableString new];
		for (NSWindow *w in NSApp.windows) {
			[s appendFormat:@"%@ %@ visible=%d rc=%ld; ", NSStringFromClass([w class]), w.title, w.isVisible,
			                (long)CFGetRetainCount((__bridge CFTypeRef)w)];
		}
		return strdup(s.UTF8String);
	}
}
*/
import "C"

import (
	"unsafe"

	"github.com/somefunprojects/kaagaz/backend/giosurface/keyhook"
)

// zz2Fake is an embedded view whose native half is the real one and whose
// Gio view has no Gio behind it. Main thread: newZZ2Fake, attach, end.
type zz2Fake struct {
	v   *View
	win uintptr // the host's window, never shown
	nv  uintptr // the fake GioView
}

// newZZ2Fake does what NewView does up to the point where Gio would make
// its window. hostWin 0: a new hidden host window of 900x600.
func newZZ2Fake(hostWin uintptr) *zz2Fake {
	f := &zz2Fake{win: hostWin}
	if f.win == 0 {
		f.win = uintptr(C.zz2_host_window(900, 600, 0))
	}
	v := newView(ViewOptions{Parent: f.win})
	v.native = darwinView{v}
	v.post = postMain
	v.onMain = func() bool { return C.dtv_is_main() != 0 }
	views.Lock()
	if views.byID == nil {
		views.byID, views.byPtr = map[uint64]*View{}, map[uintptr]*View{}
	}
	views.byID[v.id] = v
	views.Unlock()
	views.hook.Do(func() {
		C.dtv_install()
		keyhook.Install(viewKeyHook)
	})
	f.v = v
	return f
}

// attach is Gio making and showing its window for the view: the native half
// takes the fake GioView into the host window. Reports whether it did.
func (f *zz2Fake) attach() bool {
	if C.dtv_facade_installed() == 0 || C.dtv_register(C.uint64_t(f.v.id), C.uintptr_t(f.win)) == 0 {
		return false
	}
	C.dtv_expect(C.uint64_t(f.v.id))
	var w C.uintptr_t
	f.nv = uintptr(C.zz2_gio_window(&w))
	if f.nv == 0 {
		return false
	}
	return C.zz2_show(w, C.uintptr_t(f.nv)) != 0
}

// register is NewView's registration of the parent, alone.
func (f *zz2Fake) register() bool {
	return C.dtv_register(C.uint64_t(f.v.id), C.uintptr_t(f.win)) != 0
}

// end is what View.run does when Gio's loop returns.
func (f *zz2Fake) end() {
	f.v.Close()
	views.Lock()
	delete(views.byID, f.v.id)
	delete(views.byPtr, f.nv)
	views.Unlock()
	C.dtv_detach(C.uint64_t(f.v.id))
	C.dtv_unexpect(C.uint64_t(f.v.id))
	f.v.finish(nil)
}

func zz2HostWindow(w, h float64) uintptr {
	return uintptr(C.zz2_host_window(C.double(w), C.double(h), 0))
}
func zz2GioWindow() (window, view uintptr) {
	var w C.uintptr_t
	view = uintptr(C.zz2_gio_window(&w))
	return uintptr(w), view
}
func zz2Show(window, view uintptr) bool {
	return C.zz2_show(C.uintptr_t(window), C.uintptr_t(view)) != 0
}
func zz2Expect(v *View)             { C.dtv_expect(C.uint64_t(v.id)) }
func zz2WindowClose(win uintptr)    { C.zz2_window_close(C.uintptr_t(win)) }
func zz2GioWindowClose(win uintptr) { C.zz2_gio_window_close(C.uintptr_t(win)) }
func zz2ContentSize(win uintptr, w, h float64) {
	C.zz2_content_size(C.uintptr_t(win), C.double(w), C.double(h))
}
func zz2FirstResponder(win uintptr) uintptr { return uintptr(C.zz2_first_responder(C.uintptr_t(win))) }
func zz2GioCloses(view uintptr)             { C.zz2_gio_closes(C.uintptr_t(view)) }
func zz2AsGio(view, win uintptr) (r [5]float64) {
	var out [5]C.double
	C.zz2_as_gio(C.uintptr_t(view), C.uintptr_t(win), &out[0])
	for i := range out {
		r[i] = float64(out[i])
	}
	return r
}

// Main thread, all of them.

func zz2WindowDrop(win uintptr)        { C.zz2_window_drop(C.uintptr_t(win)) }
func zz2WindowListed(win uintptr) bool { return C.zz2_window_listed(C.uintptr_t(win)) != 0 }

func zz2AskWindow(view, win uintptr) (r [6]bool) {
	var out [6]C.int
	C.zz2_ask_window(C.uintptr_t(view), C.uintptr_t(win), &out[0])
	for i := range out {
		r[i] = out[i] != 0
	}
	return r
}

func zz2Windows() string {
	c := C.zz2_windows()
	defer C.free(unsafe.Pointer(c))
	return C.GoString(c)
}
