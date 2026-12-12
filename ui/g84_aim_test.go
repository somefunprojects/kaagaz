package ui

// R84: a press made after any edit, scroll, size or layout change since the
// latest frame lands on what that frame painted under it, or refuses; after
// the frame it lands on what is shown. Changed (R84 round 7, front
// 2026-11-23: a press resolves against the rows painted; it refused before).

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

func TestG84AnythingBetweenFrameAndPress(t *testing.T) {
	for name, do := range map[string]func(w *Workspace, s *surface, p port.Point){
		"a letter":  func(w *Workspace, s *surface, _ port.Point) { s.driver().Type("x") },
		"enter":     func(w *Workspace, s *surface, _ port.Point) { s.driver().Key(port.KeyEnter, 0) },
		"backspace": func(w *Workspace, s *surface, _ port.Point) { s.driver().Key(port.KeyBackspace, 0) },
		"a paste":   func(w *Workspace, s *surface, _ port.Point) { w.Event(s.h, port.PasteEvent{Text: "a\nb\n"}) },
		"the input method": func(w *Workspace, s *surface, _ port.Point) {
			ti := w.TextInput()
			a, _ := ti.Selection()
			ti.ReplaceText(a, a, "ni")
			ti.SetMarkedRange(a, a+2)
		},
		"the wheel": func(w *Workspace, s *surface, p port.Point) {
			w.Event(s.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 300}})
		},
		"a letter, then the wheel": func(w *Workspace, s *surface, p port.Point) {
			s.driver().Type("x")
			w.Event(s.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 300}})
		},
		"page down": func(w *Workspace, s *surface, _ port.Point) { s.driver().Key(port.KeyPageDown, 0) },
		"a drag held at the bottom": func(w *Workspace, s *surface, p port.Point) {
			w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
			w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X, Y: w.fileRect().Max.Y + 40}})
			s.frame()
			s.frame()
			w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: p.X, Y: w.fileRect().Max.Y + 40}})
			w.Event(s.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 1}})
		},
		"an agent's edit": func(w *Workspace, s *surface, _ port.Point) {
			b := w.cur.doc.Buf
			cur := b.Snapshot()
			cs, err := change.New(cur.Text().Len(), change.Replace{Start: 0, End: 0, Text: "agent\n"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: cur.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, s, p := rev3gSetup(t)
			do(w, s, p)
			rev3gPress(w, s, p)
			if c := w.comp; c != nil && name != "a drag held at the bottom" && !strings.Contains(c.sel.Quote, "a line 7 of a") { // the drag's frames painted another line there
				t.Fatalf("a press before the frame on line 7 as painted opened a box on %q (%q)", c.sel.Quote, w.Message())
			}
			s.settle()
			p = rev2gPoint(t, s, "a line 2")
			rev3gPress(w, s, p)
			if w.comp == nil {
				t.Fatalf("after the frame the press does not comment: %q", w.Message())
			}
		})
	}
}
