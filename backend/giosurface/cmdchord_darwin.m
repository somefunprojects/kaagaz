//go:build darwin && !ios

// Every Cmd chord reaches Gio as a key press (mactriage, 2026-11-21).
//
// Gio v0.10.3's -[GioView keyDown:] hands every key-down to the text input
// system (interpretKeyEvents:) and, when Cmd is held, sends no key press of
// its own: it counts on the text input system answering with
// doCommandBySelector:, from which it makes the press (gio_onKeys,
// gio_onCommandBySelector in os_macos.go). The text input system answers a
// plain Cmd chord (Cmd-S: noop:) but answers nothing at all for a chord
// with Cmd and Option (Cmd-Option-C, with characters "ç" from a real
// keyboard or "c"): the press is lost and only its release reaches Gio, so
// no editor key with cmd-alt works (the comment key cmd-alt-C among them).
// Seen in the macOS 26 guest by a trace of the GioView's methods; the drop
// is AppKit's text input system, not the display.
//
// The fix wraps -[GioView keyDown:]: a key-down with Cmd, while no input
// method composition is open, to which the text input system gave no answer
// (no doCommandBySelector:, insertText: or setMarkedText:) gets the
// doCommandBySelector:@selector(noop:) the text input system gives a plain
// Cmd chord. Gio still holds the event's characters and modifiers
// (cmdKeys, set before interpretKeyEvents: and cleared only by
// gio_onCommandBySelector), so it makes the press exactly as for Cmd-S. A
// chord the text input system did answer is left alone: one press, never
// two.
//
// A Control chord types nothing (2026-12-02). The text input system answers
// a Control chord no key binding names with insertText: of what the layout
// makes of it: a Control character (U+000B for ctrl-alt-K on U.S.), or a
// printable one (ctrl-alt-= types "=", German ctrl-alt-C "ç"). Gio puts it
// in the text beside the press it makes itself. While a key-down with
// Control is in the wrapper, its insertText: is dropped, and is no answer
// (a ctrl-cmd chord still gets its noop:). With a composition open (a dead
// key, then ctrl-alt-K) only its Control characters are dropped, so the
// dead key's own character still commits. As in VS Code and JetBrains, a
// Control chord never types, bound or not; a key without Control (and a
// DefaultKeyBinding.dict insertText: of one) is unchanged.
//
// Gio internals this depends on (README, "Gio internals"): GioView
// implements keyDown: and doCommandBySelector:; Gio's cmdKeys outlives
// keyDown: until its doCommandBySelector:.

#import <AppKit/AppKit.h>
#import <objc/runtime.h>

#include "cmdchord_darwin.h"

// Main thread only (key events). An answer heard during the keyDown: being
// wrapped; a nested keyDown: (none known) keeps its own.
static int dtvChordAnswered;
// A key-down with Control is in the wrapper: 0 none, 1 with no
// composition open, 2 with one open.
static int dtvChordCtrl;

// dtvChordTyped is what of s a Control key-down may type: nothing with no
// composition open, else s without its Control characters (C0 or DEL), so
// a dead key's own character still commits. nil: nothing.
static id dtvChordTyped(id s) {
	if (dtvChordCtrl == 0) {
		return s;
	}
	if (dtvChordCtrl == 1) {
		return nil;
	}
	NSString *str = [s isKindOfClass:[NSAttributedString class]] ? [(NSAttributedString *)s string] : s;
	if (![str isKindOfClass:[NSString class]]) {
		return s;
	}
	NSMutableString *out = [NSMutableString stringWithCapacity:str.length];
	BOOL cut = NO;
	for (NSUInteger i = 0; i < str.length; i++) {
		unichar c = [str characterAtIndex:i];
		if (c < 0x20 || c == 0x7f) {
			cut = YES;
			continue;
		}
		[out appendFormat:@"%C", c];
	}
	if (!cut) {
		return s;
	}
	return out.length > 0 ? out : nil;
}

typedef struct {
	Class cls;
	IMP keyDown, doCommand, insertText, insertTextRange, setMarked;
} dtvChordIMPs;

// One entry per class the fix is installed on: GioView, and the test's class.
static dtvChordIMPs dtvChordTable[4];
static int dtvChordCount;

static dtvChordIMPs *dtvChordFor(id self) {
	for (Class c = object_getClass(self); c != Nil; c = class_getSuperclass(c)) {
		for (int i = 0; i < dtvChordCount; i++) {
			if (dtvChordTable[i].cls == c) {
				return &dtvChordTable[i];
			}
		}
	}
	return NULL;
}

