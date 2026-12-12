package giosurface

import (
	"slices"
	"testing"

	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/port"
)

// R78: the three size keys are chords the window hands to the client.
func TestSizeKeysReachTheClient(t *testing.T) {
	for _, n := range []key.Name{"=", "-", "0"} {
		if !slices.Contains(shortcutKeys, n) {
			t.Errorf("%q is not asked of Gio", n)
		}
		if k, r := mapKey(n); k != port.KeyRune || string(r) != string(n) {
			t.Errorf("mapKey(%q) = %v %q", n, k, r)
		}
	}
}
