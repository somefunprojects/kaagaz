package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/view"
)

// In the find box and the comment box, expand selection grows inside the
// box's text only, up to all of it; under each preset its keys reach the
// text (no workspace command takes them there). A selection made by expand
// in the file pane is the person's own: the comment key opens a box on it
// (R84).
func TestSmartSelectInBoxesAndComment(t *testing.T) {
	for _, c := range []struct {
		name           string
		km             Keymap
		expand, shrink string
	}{
		{"vscode", PresetKeymap(PresetVSCode), "ctrl-cmd-shift-right", "ctrl-cmd-shift-left"},
		{"jetbrains", PresetKeymap(PresetJetBrains), "alt-up", "alt-down"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// a workspace command on the key runs before the text view
			// (alt-up/down: the excerpt's, until the JetBrains preset is
			// rekeyed): the boxes cannot be tried then
			clash := c.km.Command(key(t, c.expand)) != "" || c.km.Command(key(t, c.shrink)) != ""
			w := keymapWorkspace(t, &c.km)
			s := newSurface(t, w)
			s.settle()
			d := s.driver()
			grow := func(ed func() *view.Editor, text string) {
				t.Helper()
				ed().SelectRange(nopHost{}, 3, 3)
				for range 8 {
					press(t, w, s.h, c.expand)
					s.settle()
				}
				if text == "" {
					text = ed().Text()
				}
				for range 30 { // a file's text takes more steps
					press(t, w, s.h, c.expand)
				}
				s.settle()
				if a, b := ed().Selection(); min(a, b) != 0 || max(a, b) != len(text) || ed().Text() != text {
					t.Fatalf("expanded to %d..%d of %q", a, b, ed().Text())
				}
				press(t, w, s.h, c.shrink)
				s.settle()
				if a, b := ed().Selection(); min(a, b) == 0 && max(a, b) == len(text) {
					t.Fatalf("shrink did nothing")
				}
			}
			// the file pane: expand, then the comment key on what it selected
			d.Type("x := f(ab, cd)\n")
			s.settle()
			grow(func() *view.Editor { return w.cur.ed }, "")
			w.cur.ed.SelectRange(nopHost{}, 7, 7)
			press(t, w, s.h, c.expand)
			press(t, w, s.h, c.expand)
			s.settle()
			if a, b := w.cur.ed.Selection(); a != 7 || b != 13 {
				t.Fatalf("expand in the file: %d..%d", a, b)
			}
			w.Run(s.h, CmdComment)
			s.settle()
			if w.comp == nil {
				t.Fatalf("the comment key on an expanded selection opened no box: %q", w.cur.ed.Message())
			}
			if clash {
				t.Skipf("%s and %s are workspace commands in this preset", c.km.Command(key(t, c.expand)), c.km.Command(key(t, c.shrink)))
			}
			d.Type("g(ab) z")
			s.settle()
			grow(func() *view.Editor { return w.comp.ed }, "g(ab) z")
			press(t, w, s.h, "esc")
			s.settle()
			// the find box
			w.Run(s.h, CmdFind)
			s.settle()
			if w.inp == nil {
				t.Fatal("no find box")
			}
			d.Type("h(ab) y")
			s.settle()
			grow(func() *view.Editor { return w.inp.ed }, "h(ab) y")
		})
	}
}
