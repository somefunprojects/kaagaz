package ui

import "testing"

// alt-F8 is Comment on selection's second key in both presets (a press
// that survives a remote screen dropping Ctrl), and opens the box as
// ctrl-alt-C does.
func TestAltF8OpensTheCommentBox(t *testing.T) {
	for _, tc := range []struct {
		name string
		km   Keymap
	}{{"jetbrains", PresetKeymap(PresetJetBrains)}, {"vscode", PresetKeymap(PresetVSCode)}} {
		t.Run(tc.name, func(t *testing.T) {
			w := keymapWorkspace(t, &tc.km)
			s := newSurface(t, w)
			s.settle()
			if err := w.OpenMultibuffer(s.h, []string{Sample + ":1-40"}); err != nil {
				t.Fatal(err)
			}
			s.until("excerpt", func() bool { s.frame(); return w.Multibuffer() != nil && w.Focus() == "results" })
			s.settle()
			if err := w.MultibufferGoTo(s.h, "Point struct"); err != nil {
				t.Fatal(err)
			}
			s.settle()
			press(t, w, s.h, "alt-F8")
			s.settle()
			if w.comp == nil {
				t.Fatal("alt-F8 opened no box")
			}
		})
	}
}
