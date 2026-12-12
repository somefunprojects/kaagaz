//go:build darwin && !ios && giosurface_display

package giosurface

// Helpers of the review's display tests (zz_review5_display_test.go). Not a
// _test file because test files cannot use cgo; the build tag keeps it out
// of every normal build.

/*
#import <AppKit/AppKit.h>
#import <QuartzCore/CAMetalLayer.h>
#include <stdint.h>

// zzr_break_renderer makes the view's Metal layer unable to hand out a
// drawable, as a lost or failing GPU device does: [CAMetalLayer
// nextDrawable] then returns nil. Returns 0 if the view has no Metal layer.
static int zzr_break_renderer(uintptr_t view) {
	@autoreleasepool {
		NSView *v = (__bridge NSView *)(void *)view;
		if (![v.layer isKindOfClass:[CAMetalLayer class]]) {
			return 0;
		}
		((CAMetalLayer *)v.layer).device = nil;
		[v setNeedsDisplay:YES];
		return 1;
	}
}

static int zzr_window_visible(uintptr_t win) {
	@autoreleasepool {
		return ((__bridge NSWindow *)(void *)win).isVisible ? 1 : 0;
	}
}

// zzr_full_size_content gives the window the style of an application with a
// unified title bar: the content view extends under the title bar.
static void zzr_full_size_content(uintptr_t win) {
	@autoreleasepool {
		NSWindow *w = (__bridge NSWindow *)(void *)win;
		w.styleMask |= NSWindowStyleMaskFullSizeContentView;
		w.titlebarAppearsTransparent = YES;
	}
}
*/
import "C"

// Main thread, all three.

func zzrBreakRenderer(view uintptr) bool { return C.zzr_break_renderer(C.uintptr_t(view)) != 0 }
func zzrWindowVisible(win uintptr) bool  { return C.zzr_window_visible(C.uintptr_t(win)) != 0 }
func zzrFullSizeContent(win uintptr)     { C.zzr_full_size_content(C.uintptr_t(win)) }
