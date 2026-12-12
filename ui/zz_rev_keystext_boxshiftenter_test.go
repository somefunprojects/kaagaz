package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Under JetBrains the comment box keeps shift-enter as its new line (the
// front's ruling), but the preset's text table has no shift-enter, so a
// host Bind may give shift-enter to a workspace command: New accepts it,
// the box's strip still says "shift-enter new line", and the press runs
// the command instead (the box closes, the find box opens). One press,
// two meanings: Bind must refuse it, or the box must keep its key.
func TestZZRevKeysTextJetBrainsBindTakesBoxShiftEnter(t *testing.T) {
	km, err := HostKeymap(PresetJetBrains, map[string][]port.Stroke{CmdFind: {key(t, "shift-enter")}}, nil)
	if err != nil {
		return // refused: fine
	}
	w := keymapWorkspace(t, &km)
	s := newSurface(t, w)
	s.settle()
	w.Run(s.h, CmdComment)
	s.settle()
	if w.comp == nil {
		t.Fatal("no comment box")
	}
	s.driver().Type("ab")
	s.settle()
	says := slices.ContainsFunc(w.Hints(), func(h string) bool { return strings.HasPrefix(h, "shift-enter new line") })
	press(t, w, s.h, "shift-enter")
	s.settle()
	if w.comp == nil || w.comp.ed.Text() != "ab\n" {
		t.Errorf("box shift-enter (strip says new line: %v): box open %v, find box open %v", says, w.comp != nil, w.inp != nil)
	}
}

// A host that keeps shift-enter leaves the JetBrains comment box with no
// new-line key at all (enter adds the comment); Lost, which reports the
// editing the host takes from the text, says nothing.
func TestZZRevKeysTextJetBrainsLostBoxShiftEnter(t *testing.T) {
	k, err := HostKeymap(PresetJetBrains, nil, []port.Stroke{key(t, "shift-enter")})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(k.Lost(), func(l string) bool { return strings.HasPrefix(l, "shift-enter") }) {
		t.Errorf("jetbrains host keeps shift-enter, the comment box's only new line: Lost %v", k.Lost())
	}
}
