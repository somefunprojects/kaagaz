package ui

// rev3-fl12-g (third fresh reviewer of job G, R84): a press is aimed only
// at what the latest frame painted. The aim record compares scroll only
// when the text's revision is the one painted; a key the person typed
// since (same line count) hides a scroll that moved the lines.

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func rev3gFiles() map[string]string {
	var a, b strings.Builder
	a.WriteString("package a\n")
	b.WriteString("package a\n")
	for i := 2; i <= 300; i++ {
		a.WriteString("// a line " + strconv.Itoa(i) + " of a\n")
		b.WriteString("// b line " + strconv.Itoa(i) + " of b\n")
	}
	return map[string]string{"a.go": a.String(), "b.go": b.String()}
}

func rev3gSetup(t *testing.T) (*Workspace, *surface, port.Point) {
	w, _, s := gatedWorkspace(t, rev3gFiles())
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	p := rev2gPoint(t, s, "a line 7 of a")
	// the caret on line 3, painted
	at := strings.Index(w.cur.doc.Buf.Snapshot().Text().String(), "a line 3 of a")
	w.cur.ed.SelectRange(s.h, at, at)
	s.settle()
	return w, s, p
}

func rev3gPress(w *Workspace, s *surface, p port.Point) {
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	s.driver().Chord('K', 0)
}

func rev3gCheck(t *testing.T, w *Workspace, what string) {
	t.Helper()
	if c := w.comp; c != nil && !strings.Contains(c.sel.Quote, "a line 7 of a") {
		t.Errorf("BIG: %s: a press on a.go's line 7 as painted opened a box on %s %q (%q)",
			what, c.tab.path, c.sel.Quote, w.Message())
	}
}

// The person types one letter, turns the wheel and clicks, all in one
// batch of events before a frame. With no letter typed the click is
// refused ("the screen had not caught up"); with one, the aim's scroll is
// not compared (the revision is no longer the painted one) and the click
// lands on whatever line the new scroll put under the pointer.
func TestZZRev3gTypedThenWheelBeforeTheFrame(t *testing.T) {
	w, s, p := rev3gSetup(t)
	s.driver().Type("x")
	w.Event(s.h, port.ScrollEvent{Pos: p, Delta: port.Point{Y: 400}, Precise: true})
	rev3gPress(w, s, p)
	rev3gCheck(t, w, "a letter typed, then the wheel, then a click")
}
