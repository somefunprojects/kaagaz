package view

import (
	"strings"
	"testing"
)

// Reviewer (rev2-undo-anchor). lineSince's new rule tells "edit on the line"
// from "edit that only moved it" by where the edit sits in the text after
// it. A deletion leaves an empty range there; one at the line's start is
// skipped (meant for whole lines removed above), so bytes removed from the
// line's own start are not counted, and a removal of the line above maps
// the line's start back onto that removed line.

func TestZZRev2AnchorLineSinceStart(t *testing.T) {
	for _, c := range []struct {
		name       string
		start, end int
		text       string
		wantOK     bool
		wantA      int // the line's start in the old text, when ok
	}{
		// "aaa\nbbbbbb\nccc\n": line 1 is [4, 10)
		{"bytes removed at the line's start", 4, 6, "", false, 0},
		{"bytes removed inside", 5, 7, "", false, 0},
		{"bytes removed at its end", 8, 10, "", false, 0},
		{"whole line put at its start", 4, 4, "Q\n", true, 4},
		{"whole line above removed", 0, 4, "", true, 4},
	} {
		doc, ed, _, frame := rev3View(t, "aaa\nbbbbbb\nccc\n", false)
		frame()
		rev := doc.Buf.Snapshot().Rev()
		rev3Agent(t, doc, c.start, c.end, c.text)
		ed.sync()
		tx := ed.text
		ln := tx.OffsetToPoint(strings.Index(tx.String(), "b")).Line
		if c.name == "bytes removed at the line's start" || c.name == "bytes removed inside" || c.name == "bytes removed at its end" {
			ln = 1
		}
		a, _, ok := ed.lineSince(rev, tx.LineStart(ln), tx.LineEnd(ln))
		if ok != c.wantOK {
			t.Errorf("%s: lineSince ok = %v, want %v (line now %q)", c.name, ok, c.wantOK, tx.String())
			continue
		}
		if ok && a != c.wantA {
			t.Errorf("%s: the line's start maps back to %d, want %d (a different line of the painted text)", c.name, a, c.wantA)
		}
	}
}
