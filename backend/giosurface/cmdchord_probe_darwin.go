//go:build darwin && !ios

package giosurface

// The test rig of cmdchord_darwin.m (cmdchord_darwin_test.go: test files
// cannot use cgo). A view class that answers key-downs as AppKit's text
// input system does for Gio's view: a plain Cmd chord with
// doCommandBySelector:, a Cmd-Option chord with nothing, a key without Cmd
// with insertText:, nothing while a composition is open. No window, no
// display.
//
// The second view (DTVCtrlProbeView, for the Control chord rule) does not
// model the text input system: its keyDown: calls AppKit's own
// interpretKeyEvents:, as Gio's view does. It needs the main thread
// (ctrlchord_darwin_test.go runs it in a child process, from init).

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#import <objc/runtime.h>
#include <stdlib.h>
#include <string.h>
#include "cmdchord_darwin.h"

static int dtvProbeCommands, dtvProbeInserts, dtvProbeMarked;

static void dtvProbeKeyDown(id self, SEL _cmd, NSEvent *e) {
	NSEventModifierFlags f = e.modifierFlags;
	if (dtvProbeMarked) {
		// An input method composition is open (hasMarkedText) and it holds
		// the chord without a word: no answer, so only the fix's !composing
		// guard keeps the noop: away (an answer here would hide a missing
		// guard).
		return;
	}
	if ((f & NSEventModifierFlagCommand) && (f & NSEventModifierFlagOption)) {
		return; // the text input system's silence
	}
	if (f & NSEventModifierFlagCommand) {
		[self doCommandBySelector:@selector(noop:)];
		return;
	}
	[self insertText:e.characters replacementRange:NSMakeRange(NSNotFound, 0)];
}
static void dtvProbeDoCommand(id self, SEL _cmd, SEL a) { dtvProbeCommands++; }
static void dtvProbeInsert(id self, SEL _cmd, id s, NSRange r) { dtvProbeInserts++; }
static void dtvProbeSetMarked(id self, SEL _cmd, id s, NSRange a, NSRange b) {}
static BOOL dtvProbeHasMarked(id self, SEL _cmd) { return dtvProbeMarked != 0; }

static Class dtvProbeClass(void) {
	static Class c;
	if (c != Nil) {
		return c;
	}
	c = objc_allocateClassPair([NSView class], "DTVChordProbeView", 0);
	class_addMethod(c, @selector(keyDown:), (IMP)dtvProbeKeyDown, "v@:@");
	class_addMethod(c, @selector(doCommandBySelector:), (IMP)dtvProbeDoCommand, "v@::");
	class_addMethod(c, @selector(insertText:replacementRange:), (IMP)dtvProbeInsert, "v@:@{_NSRange=QQ}");
	class_addMethod(c, @selector(setMarkedText:selectedRange:replacementRange:), (IMP)dtvProbeSetMarked, "v@:@{_NSRange=QQ}{_NSRange=QQ}");
	class_addMethod(c, @selector(hasMarkedText), (IMP)dtvProbeHasMarked, "c@:");
	objc_registerClassPair(c);
	return c;
}

// dtv_chord_probe sends one key-down (key code, characters, modifier flags)
// to a probe view, with an input method composition open if marked, the fix
// installed on the probe class if install. out: [0] doCommandBySelector:
// calls, [1] insertText: calls, [2] the fix is installed.
static void dtv_chord_probe(int install, unsigned short code, const char *chars, unsigned long mods, int marked, int *out) {
	@autoreleasepool {
		Class c = dtvProbeClass();
		out[2] = install ? dtv_chord_install(c) : 0;
		NSView *v = [[c alloc] initWithFrame:NSMakeRect(0, 0, 10, 10)];
		NSString *s = [NSString stringWithUTF8String:chars];
		NSEvent *e = [NSEvent keyEventWithType:NSEventTypeKeyDown
		                              location:NSZeroPoint
		                         modifierFlags:mods
		                             timestamp:0
		                          windowNumber:0
		                               context:nil
		                            characters:s
		           charactersIgnoringModifiers:s
		                             isARepeat:NO
		                               keyCode:code];
		dtvProbeCommands = dtvProbeInserts = 0;
		dtvProbeMarked = marked;
		[v keyDown:e];
		dtvProbeMarked = 0;
		out[0] = dtvProbeCommands;
		out[1] = dtvProbeInserts;
	}
}
static int dtvCtrlProbeCommands, dtvCtrlProbeMarked;
static NSMutableString *dtvCtrlProbeText;

@interface DTVCtrlProbeView : NSView <NSTextInputClient>
@end

