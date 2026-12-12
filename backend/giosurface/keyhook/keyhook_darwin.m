//go:build darwin && !ios

#import <AppKit/AppKit.h>

#include "_cgo_export.h"

// All state below is touched on the main thread only.
static id keyhookMonitor;
// One bit per virtual key code whose key-down was consumed, so that the
// matching key-up is dropped as well.
static uint8_t keyhookConsumed[32];
static unsigned long keyhookUps;
// One bit per key code whose key-down was given to the host window (ToHost),
// so that the matching key-up follows it there.
static uint8_t keyhookHosted[32];

// The hook acts only on keys aimed at Gio's view. Keys for anything else in
// the process (an open or save panel, a text field's editor) are left alone.
// "GioView" is the class name in gioui.org/app/os_macos.m.
static BOOL keyhookAimedAtGio(NSEvent *event, id *responder) {
	NSWindow *w = event.window;
	if (w == nil) {
		w = NSApp.keyWindow;
	}
	id fr = w.firstResponder;
	*responder = fr;
	return fr != nil && [NSStringFromClass([fr class]) isEqualToString:@"GioView"];
}

static NSWindow *keyhookWindow(NSEvent *event) {
	NSWindow *w = event.window;
	return w != nil ? w : NSApp.keyWindow;
}

// keyhookToHost gives a key-down to the window's content view, the way
// AppKit would if that view had the keyboard: key equivalents first (view
// hierarchy, then the main menu), then keyDown:.
static void keyhookToHost(NSEvent *event, id from) {
	NSView *host = keyhookWindow(event).contentView;
	if (host == nil || host == from) {
		return;
	}
	NSEventModifierFlags f = event.modifierFlags;
	if (f & (NSEventModifierFlagCommand | NSEventModifierFlagControl)) {
		if ([host performKeyEquivalent:event] || [NSApp.mainMenu performKeyEquivalent:event]) {
			// Taken as a key equivalent: nobody is owed the key-up. AppKit
			// sends none for a Cmd chord, but it does for a Ctrl chord, and
			// that one must not reach the Gio view, which never saw the press.
			if (!(f & NSEventModifierFlagCommand)) {
				keyhookConsumed[event.keyCode / 8] |= (1 << (event.keyCode % 8));
			}
			return;
		}
	}
	[host keyDown:event];
	unsigned short code = event.keyCode;
	if (f & NSEventModifierFlagCommand) {
		// AppKit does not deliver the key-up of a Cmd chord to views. A host
		// that tracks key state (GLFW) would see the key held for ever.
		NSEvent *up = [NSEvent keyEventWithType:NSEventTypeKeyUp
		                               location:event.locationInWindow
		                          modifierFlags:f
		                              timestamp:event.timestamp
		                           windowNumber:event.windowNumber
		                                context:nil
		                             characters:(event.characters ?: @"")
		            charactersIgnoringModifiers:(event.charactersIgnoringModifiers ?: @"")
		                              isARepeat:NO
		                                keyCode:code];
		if (up != nil) {
			[host keyUp:up];
		}
		return;
	}
	keyhookHosted[code / 8] |= (1 << (code % 8));
}

static NSEvent *keyhookHandle(NSEvent *event) {
	unsigned short code = event.keyCode;
	if (code >= 256) {
		return event;
	}
	if (event.type == NSEventTypeKeyUp) {
		if (keyhookHosted[code / 8] & (1 << (code % 8))) {
			keyhookHosted[code / 8] &= ~(1 << (code % 8));
			NSView *host = keyhookWindow(event).contentView;
			if (host != nil) {
				[host keyUp:event];
				return nil;
			}
			return event;
		}
		if (keyhookConsumed[code / 8] & (1 << (code % 8))) {
			keyhookConsumed[code / 8] &= ~(1 << (code % 8));
			keyhookUps++;
			return nil;
		}
		// AppKit gives a view no key-up while Cmd is held: the real one goes
		// to the Gio view too (Gio drops a key it does not hold), and on.
		id fr = nil;
		if ((event.modifierFlags & NSEventModifierFlagCommand) && keyhookAimedAtGio(event, &fr)) {
			[fr keyUp:event];
		}
		return event;
	}
	id fr = nil;
	if (!keyhookAimedAtGio(event, &fr)) {
		return event;
	}
	int composing = 0;
	if ([fr conformsToProtocol:@protocol(NSTextInputClient)]) {
		composing = [(id<NSTextInputClient>)fr hasMarkedText] ? 1 : 0;
	}
	NSString *chars = event.charactersIgnoringModifiers;
	const char *utf8 = chars != nil ? chars.UTF8String : "";
	if (utf8 == NULL) {
		utf8 = "";
	}
	int consume = keyhookGoKeyDown(code, (unsigned long)event.modifierFlags, event.isARepeat ? 1 : 0, (char *)utf8, composing, (uintptr_t)(__bridge void *)fr);
	if (consume == 2) {
		keyhookConsumed[code / 8] &= ~(1 << (code % 8));
		keyhookToHost(event, fr);
		return nil;
	}
	if (consume) {
		keyhookHosted[code / 8] &= ~(1 << (code % 8));
		keyhookConsumed[code / 8] |= (1 << (code % 8));
		return nil;
	}
	// A passed key-down: a key-up owed to the host from an earlier press
	// whose key-up never arrived is forgotten.
	keyhookHosted[code / 8] &= ~(1 << (code % 8));
	// A passed key-down must not leave a stale bit behind from an earlier
	// consumed press whose key-up never arrived (AppKit drops key-ups while
	// Cmd is held).
	keyhookConsumed[code / 8] &= ~(1 << (code % 8));
	return event;
}

static void keyhookOnMain(void (^block)(void)) {
	if ([NSThread isMainThread]) {
		block();
	} else {
		dispatch_async(dispatch_get_main_queue(), block);
	}
}

void keyhookInstall(void) {
	keyhookOnMain(^{
		if (keyhookMonitor != nil) {
			return;
		}
		keyhookMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:(NSEventMaskKeyDown | NSEventMaskKeyUp)
		                                                       handler:^NSEvent *(NSEvent *event) {
			return keyhookHandle(event);
		}];
	});
}

void keyhookRemove(void) {
	keyhookOnMain(^{
		memset(keyhookConsumed, 0, sizeof keyhookConsumed);
		memset(keyhookHosted, 0, sizeof keyhookHosted);
	});
}

unsigned long keyhookSwallowedUps(void) {
	return keyhookUps;
}