static void dtvChordKeyDown(id self, SEL _cmd, NSEvent *e) {
	dtvChordIMPs *t = dtvChordFor(self);
	if (t == NULL) {
		return;
	}
	BOOL composing = [self respondsToSelector:@selector(hasMarkedText)] && [(id<NSTextInputClient>)self hasMarkedText];
	BOOL chord = (e.modifierFlags & NSEventModifierFlagCommand) != 0 && !composing;
	int outer = dtvChordAnswered, outerCtrl = dtvChordCtrl;
	dtvChordAnswered = 0;
	dtvChordCtrl = (e.modifierFlags & NSEventModifierFlagControl) == 0 ? 0 : composing ? 2 : 1;
	((void (*)(id, SEL, NSEvent *))t->keyDown)(self, _cmd, e);
	int answered = dtvChordAnswered;
	dtvChordAnswered = outer;
	dtvChordCtrl = outerCtrl;
	if (chord && !answered) {
		[self doCommandBySelector:@selector(noop:)];
	}
}

static void dtvChordDoCommand(id self, SEL _cmd, SEL action) {
	dtvChordAnswered = 1;
	dtvChordIMPs *t = dtvChordFor(self);
	if (t != NULL && t->doCommand != NULL) {
		((void (*)(id, SEL, SEL))t->doCommand)(self, _cmd, action);
	}
}

static void dtvChordInsertText(id self, SEL _cmd, id s) {
	s = dtvChordTyped(s);
	if (s == nil) {
		return; // no answer: a Cmd chord still gets its noop:
	}
	dtvChordAnswered = 1;
	dtvChordIMPs *t = dtvChordFor(self);
	if (t != NULL && t->insertText != NULL) {
		((void (*)(id, SEL, id))t->insertText)(self, _cmd, s);
	}
}

static void dtvChordInsertTextRange(id self, SEL _cmd, id s, NSRange r) {
	s = dtvChordTyped(s);
	if (s == nil) {
		return; // no answer: a Cmd chord still gets its noop:
	}
	dtvChordAnswered = 1;
	dtvChordIMPs *t = dtvChordFor(self);
	if (t != NULL && t->insertTextRange != NULL) {
		((void (*)(id, SEL, id, NSRange))t->insertTextRange)(self, _cmd, s, r);
	}
}

static void dtvChordSetMarked(id self, SEL _cmd, id s, NSRange sel, NSRange rep) {
	dtvChordAnswered = 1;
	dtvChordIMPs *t = dtvChordFor(self);
	if (t != NULL && t->setMarked != NULL) {
		((void (*)(id, SEL, id, NSRange, NSRange))t->setMarked)(self, _cmd, s, sel, rep);
	}
}

// swap replaces sel's implementation in c itself (not in a superclass) and
// returns the old one, or NULL if c does not implement sel itself.
static IMP dtvChordSwap(Class c, SEL sel, IMP imp) {
	unsigned n = 0;
	Method *ms = class_copyMethodList(c, &n);
	IMP old = NULL;
	for (unsigned i = 0; i < n; i++) {
		if (method_getName(ms[i]) == sel) {
			old = method_setImplementation(ms[i], imp);
			break;
		}
	}
	free(ms);
	return old;
}

int dtv_chord_install(Class c) {
	if (c == Nil || dtvChordCount >= (int)(sizeof dtvChordTable / sizeof dtvChordTable[0])) {
		return 0;
	}
	for (int i = 0; i < dtvChordCount; i++) {
		if (dtvChordTable[i].cls == c) {
			return 1;
		}
	}
	// keyDown: and doCommandBySelector: are what the fix needs; without
	// them (a later Gio) nothing is changed.
	Method kd = class_getInstanceMethod(c, @selector(keyDown:));
	Method dc = class_getInstanceMethod(c, @selector(doCommandBySelector:));
	if (kd == NULL || dc == NULL) {
		return 0;
	}
	dtvChordIMPs t = {.cls = c};
	t.keyDown = dtvChordSwap(c, @selector(keyDown:), (IMP)dtvChordKeyDown);
	if (t.keyDown == NULL) {
		return 0;
	}
	t.doCommand = dtvChordSwap(c, @selector(doCommandBySelector:), (IMP)dtvChordDoCommand);
	t.insertText = dtvChordSwap(c, @selector(insertText:), (IMP)dtvChordInsertText);
	t.insertTextRange = dtvChordSwap(c, @selector(insertText:replacementRange:), (IMP)dtvChordInsertTextRange);
	t.setMarked = dtvChordSwap(c, @selector(setMarkedText:selectedRange:replacementRange:), (IMP)dtvChordSetMarked);
	// A method the class inherits rather than implements is added, so that
	// an answer through it is heard too; the wrapper then calls the
	// inherited one.
	if (t.doCommand == NULL) {
		t.doCommand = method_getImplementation(dc);
		class_addMethod(c, @selector(doCommandBySelector:), (IMP)dtvChordDoCommand, method_getTypeEncoding(dc));
	}
	dtvChordTable[dtvChordCount++] = t;
	return 1;
}

int dtv_chord_installed(void) {
	Class gv = NSClassFromString(@"GioView");
	return gv != Nil && class_getMethodImplementation(gv, @selector(keyDown:)) == (IMP)dtvChordKeyDown;
}
