package testrig

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

var keyNames = map[string]port.Key{
	"left": port.KeyLeft, "right": port.KeyRight, "up": port.KeyUp, "down": port.KeyDown,
	"home": port.KeyHome, "end": port.KeyEnd, "pgup": port.KeyPageUp, "pgdown": port.KeyPageDown,
	"backspace": port.KeyBackspace, "delete": port.KeyDelete, "enter": port.KeyEnter,
	"tab": port.KeyTab, "esc": port.KeyEscape, "f1": port.KeyF1, "f2": port.KeyF2, "f3": port.KeyF3, "f4": port.KeyF4,
	"f5": port.KeyF5, "f6": port.KeyF6, "f7": port.KeyF7, "f8": port.KeyF8, "f9": port.KeyF9,
	"f10": port.KeyF10, "f11": port.KeyF11, "f12": port.KeyF12,
}

var modNames = map[string]port.Mods{"shift": port.ModShift, "ctrl": port.ModCtrl, "alt": port.ModAlt, "cmd": port.ModCmd}

// parseChord reads "cmd-shift-k", "down", "alt-left", "cmd-2" into a
// stroke. A single character is a shortcut chord (port.KeyRune, upper
// case), as a backend reports one; typed text goes through "type".
func parseChord(s string) (port.Stroke, error) {
	parts := strings.Split(s, "-")
	if strings.HasSuffix(s, "--") { // "cmd--": the minus key
		parts = append(parts[:len(parts)-2], "-")
	}
	var st port.Stroke
	for _, p := range parts[:len(parts)-1] {
		m, ok := modNames[strings.ToLower(p)]
		if !ok {
			return st, fmt.Errorf("unknown modifier %q in %q (shift, ctrl, alt, cmd)", p, s)
		}
		st.Mods |= m
	}
	last := parts[len(parts)-1]
	if k, ok := keyNames[strings.ToLower(last)]; ok {
		st.Key = k
		return st, nil
	}
	if utf8.RuneCountInString(last) == 1 {
		r, _ := utf8.DecodeRuneInString(last)
		st.Key, st.Rune = port.KeyRune, unicode.ToUpper(r)
		return st, nil
	}
	return st, fmt.Errorf("unknown key %q in %q", last, s)
}

func parseMods(s string) (port.Mods, error) {
	var m port.Mods
	if s == "" {
		return 0, nil
	}
	for _, p := range strings.Split(s, "-") {
		x, ok := modNames[p]
		if !ok {
			return 0, fmt.Errorf("unknown modifier %q", p)
		}
		m |= x
	}
	return m, nil
}
