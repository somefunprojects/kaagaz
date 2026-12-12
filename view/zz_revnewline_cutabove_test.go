package view

import "testing"

// Reviewer (rev-r84-newline). "Moves around them never refuse": an agent
// cuts the line directly above a painted line; the painted line, its bytes
// and break as painted, only moved up. seenLines maps the line's start back
// with rope.Left, which lands before the cut text the inverse puts back, so
// [wa, wb] spans the cut line too, its bytes differ, and the line is called
// changed. Pre-existing (fails on editor 753cd187 too); SeenRange (lineSince,
// rope.Right) gets the same case right.
func TestZZRevNewlineLineAboveCut(t *testing.T) {
	for _, target := range []int{2, 4} { // a text line (line 3), the empty line (line 5)
		doc, ed, _, frame := rev3View(t, probeText(), false)
		frame()
		s := doc.Buf.Snapshot().Text()
		want := s.Slice(s.LineStart(target), s.LineEnd(target)).String()
		rev3Agent(t, doc, s.LineStart(target-1), s.LineStart(target), "")
		ed.sync()
		ls := ed.text.LineStart(target - 1)
		if got := ed.text.Slice(ls, ed.text.LineEnd(target-1)).String(); got != want {
			t.Fatalf("setup: %q, want %q", got, want)
		}
		if !ed.SeenAsIs(ls, ls, false) {
			t.Errorf("line %d (%q), painted and unchanged, refused after the line above it was cut", target+1, want)
		}
	}
}

func probeText() string {
	s := ""
	for i := 1; i <= 30; i++ {
		if i == 5 {
			s += "\n"
			continue
		}
		s += "line " + string(rune('0'+i/10)) + string(rune('0'+i%10)) + "\n"
	}
	return s
}
