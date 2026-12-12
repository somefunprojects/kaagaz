// The quit's moment (R73, promise 4) against the real quit_darwin.m, built
// by quit_moment_darwin_test.go. No window, activation policy Prohibited,
// and every event is posted by this process to its own queue only.
//
// It prints the key codes that got past the application's -sendEvent: (so
// to Gio) before the close began, in their order. AppKit runs local
// monitors at the top of that method; the probe takes the monitor that is
// installed and runs it there, so that no event goes on into AppKit (a key
// with no window beeps).

#import <AppKit/AppKit.h>
#import <objc/runtime.h>
#include <string.h>
#include <unistd.h>
#include "quit_darwin.h"
#include "_cgo_export.h"

static const char *route;
static NSMutableArray *got;

static void key(unsigned short code, NSString *s, NSEventModifierFlags f);
static void after(void);
static BOOL is(const char *r);
static NSWindow *window; // for "a click in the window" alone; never ordered in

// Of the menu's two ways (macOS 26.6.2 guest, real clicks): press, drag and
// release leaves the release the application's current event when the
// action is sent; click on the title, click on the item leaves the press on
// the item. Both come with no window.
enum { pickedItem = 7 };

static void ended(void) {
	printf("%s\n", [[got componentsJoinedByString:@" "] UTF8String]);
	fflush(stdout);
	_exit(0);
}

void dtqWillTerminate(void) {
	dtq_take_queued();
	ended();
}

static NSEventMask monitored;
static NSEvent *(^monitor)(NSEvent *);

// takeMonitor stands in for +addLocalMonitorForEventsMatchingMask:handler:.
static id takeMonitor(id self, SEL _cmd, NSEventMask mask, NSEvent *(^h)(NSEvent *)) {
	monitored = mask;
	monitor = [h copy];
	return monitor;
}

@interface MomentApp : NSApplication
@end

@implementation MomentApp
- (void)sendEvent:(NSEvent *)e {
	if (monitor != nil && (monitored & NSEventMaskFromType(e.type)) && monitor(e) == nil) {
		return;
	}
	if (e.type == NSEventTypeKeyDown) {
		if (e.keyCode == 12) { // cmd-Q: the menu's key equivalent
			dtqWillTerminate();
		}
		[got addObject:@(e.keyCode).stringValue];
	} else if (e.type == NSEventTypeLeftMouseDown && e.eventNumber == pickedItem) { // click, click on the menu's Quit
		usleep(5000);
		after();
		usleep(5000);
		dtqWillTerminate();
	} else if (e.type == NSEventTypeLeftMouseDown) {
		[got addObject:@"click"];
	} else if (e.type == NSEventTypeScrollWheel) {
		[got addObject:@"scroll"];
	} else if (e.type == NSEventTypeLeftMouseUp && window == nil) { // the release on the menu's Quit
		usleep(5000);
		after(); // typed while the item flashes
		usleep(5000);
		dtqWillTerminate();
	} else if (e.type == NSEventTypeLeftMouseUp) { // a click in the window; the frame after it is slow
		CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
			key(1, @"s", NSEventModifierFlagCommand);
			usleep(5000);
			dtqWillTerminate(); // the Dock's Quit, served ahead of that cmd-S
		});
		CFRunLoopWakeUp(CFRunLoopGetMain());
	}
}
@end

static void key(unsigned short code, NSString *s, NSEventModifierFlags f) {
	[NSApp postEvent:[NSEvent keyEventWithType:NSEventTypeKeyDown location:NSZeroPoint modifierFlags:f
		timestamp:NSProcessInfo.processInfo.systemUptime windowNumber:0 context:nil
		characters:s charactersIgnoringModifiers:s isARepeat:NO keyCode:code] atStart:NO];
}

static void press(void) {
	[NSApp postEvent:[NSEvent mouseEventWithType:NSEventTypeLeftMouseDown location:NSZeroPoint modifierFlags:0
		timestamp:NSProcessInfo.processInfo.systemUptime windowNumber:0 context:nil
		eventNumber:0 clickCount:1 pressure:1] atStart:NO];
}

