package ui

// rev2-fl12-g (second fresh reviewer of job G, R84): a press made on the
// file the screen shows, after another file was put in the pane but before
// any frame showed it.

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func rev2gFiles() map[string]string {
	var a, b strings.Builder
	a.WriteString("package a\n")
	b.WriteString("package a\n")
	for i := 2; i <= 40; i++ {
		a.WriteString("// a line " + strconv.Itoa(i) + " of a\n")
		b.WriteString("// b line " + strconv.Itoa(i) + " of b\n")
	}
	return map[string]string{"a.go": a.String(), "b.go": b.String()}
}

// filePoint is where needle's second letter is drawn in the file pane.
func rev2gPoint(t *testing.T, s *surface, needle string) port.Point {
	t.Helper()
	w := s.w
	at := strings.Index(w.cur.doc.Buf.Snapshot().Text().String(), needle) + 1
	m := w.cur.ed.Selections().Main()
	w.cur.ed.SelectRange(s.h, at, at)
	s.frame()
	g, ok := w.cur.ed.CaretGeom()
	if !ok {
		t.Fatalf("no caret at %q", needle)
	}
	w.cur.ed.SelectRange(s.h, m.Anchor, m.Head)
	s.frame()
	return port.Point{X: w.fileRect().Min.X + g.X + 1, Y: w.fileRect().Min.Y + g.Baseline - 2}
}

// The agent (dt open) or the host (Open) shows b.go between two frames; the
// person's click and cmd-K were aimed at a.go's line 7 as painted. Whatever
// the box is on, it must not be b.go: that file was never on the screen.
func TestZZRev2gPressBeforeTheTabIsPainted(t *testing.T) {
	w, _, s := gatedWorkspace(t, rev2gFiles())
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	if err := w.Open(s.h, "b.go", nil); err != nil { // b.go is a tab, painted once
		t.Fatal(err)
	}
	s.settle()
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	p := rev2gPoint(t, s, "a line 7 of a")
	if w.cur.path != "a.go" {
		t.Fatalf("premise: %s shown", w.cur.path)
	}

	if err := w.Open(s.h, "b.go", nil); err != nil { // no frame after it
		t.Fatal(err)
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	s.driver().Chord('K', 0)
	if c := w.comp; c != nil && c.tab != nil && c.tab.path != "a.go" {
		t.Errorf("BIG: a press on a.go's line opened a box on %s, %q, a file the screen never showed (%q)",
			c.tab.path, c.sel.Quote, w.Message())
	}
}
