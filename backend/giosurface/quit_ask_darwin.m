//go:build darwin && !ios

// Asks whether the person's quit may begin (R85). Gio's application
// delegate implements no applicationShouldTerminate:; one is added to its
// class at run time (no Gio code is patched). It calls into Go
// (quit_darwin.go: dtqMayTerminate, quit.go: mayTerminate). Kept apart from
// quit_darwin.m, which tests build on its own with only dtqWillTerminate.

#import <AppKit/AppKit.h>
#import <CoreServices/CoreServices.h>
#import <objc/runtime.h>
#include "quit_ask_darwin.h"
#include "quit_darwin.h"
#include "_cgo_export.h"

// dtqSessionEnds: the quit is the session's (a logout, a restart, a
// shutdown): its Apple event says why (kAEQuitReason). The person's quit
// (cmd-Q, the menu's Quit) is no Apple event, and the Dock's carries no
// reason.
static BOOL dtqSessionEnds(void) {
	NSAppleEventDescriptor *e = [[NSAppleEventManager sharedAppleEventManager] currentAppleEvent];
	if (e == nil || e.eventClass != kCoreEventClass || e.eventID != kAEQuitApplication) {
		return NO;
	}
	return ([e paramDescriptorForKeyword:kAEQuitReason] ?: [e attributeDescriptorForKeyword:kAEQuitReason]) != nil;
}

// The person's quit is asked of the client before it begins; a session's
// never is. NSTerminateCancel hands control back to AppKit, the
// application running on as before the quit.
static NSApplicationTerminateReply dtqShouldTerminate(id self, SEL _cmd, NSApplication *sender) {
	if (dtqSessionEnds()) {
		return NSTerminateNow;
	}
	dtq_hold_quit_moment(1); // before the ask's take moves NSApp.currentEvent off the cmd-Q
	if (dtqMayTerminate()) {
		return NSTerminateNow; // the close path's take reads the same moment
	}
	dtq_hold_quit_moment(0);
	return NSTerminateCancel;
}

// dtq_send_queued is the main thread's take of AppKit's own queue before
// the quit is asked (R85): what was queued before the quit (keys typed
// during a slow frame) is sent, into Gio's router, and what came after it is
// put back, in order, for after the answer (dtq_quit_moment: cmd-Q is
// itself an event, and what is queued came after it). An event posted moments ago is not there yet for
// a poll that does not turn the run loop: the polls share one moment to wait
// in (as dtq_take_queued).
void dtq_send_queued(void) {
	if (![NSThread isMainThread] || !NSApp.running) {
		return;
	}
	NSTimeInterval until = dtq_quit_moment();
	NSDate *soon = [NSDate dateWithTimeIntervalSinceNow:0.05];
	NSMutableArray *later = [NSMutableArray array];
	for (NSEvent *e; (e = [NSApp nextEventMatchingMask:NSEventMaskAny untilDate:soon inMode:NSDefaultRunLoopMode dequeue:YES]) != nil;) {
		if (e.timestamp <= until) {
			[NSApp sendEvent:e];
		} else {
			[later addObject:e];
		}
	}
	for (NSEvent *e in later) {
		[NSApp postEvent:e atStart:NO];
	}
}

void dtq_ask_observe(void) {
	static dispatch_once_t once;
	dispatch_once(&once, ^{
		// Main's delegate is Gio's (set in app.Main, after this): a host's
		// application (an embedded view) is not touched.
		Class del = NSClassFromString(@"GioAppDelegate");
		if (del != nil) {
			class_addMethod(del, @selector(applicationShouldTerminate:), (IMP)dtqShouldTerminate, "Q@:@");
		}
	});
}
