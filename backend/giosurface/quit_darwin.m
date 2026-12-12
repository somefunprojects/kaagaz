//go:build darwin && !ios

// Hears that the application is terminating. -[NSApplication terminate:]
// (cmd-Q in Gio's menu, the Dock, a logout) posts
// NSApplicationWillTerminateNotification on the main thread; when the
// observers have returned it closes the windows and exits the process. No
// DestroyEvent comes of that in time. The observer calls into Go
// (quit_darwin.go: dtqWillTerminate), which runs the window's OnClose and
// then exits the process itself: for a window of Main's it does not return.

#import <AppKit/AppKit.h>
#include <stdatomic.h>
#include "quit_darwin.h"
#include "_cgo_export.h"

// The quit's moment, for Quit: when it was called, set on the caller's
// thread and not when the main thread gets round to it (R73, promise 4). 0:
// Quit was not called. The first call is the moment.
static _Atomic NSTimeInterval dtqAskedAt;

// dtqInput is what the person sends: what is dropped after the moment. The
// end of something begun before it (a key or button up) still goes through.
static const NSEventMask dtqInput = NSEventMaskKeyDown | NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown |
	NSEventMaskOtherMouseDown | NSEventMaskLeftMouseDragged | NSEventMaskRightMouseDragged |
	NSEventMaskOtherMouseDragged | NSEventMaskScrollWheel;

void dtq_observe(void) {
	static id monitor;
	if (monitor == nil && [NSThread isMainThread]) { // Main's: the run loop serves events ahead of Quit's block
		monitor = [NSEvent addLocalMonitorForEventsMatchingMask:dtqInput handler:^NSEvent *(NSEvent *e) {
			NSTimeInterval at = atomic_load(&dtqAskedAt);
			return at != 0 && e.timestamp > at ? nil : e;
		}];
	}
	static dispatch_once_t once;
	dispatch_once(&once, ^{
		[[NSNotificationCenter defaultCenter] addObserverForName:NSApplicationWillTerminateNotification
		                                                  object:nil
		                                                   queue:nil
		                                              usingBlock:^(NSNotification *note) {
			dtqWillTerminate();
		}];
	});
}

void dtq_quit(void) {
	@autoreleasepool {
		NSTimeInterval never = 0;
		atomic_compare_exchange_strong(&dtqAskedAt, &never, NSProcessInfo.processInfo.systemUptime);
		dispatch_async(dispatch_get_main_queue(), ^{
			dtqWillTerminate();
		});
	}
}

// A quit that does not come as an event overtakes the events queued behind
// a slow frame: the Dock's and a logout's Apple event schedules terminate:
// as a run loop block (-[NSApplication _handleAEQuit]), and Quit is a
// dispatch block. Those events are sent first, in their order, so that a
// cmd-S among them is in Gio's router when the close path takes it (R73.1).
// cmd-Q is itself an event: what is still queued came after it, whatever
// was asked since. So is the menu's Quit by mouse: its moment is the press
// on the item (click, click) or the release on it (press, drag, release),
// which come with no window, never ours (a click in ours may well be the
// last event before the Dock's Quit). By keys it has none here (README). The
// Apple event carries no such moment for us, so for it the moment is when
// the main thread got to it (README, NOT DONE).
// dtqQuitAt is the quit's moment while the person's quit is asked and,
// allowed, ends (dtq_hold_quit_moment): the ask's take (quit_ask_darwin.m)
// moves NSApp.currentEvent off the cmd-Q, and the close path's take below
// must still know it. 0: none held.
static _Atomic NSTimeInterval dtqQuitAt;

// dtq_quit_moment is the quit's moment, one notion for every take: what was
// queued after it came after the quit and is never handled.
double dtq_quit_moment(void) {
	NSTimeInterval held = atomic_load(&dtqQuitAt);
	if (held != 0) {
		return held;
	}
	NSEvent *now = NSApp.currentEvent;
	if (now.type == NSEventTypeKeyDown && (now.modifierFlags & NSEventModifierFlagCommand) &&
	    ([now.characters.lowercaseString isEqualToString:@"q"] || [now.charactersIgnoringModifiers.lowercaseString isEqualToString:@"q"])) {
		return now.timestamp;
	}
	NSTimeInterval until = atomic_load(&dtqAskedAt);
	if ((now.type == NSEventTypeLeftMouseDown || now.type == NSEventTypeLeftMouseUp) && now.window == nil &&
	    (until == 0 || now.timestamp < until)) {
		until = now.timestamp; // the menu's Quit
	}
	return until != 0 ? until : NSProcessInfo.processInfo.systemUptime;
}

void dtq_hold_quit_moment(int hold) {
	atomic_store(&dtqQuitAt, 0);
	if (hold) {
		atomic_store(&dtqQuitAt, dtq_quit_moment());
	}
}

void dtq_take_queued(void) {
	if (![NSThread isMainThread] || !NSApp.running) {
		return;
	}
	NSTimeInterval until = dtq_quit_moment();
	// An event posted moments ago is not yet there for a poll that does not
	// turn the run loop (untilDate in the past finds none): the polls share
	// one moment to wait in, and past it take only what is already queued.
	NSDate *soon = [NSDate dateWithTimeIntervalSinceNow:0.05];
	for (;;) {
		@autoreleasepool {
			NSEvent *e = [NSApp nextEventMatchingMask:NSEventMaskAny untilDate:soon inMode:NSDefaultRunLoopMode dequeue:YES];
			if (e == nil) {
				return;
			}
			if (e.timestamp <= until) {
				[NSApp sendEvent:e];
			}
		}
	}
}

int dtq_copy(const char *text, long len) {
	@autoreleasepool {
		// Every UTF-8 decoder here drops a leading U+FEFF as a byte order mark
		// (CFStringCreateWithBytes also with isExternalRepresentation false),
		// so the text is decoded behind one character, which is then cut off.
		NSMutableData *d = [NSMutableData dataWithBytes:"." length:1];
		[d appendBytes:(len ? text : "") length:(NSUInteger)len];
		NSString *s = [[[NSString alloc] initWithData:d encoding:NSUTF8StringEncoding] substringFromIndex:1];
		if (s == nil) {
			return 0;
		}
		NSPasteboard *p = NSPasteboard.generalPasteboard;
		[p declareTypes:@[ NSPasteboardTypeString ] owner:nil];
		return [p setString:s forType:NSPasteboardTypeString];
	}
}

void dtq_post(void) {
	@autoreleasepool {
		[[NSNotificationCenter defaultCenter] postNotificationName:NSApplicationWillTerminateNotification object:nil];
	}
}
