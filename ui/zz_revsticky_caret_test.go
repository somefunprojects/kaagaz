package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// coverCaret clicks a row just below the band, then wheels the view down
// until that row is the one the band covers. It returns the caret's line.
func coverCaret(t *testing.T) (*Workspace, *surface, int) {
	t.Helper()
	w, s, p := stickyScrolled(t)
	_, r, _ := w.cur.ed.StickyBand()
	at := port.Point{X: p.X + 40, Y: w.fileRect().Min.Y + r.Max.Y*2.5} // the second row below the band
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
	s.settle()
	text := w.cur.doc.Buf.Snapshot().Text()
	ln := text.OffsetToPoint(w.cur.ed.Selections().Main().Head).Line
	mid := port.Point{X: w.fileRect().Min.X + 200, Y: w.fileRect().Min.Y + 200}
	for range 400 {
		if w.cur.ed.TopLine() >= ln {
			break
		}
		w.Event(s.h, port.ScrollEvent{Delta: port.Point{Y: 1}, Pos: mid})
		s.frame()
	}
	if w.cur.ed.TopLine() != ln {
		t.Fatalf("could not put the caret's line %d as the covered top row (top %d)", ln, w.cur.ed.TopLine())
	}
	if _, _, ok := w.cur.ed.StickyBand(); !ok {
		t.Fatal("no band")
	}
	s.settle()
	return w, s, ln
}

// The person's caret is on the row the band covers (a click, then a wheel
// scroll). cmd-K refuses ("press again", the row is not painted) and
// nothing scrolls, so pressing again refuses again: a press sequence that
// loops (R84's "press again" and R60a). The caret's row must come out from
// under the band, or the key must act on it, by the second press.
func TestRevStickyCommentKeyOnCoveredCaretLoops(t *testing.T) {
	w, s, ln := coverCaret(t)
	var said []string
	for range 3 {
		w.Run(s.h, CmdComment)
		said = append(said, w.Message())
		s.settle()
		if w.comp != nil {
			return
		}
		if w.cur.ed.TopLine() != ln {
			return // the caret's row came out: the next press can act
		}
	}
	t.Fatalf("three cmd-K presses, caret on line %d under the band: no box, view not moved; said %q", ln, said)
}

// Typing with the caret under the band: the text goes in and the caret's
// row comes out from under the band at the next frame (the person sees
// where it went).
func TestRevStickyTypingOnCoveredCaret(t *testing.T) {
	w, s, _ := coverCaret(t)
	was := w.cur.doc.Buf.Snapshot().Text().Len()
	s.driver().Type("q")
	s.settle()
	if w.cur.doc.Buf.Snapshot().Text().Len() != was+1 {
		t.Fatalf("'q' was not typed: %q", w.Message())
	}
	notUnderBand(t, w, "typing on the covered row")
}
