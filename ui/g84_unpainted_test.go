package ui

// R84: a press is aimed only at what the latest frame painted under it.
// Every way a view can be put in a pane, then a press before its frame.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestG84PressBeforeAViewIsPainted(t *testing.T) {
	for name, c := range map[string]struct {
		show func(w *Workspace, s *surface)
		file bool // the file pane changed (else only the review's place did)
	}{
		"Open":          {func(w *Workspace, s *surface) { w.Open(s.h, "b.go", nil) }, true},
		"Open at lines": {func(w *Workspace, s *surface) { w.Open(s.h, "b.go", &wire.LineRange{From: 7, To: 7}) }, true},
		"its tab closed": {func(w *Workspace, s *surface) {
			if err := w.CloseFile(s.h, "a.go"); err != nil {
				t.Fatal(err)
			}
		}, true},
		"a multibuffer": {func(w *Workspace, s *surface) {
			if err := w.OpenMultibuffer(s.h, []string{"b.go:1-40"}); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			w, _, s := gatedWorkspace(t, rev2gFiles())
			w.Event(s.h, port.FocusEvent{Focused: true})
			s.settle()
			w.Open(s.h, "b.go", nil)
			s.settle()
			w.Open(s.h, "a.go", nil)
			s.settle()
			p := rev2gPoint(t, s, "a line 7 of a")
			review := port.Point{X: w.reviewRect().Min.X + 60, Y: p.Y}
			at := []port.Point{review}
			if c.file {
				at = append(at, p)
			}
			c.show(w, s)
			for _, at := range at {
				w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
				w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
				s.driver().Chord('K', 0)
				if c := w.comp; c != nil {
					t.Fatalf("a press before the frame opened a box on %s %q (%q)", c.tab.path, c.sel.Quote, w.Message())
				}
				s.driver().Type("words")
				if d := w.Dirty(); len(d) > 0 {
					t.Fatalf("TYPED INTO CODE: %v", d)
				}
			}
			s.settle() // painted: the press is good again
			p = rev2gPoint(t, s, "line 7 of")
			w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
			w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
			s.driver().Chord('K', 0)
			if w.comp == nil {
				t.Fatalf("after the frame the press does not comment: %q", w.Message())
			}
		})
	}
}
