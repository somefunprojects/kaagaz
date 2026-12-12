package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// The file pane's cmd-alt-Z is the wrap toggle (fileExtras), above the
// text table. A host Bind of a text command onto cmd-alt-Z is accepted,
// yet the key toggles wrap and the bound command never runs: the Bind
// promised a key that does something else. Bind must refuse a key the
// wrap toggle holds (or the bound command must act).
func TestZZRevKeysTextBindOntoWrapToggle(t *testing.T) {
	km, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{
		"select.addNextOccurrence": {key(t, "cmd-alt-Z")},
	}, nil)
	if err != nil {
		return // refused: fine
	}
	w := keymapWorkspace(t, &km)
	s := newSurface(t, w)
	s.settle()
	d := s.driver()
	d.Type("zq zq\n")
	if err := d.Select("zq"); err != nil {
		t.Fatal(err)
	}
	wrap := w.cur.ed.Wrap
	press(t, w, s.h, "cmd-alt-Z")
	s.settle()
	if n := len(w.cur.ed.Selections().Ranges()); n != 2 {
		t.Errorf("Bind accepted addNextOccurrence on cmd-alt-Z, but the key gave %d cursors (wrap %v -> %v)", n, wrap, w.cur.ed.Wrap)
	}
}