@implementation DTVCtrlProbeView
- (void)keyDown:(NSEvent *)e { [self interpretKeyEvents:@[ e ]]; }
- (void)doCommandBySelector:(SEL)a { dtvCtrlProbeCommands++; }
- (void)insertText:(id)s replacementRange:(NSRange)r {
	NSString *str = [s isKindOfClass:[NSAttributedString class]] ? [(NSAttributedString *)s string] : s;
	[dtvCtrlProbeText appendString:str];
}
- (void)insertText:(id)s { [self insertText:s replacementRange:NSMakeRange(NSNotFound, 0)]; }
- (void)setMarkedText:(id)s selectedRange:(NSRange)a replacementRange:(NSRange)b {}
- (void)unmarkText { dtvCtrlProbeMarked = 0; }
- (NSRange)selectedRange { return NSMakeRange(0, 0); }
- (NSRange)markedRange { return dtvCtrlProbeMarked ? NSMakeRange(0, 1) : NSMakeRange(NSNotFound, 0); }
- (BOOL)hasMarkedText { return dtvCtrlProbeMarked != 0; }
- (NSAttributedString *)attributedSubstringForProposedRange:(NSRange)r actualRange:(NSRangePointer)a { return nil; }
- (NSArray<NSAttributedStringKey> *)validAttributesForMarkedText { return @[]; }
- (NSRect)firstRectForCharacterRange:(NSRange)r actualRange:(NSRangePointer)a { return NSZeroRect; }
- (NSUInteger)characterIndexForPoint:(NSPoint)p { return NSNotFound; }
- (BOOL)acceptsFirstResponder { return YES; }
@end

// dtv_ctrl_probe sends one key-down to the real-AppKit probe view, the fix
// installed on its class if install, a composition open if marked. out: [0] doCommandBySelector: calls, [1] the fix
// is installed. text: what insertText: got, UTF-8, at most n-1 bytes.
static void dtv_ctrl_probe(int install, unsigned short code, const char *chars, const char *ign, unsigned long mods, int marked, int *out, char *text, int n) {
	@autoreleasepool {
		[NSApplication sharedApplication];
		Class c = [DTVCtrlProbeView class];
		out[1] = install ? dtv_chord_install(c) : 0;
		NSView *v = [[c alloc] initWithFrame:NSMakeRect(0, 0, 10, 10)];
		NSEvent *e = [NSEvent keyEventWithType:NSEventTypeKeyDown
		                              location:NSZeroPoint
		                         modifierFlags:mods
		                             timestamp:0
		                          windowNumber:0
		                               context:nil
		                            characters:[NSString stringWithUTF8String:chars]
		           charactersIgnoringModifiers:[NSString stringWithUTF8String:ign]
		                             isARepeat:NO
		                               keyCode:code];
		dtvCtrlProbeCommands = 0;
		dtvCtrlProbeMarked = marked;
		dtvCtrlProbeText = [NSMutableString string];
		[v keyDown:e];
		dtvCtrlProbeMarked = 0;
		out[0] = dtvCtrlProbeCommands;
		strlcpy(text, dtvCtrlProbeText.UTF8String, n);
		dtvCtrlProbeText = nil;
	}
}
*/
import "C"

import "unsafe"

// chordProbe: see dtv_chord_probe. Main thread not needed: no window, and
// the probe class is its own.
func chordProbe(install bool, code uint16, chars string, mods uint64, marked bool) (commands, inserts int, installed bool) {
	cs := C.CString(chars)
	defer C.free(unsafe.Pointer(cs))
	var out [3]C.int
	b := func(v bool) C.int {
		if v {
			return 1
		}
		return 0
	}
	C.dtv_chord_probe(b(install), C.ushort(code), cs, C.ulong(mods), b(marked), &out[0])
	return int(out[0]), int(out[1]), out[2] != 0
}

// chordInstalledOnGio: the fix is on Gio's GioView (after the first view).
func chordInstalledOnGio() bool { return C.dtv_chord_installed() != 0 }

// ctrlProbe: see dtv_ctrl_probe, with no composition open. Main thread.
// chars is the event's characters (what the layout makes of the key with
// the modifiers held), ign its charactersIgnoringModifiers.
func ctrlProbe(install bool, code uint16, chars, ign string, mods uint64) (commands int, typed string, installed bool) {
	return ctrlProbeMarked(install, code, chars, ign, mods, false)
}

// ctrlProbeMarked: ctrlProbe with a composition open if marked.
func ctrlProbeMarked(install bool, code uint16, chars, ign string, mods uint64, marked bool) (commands int, typed string, installed bool) {
	cs, ci := C.CString(chars), C.CString(ign)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ci))
	var out [2]C.int
	var buf [64]C.char
	b := func(v bool) C.int {
		if v {
			return 1
		}
		return 0
	}
	C.dtv_ctrl_probe(b(install), C.ushort(code), cs, ci, C.ulong(mods), b(marked), &out[0], &buf[0], C.int(len(buf)))
	return int(out[0]), C.GoString(&buf[0]), out[1] != 0
}
