package fyneembed

import (
	"unicode"
	"unicode/utf8"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// shortcuts is the host's list of keys it keeps while the editor has the
// keyboard. Fixed at New: HostKey runs on the main thread during key
// delivery and must answer at once, from state it can read without a lock.
type shortcuts []fyne.KeyboardShortcut

// match reports whether k is one of the shortcuts: same modifiers (Caps
// Lock and Fn ignored) and the same key as Fyne names it (keyName).
func (s shortcuts) match(k embed.KeyPress) bool {
	if len(s) == 0 || k.Composing {
		return false
	}
	name := keyName(k)
	if name == "" {
		return false
	}
	mods := fyneMods(k.Mods)
	for _, sc := range s {
		if sc != nil && sc.Mod() == mods && sc.Key() == name {
			return true
		}
	}
	return false
}

// keyName is the name Fyne's desktop driver gives the press (glfw driver,
// keyToName), whatever the modifiers:
//   - digits, keypad digits, function, editing and other non-printing keys
//     by their position (Cmd-Shift-8 is Key8, AZERTY's 6 key is Key6);
//   - every other key by the character it types on the current layout
//     without any modifier (Shift-= is KeyEqual; Dvorak's "T" key is KeyY),
//     letters upper-cased; a character Fyne has no name for gives "".
//
// Chars is what the key types with Shift applied: without Shift, or for a
// letter, it gives the unshifted character. Otherwise the layout is asked
// (layoutChar, main thread), and failing that the US layout's position.
func keyName(k embed.KeyPress) fyne.KeyName {
	if n, ok := fixedKeys[k.Code]; ok {
		return n
	}
	r, size := utf8.DecodeRuneInString(k.Chars)
	single := size > 0 && size == len(k.Chars)
	switch {
	case single && (k.Mods&embed.ModShift == 0 || unicode.IsLetter(r)):
		return printableName(unicode.ToLower(r))
	case k.Mods&embed.ModShift != 0:
		if s, ok := layoutChar(k.Code); ok {
			r, size := utf8.DecodeRuneInString(s)
			if size == 0 || size != len(s) {
				return ""
			}
			return printableName(unicode.ToLower(r))
		}
		return usKeys[k.Code]
	}
	return ""
}

// printableName is Fyne's keyCodeToKeyName: the name of the key that types
// r (lower case for letters) without modifiers, or "".
func printableName(r rune) fyne.KeyName {
	switch {
	case r >= 'a' && r <= 'z':
		return fyne.KeyName(string(r - 'a' + 'A'))
	case r >= '0' && r <= '9':
		return fyne.KeyName(string(r))
	}
	switch k := fyne.KeyName(string(r)); k {
	case fyne.KeyLeftBracket, fyne.KeyBackslash, fyne.KeyRightBracket, fyne.KeyApostrophe,
		fyne.KeyComma, fyne.KeyMinus, fyne.KeyPeriod, fyne.KeySlash, fyne.KeyAsterisk,
		fyne.KeyBackTick, fyne.KeySemicolon, fyne.KeyPlus, fyne.KeyEqual:
		return k
	}
	return ""
}

// embedShortcuts is the host's shortcuts as embed.Options.Shortcuts, so
// that the editor's key strip does not offer a key the host keeps.
func embedShortcuts(s []fyne.KeyboardShortcut) []embed.Shortcut {
	var out []embed.Shortcut
	for _, sc := range s {
		if sc == nil {
			continue
		}
		var m embed.Mods
		f := sc.Mod()
		if f&fyne.KeyModifierShift != 0 {
			m |= embed.ModShift
		}
		if f&fyne.KeyModifierControl != 0 {
			m |= embed.ModCtrl
		}
		if f&fyne.KeyModifierAlt != 0 {
			m |= embed.ModOption
		}
		if f&fyne.KeyModifierSuper != 0 {
			m |= embed.ModCmd
		}
		out = append(out, embed.Shortcut{Mods: m, Key: string(sc.Key())})
	}
	return out
}

func fyneMods(m embed.Mods) fyne.KeyModifier {
	var f fyne.KeyModifier
	if m&embed.ModShift != 0 {
		f |= fyne.KeyModifierShift
	}
	if m&embed.ModCtrl != 0 {
		f |= fyne.KeyModifierControl
	}
	if m&embed.ModOption != 0 {
		f |= fyne.KeyModifierAlt
	}
	if m&embed.ModCmd != 0 {
		f |= fyne.KeyModifierSuper
	}
	return f
}

// fixedKeys are the macOS virtual key codes Fyne names by position, on
// every layout (glfwKeyToKeyName): digits and keypad digits, non-printing
// keys, function keys.
var fixedKeys = map[uint16]fyne.KeyName{
	18: fyne.Key1, 19: fyne.Key2, 20: fyne.Key3, 21: fyne.Key4, 23: fyne.Key5, 22: fyne.Key6,
	26: fyne.Key7, 28: fyne.Key8, 25: fyne.Key9, 29: fyne.Key0,
	82: fyne.Key0, 83: fyne.Key1, 84: fyne.Key2, 85: fyne.Key3, 86: fyne.Key4, 87: fyne.Key5,
	88: fyne.Key6, 89: fyne.Key7, 91: fyne.Key8, 92: fyne.Key9,
	36: fyne.KeyReturn, 48: fyne.KeyTab, 49: fyne.KeySpace, 51: fyne.KeyBackspace,
	53: fyne.KeyEscape, 76: fyne.KeyEnter,
	96: fyne.KeyF5, 97: fyne.KeyF6, 98: fyne.KeyF7, 99: fyne.KeyF3, 100: fyne.KeyF8,
	101: fyne.KeyF9, 103: fyne.KeyF11, 109: fyne.KeyF10, 111: fyne.KeyF12,
	114: fyne.KeyInsert, 115: fyne.KeyHome, 116: fyne.KeyPageUp, 117: fyne.KeyDelete,
	118: fyne.KeyF4, 119: fyne.KeyEnd, 120: fyne.KeyF2, 121: fyne.KeyPageDown, 122: fyne.KeyF1,
	123: fyne.KeyLeft, 124: fyne.KeyRight, 125: fyne.KeyDown, 126: fyne.KeyUp,
}

// usKeys names the other keys as on the US layout: the last resort for a
// shifted press when the layout cannot be asked.
var usKeys = map[uint16]fyne.KeyName{
	0: fyne.KeyA, 1: fyne.KeyS, 2: fyne.KeyD, 3: fyne.KeyF, 4: fyne.KeyH, 5: fyne.KeyG,
	6: fyne.KeyZ, 7: fyne.KeyX, 8: fyne.KeyC, 9: fyne.KeyV, 11: fyne.KeyB, 12: fyne.KeyQ,
	13: fyne.KeyW, 14: fyne.KeyE, 15: fyne.KeyR, 16: fyne.KeyY, 17: fyne.KeyT,
	24: fyne.KeyEqual, 27: fyne.KeyMinus, 30: fyne.KeyRightBracket, 31: fyne.KeyO, 32: fyne.KeyU,
	33: fyne.KeyLeftBracket, 34: fyne.KeyI, 35: fyne.KeyP, 37: fyne.KeyL,
	38: fyne.KeyJ, 39: fyne.KeyApostrophe, 40: fyne.KeyK, 41: fyne.KeySemicolon,
	42: fyne.KeyBackslash, 43: fyne.KeyComma, 44: fyne.KeySlash, 45: fyne.KeyN, 46: fyne.KeyM,
	47: fyne.KeyPeriod, 50: fyne.KeyBackTick,
	67: fyne.KeyAsterisk, 69: fyne.KeyPlus, 78: fyne.KeyMinus, 75: fyne.KeySlash, 65: fyne.KeyPeriod, 81: fyne.KeyEqual,
}