static void release(NSInteger windowNumber) {
	[NSApp postEvent:[NSEvent mouseEventWithType:NSEventTypeLeftMouseUp location:NSZeroPoint modifierFlags:0
		timestamp:NSProcessInfo.processInfo.systemUptime windowNumber:windowNumber context:nil
		eventNumber:0 clickCount:1 pressure:0] atStart:NO];
}

static void pick(void) {
	[NSApp postEvent:[NSEvent mouseEventWithType:NSEventTypeLeftMouseDown location:NSZeroPoint modifierFlags:0
		timestamp:NSProcessInfo.processInfo.systemUptime windowNumber:0 context:nil
		eventNumber:pickedItem clickCount:1 pressure:1] atStart:NO];
}

// before and after are what the person does on each side of the moment:
// text, a click, paste, save.
static void before(void) {
	key(7, @"x", 0);
	press();
	key(9, @"v", NSEventModifierFlagCommand);
	key(1, @"s", NSEventModifierFlagCommand);
}

static void after(void) {
	key(16, @"y", 0);
	press();
	key(35, @"p", NSEventModifierFlagCommand);
	key(31, @"o", NSEventModifierFlagCommand);
}

static BOOL is(const char *r) { return strcmp(route, r) == 0; }

int main(int argc, char **argv) {
	@autoreleasepool {
		if (argc != 2) {
			return 2;
		}
		route = argv[1];
		got = [NSMutableArray array];
		alarm(15);
		// only around dtq_observe: AppKit installs monitors of its own
		Method add = class_getClassMethod([NSEvent class], @selector(addLocalMonitorForEventsMatchingMask:handler:));
		IMP real = method_setImplementation(add, (IMP)takeMonitor);
		dtq_observe(); // as Main does, before the application runs
		method_setImplementation(add, real);
		[MomentApp sharedApplication];
		[NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];

		dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 300 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
			if (is("a click in the window, then the Dock")) {
				window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 50, 50) styleMask:NSWindowStyleMaskBorderless
					backing:NSBackingStoreBuffered defer:NO];
				window.releasedWhenClosed = NO;
				release(window.windowNumber);
				return;
			}
			if (is("menu, idle")) {
				before();
				usleep(5000);
				release(0);
				return;
			}
			if (is("menu by two clicks, idle")) {
				before();
				usleep(5000);
				pick();
				return;
			}
			if (is("quit, idle")) {
				before();
				// the main thread is at its run loop when the signal comes
				dispatch_async(dispatch_get_global_queue(0, 0), ^{
					usleep(120000);
					dtq_quit();
					usleep(2000); // the next keys, before the process has ended
					after();
				});
				return;
			}
			// The rest: the main thread is in a slow frame while all of it queues.
			CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
				before();
				usleep(5000);
				if (is("quit, busy")) {
					dtq_quit();
				} else if (is("cmd-Q, busy")) {
					key(12, @"q", NSEventModifierFlagCommand);
				} else if (is("cmd-Q, then a signal")) {
					key(12, @"q", NSEventModifierFlagCommand);
					usleep(5000);
					after();
					usleep(5000);
					dtq_quit();
					return;
				} else if (is("menu, busy")) {
					release(0);
				} else if (is("menu by two clicks, busy")) {
					pick();
				} else if (is("menu, then cmd-Q")) {
					release(0);
					usleep(5000);
					key(12, @"q", NSEventModifierFlagCommand);
				} else if (is("menu, then a signal")) {
					release(0);
					usleep(5000);
					after();
					usleep(5000);
					dtq_quit();
					return;
				} else if (is("a signal, then the menu")) {
					dtq_quit();
					usleep(5000);
					release(0);
				} else if (is("a signal, then cmd-Q")) {
					dtq_quit();
					usleep(5000);
					key(12, @"q", NSEventModifierFlagCommand);
				} else {
					_exit(2);
				}
				usleep(5000);
				after();
				usleep(20000);
			});
			CFRunLoopWakeUp(CFRunLoopGetMain());
		});
		[NSApp run];
	}
	return 3;
}
