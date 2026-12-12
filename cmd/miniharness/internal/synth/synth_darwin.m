// See synth_darwin.go. Each function drains its own autorelease pool.
#import <AppKit/AppKit.h>
#import <objc/runtime.h>
#include <stdint.h>

static NSWindow *W(uintptr_t w) { return (__bridge NSWindow *)(void *)w; }

int synth_views(uintptr_t win, double *out, int max) {
	@autoreleasepool {
		NSView *c = W(win).contentView;
		Class gv = NSClassFromString(@"GioView");
		int n = 0;
		for (NSView *v in c.subviews) {
			if (!gv || ![v isKindOfClass:gv] || n >= max) continue;
			NSRect r = [v convertRect:v.bounds toView:c];
			double y = c.isFlipped ? r.origin.y : c.bounds.size.height - r.origin.y - r.size.height;
			double *o = out + n * 5;
			o[0] = r.origin.x; o[1] = y; o[2] = r.size.width; o[3] = r.size.height;
			o[4] = v.isHiddenOrHasHiddenAncestor ? 1 : 0;
			n++;
		}
		return n;
	}
}

double synth_content_width(uintptr_t win) {
	@autoreleasepool {
		return W(win).contentView.bounds.size.width;
	}
}

void synth_click(uintptr_t win, double x, double y) {
	@autoreleasepool {
		NSWindow *w = W(win);
		NSView *c = w.contentView;
		NSPoint p = [c convertPoint:NSMakePoint(x, c.isFlipped ? y : c.bounds.size.height - y) toView:nil];
		// The pointer comes to the place first, as a person's does. GLFW
		// (Fyne) learns where the pointer is only from moves (its mouseDown
		// carries no position), so a click with no move before it lands on
		// whatever Fyne last saw under the pointer: a click on the terminal
		// then taps nothing and Fyne's focus ends nil. The move goes to the
		// view under the point, as AppKit's tracking does for a real
		// pointer; a posted mouseMoved is routed only in the key window.
		NSEvent *mv = [NSEvent mouseEventWithType:NSEventTypeMouseMoved
		                                 location:p
		                            modifierFlags:0
		                                timestamp:[[NSProcessInfo processInfo] systemUptime]
		                             windowNumber:w.windowNumber
		                                  context:nil
		                              eventNumber:0
		                               clickCount:0
		                                 pressure:0];
		[[c hitTest:[c.superview convertPoint:p fromView:nil]] mouseMoved:mv]; // hitTest: takes the superview's coordinates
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
			[NSApp postEvent:e atStart:NO];
		}
	}
}

void synth_key(uintptr_t win, const char *chars, unsigned short code, unsigned long mods) {
	@autoreleasepool {
		NSWindow *w = W(win);
		NSString *s = [NSString stringWithUTF8String:chars];
		for (int up = 0; up < 2; up++) {
			NSEvent *e = [NSEvent keyEventWithType:(up ? NSEventTypeKeyUp : NSEventTypeKeyDown)
			                              location:NSZeroPoint
			                         modifierFlags:mods
			                             timestamp:[[NSProcessInfo processInfo] systemUptime]
			                          windowNumber:w.windowNumber
			                               context:nil
			                            characters:s
			           charactersIgnoringModifiers:s
			                             isARepeat:NO
			                               keyCode:code];
			[NSApp postEvent:e atStart:NO];
		}
	}
}

// synth_key_info writes whether win is the key window and its first
// responder's class name (at most n bytes, NUL-terminated).
int synth_key_info(uintptr_t win, char *buf, int n) {
	@autoreleasepool {
		NSWindow *w = W(win);
		const char *s = w.firstResponder ? class_getName([w.firstResponder class]) : "nil";
		snprintf(buf, n, "%s", s);
		return w.isKeyWindow ? 1 : 0;
	}
}

// synth_screen_locked: the console session's screen is locked (a window
// then cannot become key, so no key reaches the editor).
int synth_screen_locked(void) {
	@autoreleasepool {
		CFDictionaryRef d = CGSessionCopyCurrentDictionary();
		if (!d) return 0;
		CFBooleanRef b = CFDictionaryGetValue(d, CFSTR("CGSSessionScreenIsLocked"));
		int locked = b && CFBooleanGetValue(b);
		CFRelease(d);
		return locked;
	}
}
