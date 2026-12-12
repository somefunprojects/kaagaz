package giosurface

// Rig review (2026-11-20). Guard (holds today): the table from Gio's key
// names to the port's keys had no test in any tier. Proved by a mutation:
// with NameLeftArrow mapped to port.KeyRight (the left arrow moves the
// caret right in every real window) scripts/check fast stayed green, since
// scenarios feed port strokes straight to the client. The table is a pure
// function: layer A can hold it.

import (
	"testing"

	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/port"
)

func TestZZRigReviewGioKeyNamesMapToPortKeys(t *testing.T) {
	want := map[key.Name]port.Key{
		key.NameLeftArrow: port.KeyLeft, key.NameRightArrow: port.KeyRight,
		key.NameUpArrow: port.KeyUp, key.NameDownArrow: port.KeyDown,
		key.NameHome: port.KeyHome, key.NameEnd: port.KeyEnd,
		key.NamePageUp: port.KeyPageUp, key.NamePageDown: port.KeyPageDown,
		key.NameDeleteBackward: port.KeyBackspace, key.NameDeleteForward: port.KeyDelete,
		key.NameReturn: port.KeyEnter, key.NameEnter: port.KeyEnter,
		key.NameTab: port.KeyTab, key.NameEscape: port.KeyEscape,
		key.NameF2: port.KeyF2, key.NameF3: port.KeyF3, key.NameF4: port.KeyF4,
	}
	seen := map[port.Key]key.Name{}
	for n, k := range want {
		got, r := mapKey(n)
		if got != k || r != 0 {
			t.Errorf("mapKey(%q) = %v, %q; want %v", n, got, r, k)
		}
		if other, dup := seen[got]; dup && !(n == key.NameReturn || n == key.NameEnter) {
			t.Errorf("%q and %q both map to %v", n, other, got)
		}
		seen[got] = n
	}
	for _, n := range []key.Name{"A", "K", "/", "]", "1"} {
		if got, r := mapKey(n); got != port.KeyRune || string(r) != string(n) {
			t.Errorf("mapKey(%q) = %v, %q; want the rune", n, got, r)
		}
	}
}
