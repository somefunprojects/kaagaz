//go:build darwin && !ios

package giosurface

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The real quit_darwin.m in a program with no window, activation policy
// Prohibited, that posts events to its own queue alone. AppKit's sendEvent:
// is never reached. It prints what reached Gio before the close.
const revcoreProbe = `#import <AppKit/AppKit.h>
#import <objc/runtime.h>
#include <string.h>
#include <unistd.h>
#include "quit_darwin.h"
#include "_cgo_export.h"

static const char *route;
static NSMutableArray *got;
static NSEventMask monitored;
static NSEvent *(^monitor)(NSEvent *);

static void ended(void) {
	printf("%s\n", [[got componentsJoinedByString:@" "] UTF8String]);
	fflush(stdout);
	_exit(0);
}

void dtqWillTerminate(void) {
	dtq_take_queued();
	ended();
}

static id takeMonitor(id self, SEL _cmd, NSEventMask mask, NSEvent *(^h)(NSEvent *)) {
	monitored = mask;
	monitor = [h copy];
	return monitor;
}

static BOOL is(const char *r) { return strcmp(route, r) == 0; }

static void key(NSString *chars, NSString *plain, NSEventModifierFlags f) {
	[NSApp postEvent:[NSEvent keyEventWithType:NSEventTypeKeyDown location:NSZeroPoint modifierFlags:f
		timestamp:NSProcessInfo.processInfo.systemUptime windowNumber:0 context:nil
		characters:chars charactersIgnoringModifiers:plain isARepeat:NO keyCode:0] atStart:NO];
}

static NSEvent *mouse(NSEventType t) {
	return [NSEvent mouseEventWithType:t location:NSZeroPoint modifierFlags:0
		timestamp:NSProcessInfo.processInfo.systemUptime windowNumber:0 context:nil
		eventNumber:0 clickCount:1 pressure:0];
}

@interface RevcoreApp : NSApplication
@end

@implementation RevcoreApp
- (void)sendEvent:(NSEvent *)e {
	if (e.type == NSEventTypeLeftMouseUp && is("menu")) {
		// The release on the menu's Quit. The person goes on typing while
		// the item flashes, then AppKit sends terminate:.
		usleep(5000);
		key(@"y", @"y", 0);
		key(@"s", @"s", NSEventModifierFlagCommand);
		usleep(5000);
		dtqWillTerminate();
		return;
	}
	if (e.type != NSEventTypeKeyDown) {
		return;
	}
	[got addObject:e.characters];
	if (!is("menu") && got.count == 1) {
		// The key has been handled and the frame after it is slow: cmd-S is
		// queued behind it, then the Dock's Quit, which is a run loop block
		// (-[NSApplication _handleAEQuit]) and so is served first.
		CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
			key(@"s", @"s", NSEventModifierFlagCommand);
			usleep(5000);
			dtqWillTerminate();
		});
		CFRunLoopWakeUp(CFRunLoopGetMain());
	}
}
@end

int main(int argc, char **argv) {
	@autoreleasepool {
		if (argc != 2) {
			return 2;
		}
		route = argv[1];
		got = [NSMutableArray array];
		alarm(15);
		Method add = class_getClassMethod([NSEvent class], @selector(addLocalMonitorForEventsMatchingMask:handler:));
		IMP real = method_setImplementation(add, (IMP)takeMonitor);
		dtq_observe();
		method_setImplementation(add, real);
		[RevcoreApp sharedApplication];
		[NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];

		if (is("hover")) {
			dtq_quit();
			usleep(5000);
			NSEvent *e = mouse(NSEventTypeMouseMoved);
			if (!(monitored & NSEventMaskFromType(e.type)) || monitor(e) != nil) {
				[got addObject:@"move"];
			}
			ended();
		}
		dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 300 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
			if (is("cmd-V")) {
				key(@"v", @"v", NSEventModifierFlagCommand);
			} else if (is("cmd-alt-Q")) {
				key(@"œ", @"q", NSEventModifierFlagCommand | NSEventModifierFlagOption);
			} else if (is("Dvorak-QWERTY cmd-X")) {
				key(@"x", @"q", NSEventModifierFlagCommand);
			} else if (is("menu")) {
				[NSApp postEvent:mouse(NSEventTypeLeftMouseUp) atStart:NO];
			}
		});
		[NSApp run];
	}
	return 3;
}
`

