package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// A host Binds a text command onto an F-key (F5..F12 are spellable in the
// view's keymap and HostKeymap accepts it). Workspace.key swallows every
// F-key no workspace command binds (frame.go: "case s.Key.FNumber() != 0"),
// before the text view sees it: the bound command never runs.
func TestZZRev2KeysTextBindTextCommandOntoFKey(t *testing.T) {
	for _, p := range []Preset{PresetVSCode, PresetJetBrains} {
		km, err := HostKeymap(p, map[string][]port.Stroke{
			"select.addNextOccurrence": {key(t, "F6")},
		}, nil)
		if err != nil {
			t.Fatalf("%v: %v", p, err)
		}
		w := keymapWorkspace(t, &km)
		s := newSurface(t, w)
		s.settle()
		d := s.driver()
		d.Type("zq zq\n")
		if err := d.Select("zq"); err != nil {
			t.Fatal(err)
		}
		press(t, w, s.h, "F6")
		s.settle()
		if n := len(w.cur.ed.Selections().Ranges()); n != 2 {
			t.Errorf("%v: Bind accepted select.addNextOccurrence on F6, but F6 gave %d cursors", p, n)
		}
	}
}

// A host moves save off cmd-S and gives cmd-S to a text command; HostKeymap
// accepts it. Workspace.key swallows cmd-S as "the text view's own save key"
// (frame.go: w.standalone.Command(s) == CmdSave), so the bound command never
// runs.
func TestZZRev2KeysTextBindTextCommandOntoFreedCmdS(t *testing.T) {
	km, err := HostKeymap(PresetVSCode, map[string][]port.Stroke{
		CmdSave:                    {key(t, "cmd-alt-shift-W")},
		"select.addNextOccurrence": {key(t, "cmd-S")},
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
	press(t, w, s.h, "cmd-S")
	s.settle()
	if n := len(w.cur.ed.Selections().Ranges()); n != 2 {
		t.Errorf("Bind accepted select.addNextOccurrence on cmd-S, but cmd-S gave %d cursors", n)
	}
}
