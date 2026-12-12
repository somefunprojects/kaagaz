package giosurface

import "github.com/somefunprojects/kaagaz/backend/giosurface/keyhook"

// The X11 half of KeyPress: an embedded view on Linux decides keys from the
// raw X key events (view_linux.c, XFilterEvent), and hands HostKey the same
// values a macOS view does, so that a host matches keys one way on both
// (embed/fyne's keyName reads Code as a macOS virtual key code). Pure, and
// built everywhere, so it is tested on any OS.

// CodeUnknown is KeyPress.Code for an X key with no macOS virtual key code
// (media keys, keys beyond a 105-key keyboard). 0 is a real code (the A key).
const CodeUnknown = 0xFFFF

// macCodeOfX maps an X keycode to the macOS virtual key code of the key at
// the same position, and reports whether AppKit sets Fn for it (function,
// arrow and navigation keys). X keycodes are evdev codes + 8 under every
// Linux X server with the evdev or libinput driver, XWayland and Xvfb
// included; they name a position, not a character, as macOS codes do.
func macCodeOfX(keycode uint32) (code uint16, fn bool) {
	if keycode < 8 || keycode-8 >= uint32(len(evdevToMac)) {
		return CodeUnknown, false
	}
	c := evdevToMac[keycode-8]
	if c == 0 && keycode-8 != evdevA {
		return CodeUnknown, false
	}
	return c, macFnKeys[c]
}

const evdevA = 30 // KEY_A: the one evdev code whose macOS code is 0

// evdevToMac: index is the evdev code (linux/input-event-codes.h), value
// the kVK_* code; 0 means none (except at KEY_A).
var evdevToMac = func() []uint16 {
	t := make([]uint16, 128)
	for ev, mac := range map[int]uint16{
		1: 53,                                                                  // Esc
		2: 18, 3: 19, 4: 20, 5: 21, 6: 23, 7: 22, 8: 26, 9: 28, 10: 25, 11: 29, // 1..9, 0
		12: 27, 13: 24, 14: 51, 15: 48, // minus, equal, backspace, tab
		16: 12, 17: 13, 18: 14, 19: 15, 20: 17, 21: 16, 22: 32, 23: 34, 24: 31, 25: 35, // q..p
		26: 33, 27: 30, 28: 36, // [ ] return
		29: 59,                                                           // left ctrl
		30: 0, 31: 1, 32: 2, 33: 3, 34: 5, 35: 4, 36: 38, 37: 40, 38: 37, // a..l
		39: 41, 40: 39, 41: 50, // ; ' `
		42: 56, 43: 42, // left shift, backslash
		44: 6, 45: 7, 46: 8, 47: 9, 48: 11, 49: 45, 50: 46, // z..m
		51: 43, 52: 47, 53: 44, // , . /
		54: 60, 55: 67, 56: 58, 57: 49, 58: 57, // right shift, kp *, left alt, space, caps lock
		59: 122, 60: 120, 61: 99, 62: 118, 63: 96, 64: 97, 65: 98, 66: 100, 67: 101, 68: 109, // F1..F10
		71: 89, 72: 91, 73: 92, 74: 78, 75: 86, 76: 87, 77: 88, 78: 69, // kp 7 8 9 - 4 5 6 +
		79: 83, 80: 84, 81: 85, 82: 82, 83: 65, // kp 1 2 3 0 .
		86: 10,           // the ISO key left of Z
		87: 103, 88: 111, // F11, F12
		96: 76, 97: 62, 98: 75, 100: 61, // kp enter, right ctrl, kp /, right alt
		102: 115, 103: 126, 104: 116, 105: 123, 106: 124, 107: 119, 108: 125, 109: 121, // home up pgup left right end down pgdn
		110: 114, 111: 117, // insert (help), delete forward
		117: 81,          // kp =
		125: 55, 126: 54, // left, right super (Cmd)
	} {
		t[ev] = mac
	}
	return t
}()

// macFnKeys: the codes AppKit reports with the Fn flag.
var macFnKeys = map[uint16]bool{
	122: true, 120: true, 99: true, 118: true, 96: true, 97: true, 98: true, 100: true, 101: true,
	109: true, 103: true, 111: true, // F1..F12
	114: true, 115: true, 116: true, 117: true, 119: true, 121: true, // help, home, pgup, fwd delete, end, pgdn
	123: true, 124: true, 125: true, 126: true, // arrows
}

// X modifier state bits (X.h).
const (
	xShiftMask   = 1 << 0
	xLockMask    = 1 << 1
	xControlMask = 1 << 2
	xMod1Mask    = 1 << 3 // Alt
	xMod4Mask    = 1 << 6 // Super, the logo key
)

// keyPressOfX is the KeyPress for an X key event: keycode and state from
// the event, chars what the key types with Shift (and the layout's level
// keys) applied and Ctrl, Alt and Super ignored. The modifiers are the
// physical keys, as on macOS: Ctrl is keyhook.Ctrl, Alt keyhook.Option and
// Super (the logo key) keyhook.Cmd. So a host matching "Ctrl+1" or Tab
// with Ctrl (the view's ctrl-tab) reads the same bits on both platforms;
// the editor itself maps Linux's Ctrl to its primary modifier separately
// (mapModsFor).
func keyPressOfX(keycode, state uint32, chars string) KeyPress {
	code, fn := macCodeOfX(keycode)
	var m keyhook.Mods
	if state&xShiftMask != 0 {
		m |= keyhook.Shift
	}
	if state&xControlMask != 0 {
		m |= keyhook.Ctrl
	}
	if state&xMod1Mask != 0 {
		m |= keyhook.Option
	}
	if state&xMod4Mask != 0 {
		m |= keyhook.Cmd
	}
	if state&xLockMask != 0 {
		m |= keyhook.CapsLock
	}
	if fn {
		m |= keyhook.Fn
	}
	return KeyPress{Code: code, Mods: m, Chars: chars}
}

// xRepeat tells the presses X's auto-repeat makes from real ones: X sends a
// held key as release+press pairs with the same timestamp.
type xRepeat struct {
	code uint32
	time uint64
	set  bool
}

// release records a key release; press reports whether a press is a repeat.
func (r *xRepeat) release(code uint32, t uint64) { *r = xRepeat{code, t, true} }

func (r *xRepeat) press(code uint32, t uint64) bool {
	rep := r.set && r.code == code && r.time == t
	r.set = false
	return rep
}

// xKeys follows what happened to the presses of one view: a key taken by
// the host (or consumed) has its release go the same way.
type xKeys struct {
	rep   xRepeat
	taken map[uint32]keyhook.Decision
}

// press decides a press with decide and records the decision for the
// release; it returns the decision and the KeyPress decide saw.
func (x *xKeys) press(keycode, state uint32, chars string, t uint64, composing bool, decide func(KeyPress) keyhook.Decision) keyhook.Decision {
	k := keyPressOfX(keycode, state, chars)
	k.Repeat = x.rep.press(keycode, t)
	k.Composing = composing
	d := decide(k)
	if x.taken == nil {
		x.taken = map[uint32]keyhook.Decision{}
	}
	if d == keyhook.Pass {
		delete(x.taken, keycode)
	} else {
		x.taken[keycode] = d
	}
	return d
}

// release: the decision of the press it ends (Pass if none was taken).
func (x *xKeys) release(keycode uint32, t uint64) keyhook.Decision {
	x.rep.release(keycode, t)
	d, ok := x.taken[keycode]
	if !ok {
		return keyhook.Pass
	}
	delete(x.taken, keycode)
	return d
}