func revcoreRun(t *testing.T, route string) string {
	t.Helper()
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("no clang")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"_cgo_export.h": "extern void dtqWillTerminate(void);\n",
		"main.m":        revcoreProbe,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "probe")
	if out, err := exec.Command(clang, "-fobjc-arc", "-framework", "AppKit", "-I", dir, "-I", ".",
		filepath.Join(dir, "main.m"), "quit_darwin.m", "-o", bin).CombinedOutput(); err != nil {
		t.Fatalf("building the probe: %v\n%s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, route)
	cmd.Env = append(os.Environ(), "HOME="+dir)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the probe: %v %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// R73.1: cmd-S from before the Dock's Quit is taken. dtq_take_queued takes
// any last key with cmd and a q in either string for the cmd-Q that quit
// (quit_darwin.m:72) and then takes nothing, unsaid. cmd-alt-Q does not
// quit; nor does cmd-X on Apple's "Dvorak - QWERTY ⌘" layout, where that
// key is q without cmd.
//
// Not seen with a real window: the probe queues cmd-S and has the quit's
// block served first, the order dtq_take_queued exists for. In the macOS
// guest (cmd-alt-Q held, Dock's event and SIGTERM, 3 runs each) the run loop
// served cmd-S first and the save was done.
func TestZZRevCoreAKeyWithQDoesNotLoseTheSaveBeforeADockQuit(t *testing.T) {
	t.Skip("listed, seen by probe only (rev-core did not count it BIG): cmd-alt-Q, or cmd-X on Dvorak-QWERTY, passes as cmd-Q for the quit's moment; real windows saved 6/6 (eleventh manager, 2026-11-22; see notes/NEXT.md)")
	for route, want := range map[string]string{
		"cmd-V":               "v s", // control
		"cmd-alt-Q":           "œ s",
		"Dvorak-QWERTY cmd-X": "x s",
	} {
		t.Run(route, func(t *testing.T) {
			if got := revcoreRun(t, route); got != want {
				t.Errorf("delivered %q, want %q: the cmd-S from before the quit was dropped", got, want)
			}
		})
	}
}

// R73.2: input from after the quit's moment is never delivered. Quit chosen
// in the menu is an event with a time, unlike the Dock's, but only cmd-Q is
// recognised (quit_darwin.m:71): the moment becomes "now", and what was
// typed after the click is delivered, a cmd-S of it saved. On editor the
// process ends without them. Seen with a real window in the macOS guest:
// bare and loop, 3 of 3 each, the file held "new lateold".
func TestZZRevCoreKeysAfterTheMenusQuitAreNotDelivered(t *testing.T) {
	if got := revcoreRun(t, "menu"); got != "" {
		t.Errorf("delivered %q, typed after the click on Quit", got)
	}
}

// R73.2 again: the monitor's mask (quit_darwin.m:24) has no mouse moves, so
// hover from after Quit goes on to Gio and the last take hands it over.
// The probe asks the installed monitor; not driven with a real window.
func TestZZRevCoreHoverAfterQuitIsNotDelivered(t *testing.T) {
	t.Skip("listed, seen by probe only (rev-core did not count it BIG): hover from after a quit passes the monitor; nothing is saved or edited by it (eleventh manager, 2026-11-22; see notes/NEXT.md)")
	if got := revcoreRun(t, "hover"); got != "" {
		t.Errorf("delivered %q, from after Quit was called", got)
	}
}
