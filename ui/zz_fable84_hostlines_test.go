package ui

// Independent review of job G (R84), never wrong. The comment key acts "only when
// the target line(s) under the caret or selection were in the latest painted
// frame" (the stop rule), and "a host Open at lines that a frame painted
// counts". As built (ui/DECISIONS.md, item 9) any non-empty selection skips
// the painted condition, "a host's selection counts the same": so a host's
// or agent's Open of the file on screen at other lines, then the person's
// cmd-K before the next frame, opens the box on lines the screen never
// showed. The words the person types for the line they were reading go to
// the harness on the host's lines.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

func TestZZFable84KeyAfterHostOpenAtLinesOfTheFileOnScreen(t *testing.T) {
	files := rev2gFiles()
	files["a.go"] += strings.Repeat("// more of a\n", 300)
	w, _, s := gatedWorkspace(t, files)
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	w.Open(s.h, "a.go", nil)
	s.settle()
	p := rev2gPoint(t, s, "a line 7 of a")
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	s.settle() // the person's caret on line 7, painted
	lines := w.cur.doc.Buf.Snapshot().Text().LineCount()
	far := lines - 2 // far below what the pane shows
	if far < 60 {
		t.Skipf("a.go has %d lines: none is off the screen", lines)
	}
	// the agent links into the same file; the key comes before the frame
	if err := w.Open(s.h, "a.go", &wire.LineRange{From: far, To: far + 1}); err != nil {
		t.Fatal(err)
	}
	s.driver().Chord('K', 0)
	if c := w.comp; c != nil {
		t.Errorf("BIG, WRONG LINES: the screen showed line 7 when cmd-K was pressed; the box is on lines %d-%d (%q), which no frame painted", c.first, c.last, strings.TrimSpace(c.sel.Quote))
	}
}
