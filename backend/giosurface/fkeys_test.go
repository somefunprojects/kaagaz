package giosurface

import (
	"slices"
	"testing"

	"gioui.org/io/key"

	"github.com/somefunprojects/kaagaz/port"
)

// Each Gio F-key name maps to its own port key, and drain listens for all
// twelve with any modifiers.
func TestFKeysMapAndAreFiltered(t *testing.T) {
	names := []key.Name{key.NameF1, key.NameF2, key.NameF3, key.NameF4, key.NameF5, key.NameF6,
		key.NameF7, key.NameF8, key.NameF9, key.NameF10, key.NameF11, key.NameF12}
	want := []port.Key{port.KeyF1, port.KeyF2, port.KeyF3, port.KeyF4, port.KeyF5, port.KeyF6,
		port.KeyF7, port.KeyF8, port.KeyF9, port.KeyF10, port.KeyF11, port.KeyF12}
	for i, n := range names {
		if k, r := mapKey(n); k != want[i] || r != 0 {
			t.Errorf("mapKey(%q) = %v %q, want %v", n, k, r, want[i])
		}
		if want[i].FNumber() != i+1 {
			t.Errorf("%v: FNumber %d", n, want[i].FNumber())
		}
		if !slices.Contains(namedKeys, n) {
			t.Errorf("drain does not listen for %q", n)
		}
	}
	if k, _ := mapKey("F13"); k != port.KeyNone {
		t.Errorf("F13 mapped to %v", k)
	}
}
