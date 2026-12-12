package giosurface

import (
	"testing"

	"github.com/somefunprojects/kaagaz/backend/giosurface/keyhook"
)

// The X11 key translation (xkeys.go): pure, runs on every OS.

func TestMacCodeOfX(t *testing.T) {
	for _, c := range []struct {
		name    string
		keycode uint32 // X keycode = evdev + 8
		code    uint16
		fn      bool
	}{
		{"a", 30 + 8, 0, false},
		{"s", 31 + 8, 1, false},
		{"z", 44 + 8, 6, false},
		{"q", 16 + 8, 12, false},
		{"1", 2 + 8, 18, false},
		{"5", 6 + 8, 23, false},
		{"6", 7 + 8, 22, false},
		{"0", 11 + 8, 29, false},
		{"tab", 15 + 8, keyCodeTab, false},
		{"return", 28 + 8, 36, false},
		{"escape", 1 + 8, 53, false},
		{"backspace", 14 + 8, 51, false},
		{"space", 57 + 8, 49, false},
		{"left", 105 + 8, 123, true},
		{"up", 103 + 8, 126, true},
		{"home", 102 + 8, 115, true},
		{"delete", 111 + 8, 117, true},
		{"F1", 59 + 8, 122, true},
		{"F12", 88 + 8, 111, true},
		{"kp enter", 96 + 8, 76, false},
		{"left super", 125 + 8, 55, false},
	} {
		code, fn := macCodeOfX(c.keycode)
		if code != c.code || fn != c.fn {
			t.Errorf("%s (X %d): got %d fn %v, want %d fn %v", c.name, c.keycode, code, fn, c.code, c.fn)
		}
	}
	for _, kc := range []uint32{0, 7, 8 + 0, 8 + 84, 8 + 127, 300} {
		if code, _ := macCodeOfX(kc); code != CodeUnknown {
			t.Errorf("X %d: got %d, want CodeUnknown", kc, code)
		}
	}
}

// No two evdev keys may share a macOS code (a host would mistake one for
// the other), except where macOS itself has one key for two (none here).
func TestEvdevToMacDistinct(t *testing.T) {
	seen := map[uint16]int{}
	for ev, mac := range evdevToMac {
		if mac == 0 && ev != evdevA {
			continue
		}
		if o, ok := seen[mac]; ok {
			t.Errorf("evdev %d and %d both map to macOS %d", o, ev, mac)
		}
		seen[mac] = ev
	}
}

func TestKeyPressOfXMods(t *testing.T) {
	for _, c := range []struct {
		state uint32
		want  keyhook.Mods
	}{
		{0, 0},
		{xShiftMask, keyhook.Shift},
		{xControlMask, keyhook.Ctrl},
		{xMod1Mask, keyhook.Option},
		{xMod4Mask, keyhook.Cmd},
		{xLockMask, keyhook.CapsLock},
		{xControlMask | xShiftMask, keyhook.Ctrl | keyhook.Shift},
		{1 << 4, 0}, // Mod2 (Num Lock) is no modifier of the port's
	} {
		if got := keyPressOfX(15+8, c.state, "\t").Mods; got != c.want {
			t.Errorf("state %#x: got %v, want %v", c.state, got, c.want)
		}
	}
	if k := keyPressOfX(105+8, 0, ""); k.Mods != keyhook.Fn || k.Code != 123 {
		t.Errorf("left arrow: %+v, want Fn and code 123", k)
	}
}

// ctrl-tab, as X reports it, is the view's focus-out key (view.go keyDown).
func TestXCtrlTabLeavesTheView(t *testing.T) {
	out := 0
	v := newView(ViewOptions{OnFocusOut: func(bool) { out++ }})
	var x xKeys
	d := x.press(15+8, xControlMask, "\t", 100, false, v.keyDown)
	if d != keyhook.Consume || out != 1 {
		t.Fatalf("ctrl-tab: decision %v, OnFocusOut calls %d; want Consume, 1", d, out)
	}
	if d := x.release(15+8, 120); d != keyhook.Consume {
		t.Fatalf("its release: %v, want Consume (swallowed with the press)", d)
	}
	if d := x.press(15+8, 0, "\t", 200, false, v.keyDown); d != keyhook.Pass {
		t.Fatalf("plain tab: %v, want Pass (the editor indents)", d)
	}
	if d := x.release(15+8, 220); d != keyhook.Pass {
		t.Fatalf("plain tab's release: %v, want Pass", d)
	}
}

func TestXKeysTakenReleaseAndRepeat(t *testing.T) {
	var seen []KeyPress
	v := newView(ViewOptions{HostKey: func(k KeyPress) bool {
		seen = append(seen, k)
		return k.Code == 18 && k.Mods == keyhook.Ctrl // ctrl-1 is the host's
	}})
	var x xKeys
	if d := x.press(2+8, xControlMask, "1", 10, false, v.keyDown); d != keyhook.ToHost {
		t.Fatalf("ctrl-1: %v, want ToHost", d)
	}
	// Auto-repeat: release and press with the same timestamp.
	if d := x.release(2+8, 50); d != keyhook.ToHost {
		t.Fatalf("release of a taken key: %v, want ToHost", d)
	}
	if d := x.press(2+8, xControlMask, "1", 50, false, v.keyDown); d != keyhook.ToHost {
		t.Fatalf("repeat: %v, want ToHost", d)
	}
	if !seen[1].Repeat || seen[0].Repeat {
		t.Fatalf("repeat flags %v %v, want false true", seen[0].Repeat, seen[1].Repeat)
	}
	if seen[0].Chars != "1" {
		t.Fatalf("chars %q", seen[0].Chars)
	}
	// Composing: HostKey is not asked.
	n := len(seen)
	if d := x.press(2+8, xControlMask, "1", 90, true, v.keyDown); d != keyhook.Pass || len(seen) != n {
		t.Fatalf("composing: %v, HostKey asked %d more times; want Pass, 0", d, len(seen)-n)
	}
}
