package ui

import (
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// The line commands (keys-lines): bound in both presets' file tables, never
// in the input slot (one line: nothing to move, copy or open); the comment
// box keeps them (a box of lines), but its shift-enter stays a new line.
func TestLineCommandsPerKind(t *testing.T) {
	for _, p := range []Preset{PresetVSCode, PresetJetBrains} {
		src := textSource(p)
		for _, id := range view.LineCommands {
			if id == "edit.duplicate" && p == PresetVSCode || (id == "edit.copyLineUp" || id == "edit.copyLineDown") && p == PresetJetBrains {
				continue
			}
			if !textCommand(src, id) {
				t.Errorf("%v: %s unbound in a file", p, id)
			}
			if textCommand(inputSource(src), id) {
				t.Errorf("%v: %s bound in the input slot", p, id)
			}
		}
		box := commentSource(src)
		for _, b := range box.Bindings {
			if b.Keys == "shift-enter" && b.Command != "edit.newline" {
				t.Errorf("%v: the comment box's shift-enter runs %s", p, b.Command)
			}
		}
		if _, err := view.NewKeymapLayer(inputSource(src)); err != nil {
			t.Error(err)
		}
		if _, err := view.NewKeymapLayer(box); err != nil {
			t.Error(err)
		}
	}
	for _, id := range view.LineCommands {
		if !slices.Contains(TextCommands(), id) {
			t.Errorf("%s is not bindable by a host", id)
		}
	}
}
