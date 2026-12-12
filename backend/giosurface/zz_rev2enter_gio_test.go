package giosurface

import (
	"testing"

	"gioui.org/io/key"
)

// Reviewer (be-enter fix round): the Return key driven through Gio's own
// router (the rig of ime_gio_test.go: this package's frame code, Gio's
// key.Router, the transcribed macOS window), not through the command
// table: it must reach edit.newline with the new behaviour, one undo
// taking it all back. Return with shift does the same; the keypad's Enter
// (key.NameEnter) too.
func TestZZRev2ReturnKeyThroughGio(t *testing.T) {
	for _, c := range []struct {
		name string
		ev   key.Event
	}{
		{"return", key.Event{Name: key.NameReturn, State: key.Press}},
		{"shift-return", key.Event{Name: key.NameReturn, Modifiers: key.ModShift, State: key.Press}},
		{"keypad-enter", key.Event{Name: key.NameEnter, State: key.Press}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// the caret between "{" and "}" of a tab-indented line
			text := "func f() {\n\tif x {}\n}\n"
			g := newIMERig(t, text, 0, 1, true)
			g.ed.SetSelection(len("func f() {\n\tif x {"), len("func f() {\n\tif x {"))
			g.frame()
			g.w.queue.Queue(c.ev, key.Event{Name: c.ev.Name, Modifiers: c.ev.Modifiers, State: key.Release})
			g.frame()
			want := "func f() {\n\tif x {\n\t\t\n\t}\n}\n"
			if got := g.ed.Text(); got != want {
				t.Fatalf("after %s: %q, want %q", c.name, got, want)
			}
			if a, b := g.ed.Selection(); a != b || a != len("func f() {\n\tif x {\n\t\t") {
				t.Errorf("caret %d..%d, want on the indented line between", a, b)
			}
			// one cmd-Z takes it all back, cmd-shift-Z puts it again (as keys)
			chord := func(m key.Modifiers) {
				g.w.queue.Queue(key.Event{Name: "Z", Modifiers: m, State: key.Press}, key.Event{Name: "Z", Modifiers: m, State: key.Release})
				g.frame()
			}
			chord(key.ModShortcut)
			if got := g.ed.Text(); got != text {
				t.Fatalf("after one undo: %q, want %q", got, text)
			}
			chord(key.ModShortcut | key.ModShift)
			if got := g.ed.Text(); got != want {
				t.Fatalf("after redo: %q, want %q", got, want)
			}
			// a key typed next lands on that line, through the input method
			g.key("y")
			if got := g.ed.Text(); got != "func f() {\n\tif x {\n\t\ty\n\t}\n}\n" {
				t.Errorf("typed after: %q", got)
			}
		})
	}
}
